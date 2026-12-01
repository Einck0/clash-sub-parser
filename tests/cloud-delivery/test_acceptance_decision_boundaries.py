#!/usr/bin/env python3
"""R1/R2 decision-path regressions: controlled daemon/process boundaries, no workload."""
import contextlib
import copy
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location('acceptance_decisions', ROOT / 'scripts/cloud-delivery/acceptance_runtime.py')
r = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(r)


class DockerBoundary:
    """The real create/inspect/delete paths call this controlled CLI boundary."""
    def __init__(self, run, ledger, create_result):
        self.run, self.ledger, self.create_result = run, ledger, create_result
        self.items, self.calls = {}, []
        self.ack_immediately = False
        self.delete_failed = False
        self.delete_observations = []

    def complete(self, kind):
        name = self.ledger['project'] + {'network': '-net', 'volume': '-data', 'container': '-app'}[kind]
        item = {'Name': name, 'Id': kind + '-immutable-id', 'CreatedAt': '2026-12-01T00:00:00Z',
                'Labels': r.resource_labels(self.ledger)}
        if kind == 'network':
            item.update(Internal=True, Containers={})
        if kind == 'container':
            item.update(Config={'Labels': r.resource_labels(self.ledger)}, Image=self.ledger['imageId'],
                        Mounts=[{'Name': self.ledger['project'] + '-data', 'Destination': '/data'}],
                        NetworkSettings={'Networks': {self.ledger['project'] + '-net': {}}},
                        HostConfig={'PortBindings': {'18080/tcp': []}})
        self.items[kind] = item

    def __call__(self, args, **kwargs):
        self.calls.append(args[:])
        assert args[0] == 'docker', args
        kind, action = args[1:3]
        if action == 'create':
            disk = r.load(self.run / 'ownership.json')['resources'][kind]
            assert disk['pending'] is True and disk['identity'] is None
            if self.ack_immediately:
                self.complete(kind)
            if self.create_result == 'timeout':
                raise r.Failure('command-timeout', 'blocked')
            return subprocess.CompletedProcess(args, self.create_result, 'acknowledged-id\n', '')
        if action == 'inspect':
            if kind in self.items:
                return subprocess.CompletedProcess(args, 0, json.dumps([self.items[kind]]), '')
            return subprocess.CompletedProcess(args, 1, '[]\n', 'Error: No such ' + kind + ': ' + args[-1])
        if action == 'rm':
            disk = r.load(self.run / 'ownership.json')['resources'][kind]
            self.delete_observations.append(copy.deepcopy(disk))
            assert disk['pending'] is False
            assert disk['identity'] == r.identity(self.items[kind], kind)
            if self.delete_failed:
                return subprocess.CompletedProcess(args, 1, '', 'controlled deletion refusal')
            expected = self.items[kind]['Name'] if kind == 'volume' else self.items[kind]['Id']
            assert args[-1] == expected
            del self.items[kind]
            return subprocess.CompletedProcess(args, 0, expected + '\n', '')
        raise AssertionError('unexpected boundary call: ' + repr(args))


class AcceptanceDecisionBoundaries(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.base = Path(self.tmp.name)
        self.cfg = {'task_id': 'decision-contract', 'unit': 'csp-accept-' + 'a' * 24 + '.service',
                    'timeout': 30, 'image': 'example.invalid/csp@sha256:' + 'a' * 64,
                    'expected_revision': 'b' * 40, 'phase': 'api', 'memory_mib': 96,
                    'docker_memory_mib': 128, 'reserve_mib': 512, 'psi_some': 1, 'psi_full': .5,
                    'swap_rate_mib': 16, 'consumer': [sys.executable, '-c', 'pass']}

    def fixture(self, name):
        run = self.base / name
        run.mkdir(mode=0o700)
        (run / 'private').mkdir(mode=0o700)
        ledger = r.new_ledger(run, self.cfg)
        ledger['imageId'] = 'sha256:fixture-image'
        ledger['leaseAcquired'] = True
        r.write_ledger(run, ledger)
        runtime = self.base / (name + '-runtime'); runtime.mkdir(mode=0o700)
        r.save(runtime / 'lease.json', {'runDir': str(run), 'marker': ledger['marker']})
        return run, ledger, runtime

    def test_unacknowledged_create_stays_incomplete_until_late_exact_reconciliation(self):
        # Signals/nonzero status/timeouts are client outcomes, not daemon cancellation.
        for kind in ('container', 'network', 'volume'):
            for result in (-9, 1, 'timeout'):
                with self.subTest(kind=kind, client_result=result):
                    run, ledger, runtime = self.fixture(kind + '-' + str(result))
                    daemon = DockerBoundary(run, ledger, result)
                    with patch.object(r, 'command', side_effect=daemon), patch.object(r, 'state_root', return_value=runtime):
                        with self.assertRaises(r.Failure):
                            r.create_resource(run, ledger, kind, [self.cfg['image']] if kind == 'container' else [])
                        recorded = r.load(run / 'ownership.json')['resources'][kind]
                        self.assertTrue(recorded['pending'])
                        self.assertIsNone(recorded['identity'])
                        # Much later absence still cannot resolve the unknown request.
                        with patch.object(r.time, 'time', return_value=ledger['deadlineEpoch'] + 100000):
                            with self.assertRaises(r.Failure) as error:
                                r.cleanup_resources(run, ledger)
                        self.assertEqual(error.exception.reason, 'pending-docker-create')
                        self.assertFalse(r.load(run / 'ownership.json')['cleanupComplete'])
                        self.assertTrue((runtime / 'lease.json').exists())
                        self.assertTrue((run / 'private').exists())
                        self.assertFalse(any(args[2] == 'rm' for args in daemon.calls))
                        # An expired inactive owner with an unresolved request must
                        # also block the *next* admission, not just explicit cleanup.
                        next_run = run / 'next-owner'; next_run.mkdir(mode=0o700)
                        next_ledger = r.new_ledger(next_run, self.cfg)
                        with patch.object(r.time, 'time', return_value=ledger['deadlineEpoch'] + 100000), \
                             patch.object(r, 'system_state', return_value={'ActiveState': 'inactive', 'ControlGroup': ''}):
                            lock = r.locked()
                            try:
                                with self.assertRaisesRegex(r.Failure, 'pending-docker-create'):
                                    r.acquire_lease(next_run, next_ledger)
                            finally:
                                os.close(lock)
                        self.assertEqual(r.load(runtime / 'lease.json')['marker'], ledger['marker'])
                        self.assertFalse(next_ledger['leaseAcquired'])
                        # Actual stop-post decision also reports exit4 and keeps its lease.
                        with patch.object(r, 'require_owner'), patch.object(r, 'measure'), \
                             patch.dict(os.environ, SERVICE_RESULT='signal'):
                            self.assertEqual(r.stop_post(run), 4)
                        original_summary = r.load(run / 'summary.json')
                        self.assertEqual(original_summary['status'], 'cleanup-incomplete')
                        self.assertFalse(original_summary['cleanupComplete'])
                        self.assertTrue((runtime / 'lease.json').exists())
                        # Daemon completes AFTER all client deadlines/failed cleanup.
                        daemon.complete(kind)
                        with patch.object(r, 'system_state', return_value={'ActiveState': 'inactive', 'ControlGroup': ''}):
                            self.assertEqual(r.recover(run), 0)
                        self.assertEqual(daemon.items, {})
                        self.assertFalse((runtime / 'lease.json').exists())
                        self.assertFalse((run / 'private').exists())
                        self.assertTrue(r.load(run / 'recovery.json')['cleanupComplete'])
                        self.assertEqual(r.load(run / 'summary.json'), original_summary)
                        self.assertEqual(daemon.delete_observations[0]['creationEvidence'], 'reconciled-exact-resource')
                        # Re-running cleanup consumes known identity absence, not an unknown request.
                        known = r.load(run / 'ownership.json')
                        r.cleanup_resources(run, known)
                        self.assertTrue(known['cleanupComplete'])

    def test_zero_client_exit_without_identity_is_still_unknown(self):
        run, ledger, runtime = self.fixture('zero-no-identity')
        daemon = DockerBoundary(run, ledger, 0)
        with patch.object(r, 'command', side_effect=daemon):
            with self.assertRaisesRegex(r.Failure, 'created-resource-missing'):
                r.create_resource(run, ledger, 'network', ['--internal'])
            self.assertTrue(r.load(run / 'ownership.json')['resources']['network']['pending'])
            with self.assertRaisesRegex(r.Failure, 'pending-docker-create'):
                r.cleanup_resources(run, ledger)
        self.assertTrue((runtime / 'lease.json').exists())

    def test_success_records_exact_identity_and_pending_together(self):
        for kind in ('container', 'network', 'volume'):
            with self.subTest(kind=kind):
                run, ledger, _ = self.fixture('ack-' + kind)
                daemon = DockerBoundary(run, ledger, 0); daemon.ack_immediately = True
                with patch.object(r, 'command', side_effect=daemon):
                    r.create_resource(run, ledger, kind, [self.cfg['image']] if kind == 'container' else [])
                    record = r.load(run / 'ownership.json')['resources'][kind]
                    self.assertFalse(record['pending'])
                    self.assertEqual(record['identity'], r.identity(daemon.items[kind], kind))
                    self.assertEqual(record['creationEvidence'], 'acknowledged-and-inspected')
                    r.cleanup_resources(run, ledger)
                self.assertEqual(daemon.items, {})
                self.assertTrue(ledger['cleanupComplete'])

    def test_legacy_false_pending_and_elapsed_deadline_never_prove_absence(self):
        for pending in (True, False):
            with self.subTest(pending=pending):
                run, ledger, runtime = self.fixture('legacy-' + str(pending))
                ledger['resources']['network'] = {'name': ledger['project'] + '-net', 'identity': None,
                    'pending': pending, 'requestDeadlineEpoch': r.time.time() - 100000}
                ledger['cleanupComplete'] = True  # Reject stale success, too.
                daemon = DockerBoundary(run, ledger, -9)
                with patch.object(r, 'command', side_effect=daemon):
                    with self.assertRaisesRegex(r.Failure, 'pending-docker-create'):
                        r.cleanup_resources(run, ledger)
                self.assertFalse(r.load(run / 'ownership.json')['cleanupComplete'])
                self.assertTrue((runtime / 'lease.json').exists())

    def test_late_foreign_resource_is_not_reconciled_and_delete_failure_is_retryable(self):
        run, ledger, runtime = self.fixture('reconcile-mismatch')
        daemon = DockerBoundary(run, ledger, -9)
        with patch.object(r, 'command', side_effect=daemon):
            with self.assertRaises(r.Failure):
                r.create_resource(run, ledger, 'network', ['--internal'])
            daemon.complete('network')
            labels = daemon.items['network']['Labels']
            marker = labels[r.LABEL + 'marker']; labels[r.LABEL + 'marker'] = 'foreign'
            with self.assertRaisesRegex(r.Failure, 'resource-ownership-mismatch'):
                r.cleanup_resources(run, ledger)
            self.assertTrue(r.load(run / 'ownership.json')['resources']['network']['pending'])
            self.assertFalse(any(args[2] == 'rm' for args in daemon.calls))
            labels[r.LABEL + 'marker'] = marker
            daemon.delete_failed = True
            with self.assertRaisesRegex(r.Failure, 'docker-removal-failed'):
                r.cleanup_resources(run, ledger)
            self.assertFalse(ledger['cleanupComplete'])
            self.assertFalse(r.load(run / 'ownership.json')['resources']['network']['pending'])
            self.assertTrue((runtime / 'lease.json').exists())
            daemon.delete_failed = False
            r.cleanup_resources(run, ledger)
            self.assertTrue(ledger['cleanupComplete'])

    def row(self, stamp=1):
        return {'host': {'monotonic': stamp, 'availableBytes': 1024 * r.MIB, 'swapPages': 0,
                         'psiSome10': 0, 'psiFull10': 0},
                'supervisor': {'memoryCurrentBytes': 20, 'oom': 0, 'oomKill': 0, 'browserProcesses': 0,
                               'headlessBrowserRoots': 0, 'shellProcesses': 0},
                'docker': {'running': True, 'memoryCurrentBytes': 20, 'oom': 0, 'oomKill': 0,
                           'oomKilled': False, 'exitCode': 0}}

    def run_worker(self, name, terminal, *, phase='api', intermediate=None, consumer_exit=0):
        run, ledger, _ = self.fixture(name)
        cfg = dict(self.cfg, phase=phase)
        r.save(run / 'private/config.json', cfg)
        proc = Mock(); proc.returncode = consumer_exit
        proc.poll.side_effect = ([None, consumer_exit] if intermediate is not None else [consumer_exit])
        rows = [self.row(), self.row()]
        if intermediate is not None:
            rows.append(intermediate)
        rows.append(terminal)
        fd = os.open(run / 'test-lock', os.O_CREAT | os.O_RDWR, 0o600)
        with contextlib.ExitStack() as stack:
            stack.enter_context(patch.dict(os.environ, {}, clear=False))
            stack.enter_context(patch.object(r, 'require_owner'))
            stack.enter_context(patch.object(r, 'locked', return_value=fd))
            for key in ('acquire_lease', 'verify_supervisor_budget', 'admit', 'setup'):
                stack.enter_context(patch.object(r, key))
            measure = stack.enter_context(patch.object(r, 'measure', side_effect=rows))
            stack.enter_context(patch.object(r.subprocess, 'Popen', return_value=proc))
            stack.enter_context(patch.object(r.time, 'sleep'))
            code = r.worker(run)
        return code, r.load(run / 'outcome.json'), [call.args[2] for call in measure.call_args_list]

    def test_terminal_invariants_reject_successful_short_consumer(self):
        cases = [
            ('service-exited', 'docker', {'running': False, 'exitCode': 139}, 'service-exited', 'api'),
            ('api-browser', 'supervisor', {'browserProcesses': 4, 'headlessBrowserRoots': 1}, 'browser-in-api-phase', 'api'),
            ('shell', 'supervisor', {'shellProcesses': 1, 'headlessBrowserRoots': 1}, 'headless-shell-not-full-chrome', 'ui'),
            ('oom-kill', 'supervisor', {'oomKill': 1}, 'owned-memory-limit', 'api'),
            ('docker-oom', 'docker', {'oomKilled': True}, 'owned-memory-limit', 'api'),
            ('pressure', 'host', {'availableBytes': 1}, 'host-headroom-during-workload', 'api'),
        ]
        for name, group, fields, reason, phase in cases:
            with self.subTest(name=name):
                terminal = self.row(2); terminal[group].update(fields)
                code, outcome, stages = self.run_worker(name, terminal, phase=phase)
                self.assertNotEqual(code, 0)
                self.assertNotEqual(outcome['status'], 'passed')
                self.assertEqual(outcome['consumerExit'], 0)
                self.assertEqual(outcome['reason'], reason)
                self.assertEqual(stages, ['admitted', 'before-consumer', 'consumer-exited'])
                self.assertEqual(outcome['observedHeadlessBrowser'], terminal['supervisor']['headlessBrowserRoots'] > 0)

    def test_terminal_failure_is_checked_after_prior_healthy_loop_sample(self):
        terminal = self.row(3); terminal['docker'].update(running=False, exitCode=139)
        code, outcome, stages = self.run_worker('after-loop-dead-service', terminal, intermediate=self.row(2))
        self.assertEqual(code, 1)
        self.assertEqual(outcome['reason'], 'service-exited')
        self.assertEqual(outcome['consumerExit'], 0)
        self.assertEqual(stages[-2:], ['api', 'consumer-exited'])

    def test_full_browser_evidence_includes_valid_final_sample_without_requiring_loop_count(self):
        for final_only in (True, False):
            with self.subTest(final_only=final_only):
                browser_row = self.row(2)
                browser_row['supervisor'].update(browserProcesses=4, headlessBrowserRoots=1)
                terminal = browser_row if final_only else self.row(3)
                code, outcome, _ = self.run_worker('valid-ui-' + str(final_only), terminal, phase='ui',
                                                   intermediate=None if final_only else browser_row)
                self.assertEqual(code, 0)
                self.assertEqual(outcome['status'], 'passed')
                self.assertTrue(outcome['observedHeadlessBrowser'])
        code, outcome, _ = self.run_worker('no-ui-evidence', self.row(2), phase='ui')
        self.assertEqual(code, 1)
        self.assertEqual(outcome['reason'], 'ui-consumer-without-observed-headless-browser')
        self.assertFalse(outcome['observedHeadlessBrowser'])

    def test_healthy_service_does_not_hide_consumer_failure(self):
        code, outcome, _ = self.run_worker('failed-consumer', self.row(2), consumer_exit=7)
        self.assertEqual(code, 1)
        self.assertEqual(outcome['reason'], 'consumer-exit')
        self.assertEqual(outcome['consumerExit'], 7)


if __name__ == '__main__':
    unittest.main()
