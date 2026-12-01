#!/usr/bin/env python3
"""Offline stdlib contracts. Real systemd/Docker evidence is a separate canary."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location('acceptance_runtime', ROOT / 'scripts/cloud-delivery/acceptance_runtime.py')
r = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(r)


class ResourceContracts(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.run = Path(self.tmp.name)
        self.cfg = {'task_id': 'contract', 'unit': 'csp-accept-' + 'a' * 24 + '.service',
                    'timeout': 30, 'image': 'example.invalid/csp@sha256:' + 'a' * 64,
                    'expected_revision': 'b' * 40, 'reserve_mib': 512, 'psi_some': 1,
                    'psi_full': .5, 'swap_rate_mib': 16}
        self.ledger = r.new_ledger(self.run, self.cfg)
        self.ledger['imageId'] = 'sha256:image'
        self.ledger['ports'] = [12345]
        self.items = {}
        for kind, suffix in [('container', '-app'), ('network', '-net'), ('volume', '-data')]:
            name = self.ledger['project'] + suffix
            item = {'Id': kind + '-id', 'CreatedAt': '2026-01-01T00:00:00Z', 'Name': name,
                    'Labels': r.resource_labels(self.ledger)}
            self.items[kind] = item
            self.ledger['resources'][kind] = {'name': name, 'identity': r.identity(item, kind)}
        self.items['network'].update(Internal=True, Containers={'container-id': {}})
        self.items['container'].update(Image='sha256:image', Config={'Labels': r.resource_labels(self.ledger)},
            Mounts=[{'Name': self.ledger['project'] + '-data', 'Destination': '/data'}],
            NetworkSettings={'Networks': {self.ledger['project'] + '-net': {}}},
            HostConfig={'PortBindings': {'18080/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '12345'}]}})

    def sample(self, **kw):
        return {'availableBytes': 1024 * r.MIB, 'monotonic': 1, 'swapPages': 0,
                'psiSome10': 0, 'psiFull10': 0, **kw}

    def test_admission_accounts_for_all_remaining_budgets(self):
        self.assertIsNone(r.admission(self.sample(), self.sample(monotonic=2), 512 * r.MIB, self.cfg))
        self.assertEqual(r.admission(self.sample(), self.sample(monotonic=2), 513 * r.MIB, self.cfg), 'host-headroom')
        self.assertEqual(r.admission(self.sample(), self.sample(monotonic=2, psiFull10=.6), 0, self.cfg), 'host-memory-pressure')
        self.assertEqual(r.admission(self.sample(), self.sample(monotonic=2, swapPages=10000), 0, self.cfg), 'host-swap-activity')

    def test_low_headroom_rejects_without_workload(self):
        with patch.object(r, 'host_sample', return_value=self.sample(availableBytes=1)), patch.object(r.time, 'sleep'), patch.object(r, 'command') as cmd:
            with self.assertRaises(r.Failure) as error:
                r.admit(self.run, self.cfg, r.MIB, 'prepare')
            self.assertEqual(error.exception.status, 'deferred')
            cmd.assert_not_called()
            self.assertEqual(r.load(self.run / 'admission-prepare.json')['reason'], 'host-headroom')

    def test_lock_serializes_owners(self):
        with patch.object(r, 'state_root', return_value=self.run):
            fd = r.locked()
            try:
                with self.assertRaises(r.Failure) as error:
                    r.locked()
                self.assertEqual(error.exception.reason, 'serialized-owner-busy')
            finally:
                os.close(fd)
            fd = r.locked()
            os.close(fd)

    def test_full_identity_and_missing_labels_are_rejected_before_deletion(self):
        for kind in ('container', 'network', 'volume'):
            with self.subTest(kind=kind):
                item = self.items[kind]
                lab = item['Config']['Labels'] if kind == 'container' else item['Labels']
                value = lab.pop(r.LABEL + 'marker')
                with patch.object(r, 'inspect', side_effect=lambda k, n: self.items[k]), patch.object(r, 'command') as cmd:
                    with self.assertRaises(r.Failure):
                        r.cleanup_resources(self.run, self.ledger)
                    cmd.assert_not_called()
                lab[r.LABEL + 'marker'] = value

    def test_replaced_volume_and_foreign_network_member_rejected(self):
        self.items['volume']['CreatedAt'] = 'replacement'
        with patch.object(r, 'inspect', side_effect=lambda k, n: self.items[k]):
            with self.assertRaises(r.Failure) as error:
                r.owned_resources(self.ledger)
            self.assertEqual(error.exception.reason, 'resource-identity-mismatch')
        self.items['volume']['CreatedAt'] = '2026-01-01T00:00:00Z'
        self.items['network']['Containers']['foreign-sentinel'] = {}
        with patch.object(r, 'inspect', side_effect=lambda k, n: self.items[k]):
            with self.assertRaises(r.Failure) as error:
                r.owned_resources(self.ledger)
            self.assertEqual(error.exception.reason, 'network-foreign-member-or-not-internal')

    def test_cleanup_uses_exact_ids_and_preserves_nonowned_sentinel(self):
        (self.run / 'private').mkdir()
        sentinel = self.run / 'not-private'
        sentinel.write_text('sentinel')
        seen = []
        def delete(args, **kw):
            seen.append(args)
            self.items.pop(args[1])
            return subprocess.CompletedProcess(args, 0)
        with patch.object(r, 'inspect', side_effect=lambda k, n: self.items.get(k)), patch.object(r, 'command', side_effect=delete):
            r.cleanup_resources(self.run, self.ledger)
        self.assertEqual(seen, [['docker', 'container', 'rm', '--force', 'container-id'],
                                ['docker', 'network', 'rm', 'network-id'],
                                ['docker', 'volume', 'rm', self.ledger['project'] + '-data']])
        self.assertTrue(sentinel.exists())
        self.assertFalse((self.run / 'private').exists())
        self.assertTrue(r.load(self.run / 'ownership.json')['cleanupComplete'])

    def test_cleanup_failure_not_success_and_private_preserved(self):
        (self.run / 'private').mkdir()
        with patch.object(r, 'inspect', side_effect=lambda k, n: self.items[k]), patch.object(r, 'command', return_value=subprocess.CompletedProcess([], 1)):
            with self.assertRaises(r.Failure) as error:
                r.cleanup_resources(self.run, self.ledger)
        self.assertEqual(error.exception.status, 'cleanup-incomplete')
        self.assertTrue((self.run / 'private').exists())
        self.assertFalse(self.ledger['cleanupComplete'])

    def test_pending_create_is_recorded_before_daemon_call(self):
        self.ledger['resources'] = {}
        def crash(args, **kw):
            disk = r.load(self.run / 'ownership.json')
            self.assertEqual(disk['resources']['network']['identity'], None)
            self.assertIn(self.ledger['project'] + '-net', args)
            raise r.Failure('injected-create-failure')
        with patch.object(r, 'inspect', return_value=None), patch.object(r, 'command', side_effect=crash):
            with self.assertRaises(r.Failure):
                r.create_resource(self.run, self.ledger, 'network', ['--internal'])
        self.assertIn('network', r.load(self.run / 'ownership.json')['resources'])

    def test_inspect_distinguishes_missing_from_daemon_failure(self):
        with patch.object(r, 'command', return_value=subprocess.CompletedProcess([], 1, '[]\n', 'Error: No such container: owned')):
            self.assertIsNone(r.inspect('container', 'owned'))
        with patch.object(r, 'command', return_value=subprocess.CompletedProcess([], 1, '', 'permission denied')):
            with self.assertRaises(r.Failure):
                r.inspect('container', 'owned')

    def test_cleanup_retry_is_idempotent(self):
        with patch.object(r, 'inspect', return_value=None), patch.object(r, 'command') as cmd:
            r.cleanup_resources(self.run, self.ledger)
            r.cleanup_resources(self.run, self.ledger)
        cmd.assert_not_called()
        self.assertTrue(self.ledger['cleanupComplete'])

    def test_private_export_allowlist_rejects_secret_fields(self):
        secret = 'SECRET-CANARY-NOT-EXPORTABLE'
        r.save(self.run / 'summary.json', {'schemaVersion': 1, 'status': 'failed', 'reason': secret,
               'exitCode': 1, 'cleanupComplete': True, 'sourceSha': 'a' * 40,
               'artifactKind': 'oci-image', 'imageDigest': 'private-registry/' + secret + '@sha256:' + 'b' * 64,
               'supervisorResult': 'exit-code', 'authSecretFile': secret, 'consumerLog': secret})
        (self.run / 'resources.jsonl').write_text(json.dumps({'stage': 'api', 'monotonic': 1,
             'host': {'availableBytes': 10, 'token': secret}, 'supervisor': {'pssBytes': secret}, 'docker': {}}) + '\n')
        (self.run / 'private').mkdir()
        (self.run / 'private' / 'trace.zip').write_text(secret)
        r.export(self.run, self.run / 'export.json')
        text = (self.run / 'export.json').read_text()
        self.assertNotIn(secret, text)
        self.assertNotIn('authSecretFile', text)
        self.assertEqual(r.load(self.run / 'export.json')['resources'][0]['host'], {'availableBytes': 10})

    def test_pending_unacknowledged_daemon_create_keeps_lease(self):
        self.ledger['resources'] = {'network': {'name': self.ledger['project'] + '-net',
            'identity': None, 'pending': True, 'requestDeadlineEpoch': r.time.time() + 30}}
        with patch.object(r, 'inspect', return_value=None):
            with self.assertRaises(r.Failure) as error:
                r.owned_resources(self.ledger)
        self.assertEqual(error.exception.reason, 'pending-docker-create')
        self.ledger['resources']['network']['requestDeadlineEpoch'] = r.time.time() - 1
        with patch.object(r, 'inspect', return_value=None):
            with self.assertRaises(r.Failure) as error:
                r.owned_resources(self.ledger)
        self.assertEqual(error.exception.reason, 'pending-docker-create')

    def test_internal_worker_cannot_bypass_supervisor(self):
        with patch.dict(os.environ, {}, clear=True):
            with self.assertRaises(r.Failure) as error:
                r.require_owner(self.ledger)
        self.assertEqual(error.exception.reason, 'requires-owning-systemd-service')

    def test_stop_post_preserves_deferred_but_timeout_is_not_pass(self):
        self.ledger['resources'] = {}
        r.write_ledger(self.run, self.ledger)
        for service_result, outcome, expected in [
            ('exit-code', {'status': 'deferred', 'reason': 'host-headroom', 'exitCode': 3}, 'deferred'),
            ('timeout', {'status': 'passed', 'reason': 'consumer-completed', 'exitCode': 0}, 'deadline'),
            ('signal', {'status': 'passed', 'reason': 'consumer-completed', 'exitCode': 0}, 'failed'),
        ]:
            with self.subTest(service_result=service_result):
                r.save(self.run / 'outcome.json', outcome)
                with patch.object(r, 'require_owner'), patch.dict(os.environ, SERVICE_RESULT=service_result):
                    self.assertEqual(r.stop_post(self.run), 0)
                summary = r.load(self.run / 'summary.json')
                self.assertEqual(summary['status'], expected)
                self.assertTrue(summary['cleanupComplete'])
                self.assertNotEqual(summary['exitCode'], 0)

    def test_stop_post_cleanup_failure_is_nonzero(self):
        self.ledger['resources'] = {}
        r.write_ledger(self.run, self.ledger)
        r.save(self.run / 'outcome.json', {'status': 'passed', 'exitCode': 0})
        with patch.object(r, 'require_owner'), patch.dict(os.environ, SERVICE_RESULT='success'), \
             patch.object(r, 'cleanup_resources', side_effect=r.Failure('docker-removal-failed', 'cleanup-incomplete')):
            self.assertEqual(r.stop_post(self.run), 4)
        self.assertFalse(r.load(self.run / 'summary.json')['cleanupComplete'])

    def test_export_rejects_secret_in_numeric_or_enum_field(self):
        for key in ('exitCode', 'schemaVersion', 'artifactKind', 'supervisorResult'):
            with self.subTest(key=key):
                data = {'status': 'failed', 'cleanupComplete': True, key: 'SECRET-CANARY'}
                r.save(self.run / 'summary.json', data)
                with self.assertRaises(r.Failure):
                    r.export(self.run, self.run / 'must-not-exist.json')
                self.assertFalse((self.run / 'must-not-exist.json').exists())

    def test_expired_orphan_recovery_requires_inactive_empty_cgroup(self):
        old = self.run / 'old'
        new = self.run / 'new'
        old.mkdir(mode=0o700); new.mkdir(mode=0o700)
        ledger = r.new_ledger(old, self.cfg)
        ledger['deadlineEpoch'] = r.time.time() - 1
        ledger['leaseAcquired'] = True
        r.write_ledger(old, ledger)
        fresh = r.new_ledger(new, self.cfg)
        with patch.object(r, 'state_root', return_value=self.run):
            r.save(r.lease_path(), {'runDir': str(old), 'marker': ledger['marker']})
            with patch.object(r, 'system_state', return_value={'ActiveState': 'deactivating', 'ControlGroup': '/still-owned'}), \
                 patch.object(r, 'cleanup_resources') as cleanup:
                with self.assertRaises(r.Failure):
                    r.acquire_lease(new, fresh)
                cleanup.assert_not_called()
            with patch.object(r, 'system_state', return_value={'ActiveState': 'failed', 'ControlGroup': ''}):
                r.acquire_lease(new, fresh)
            self.assertTrue(r.load(old / 'ownership.json')['cleanupComplete'])
            self.assertEqual(r.load(r.lease_path())['marker'], fresh['marker'])

    def test_legacy_detached_bypass_rejected(self):
        for script, args in [('run-isolated.sh', ['--image', self.cfg['image']]),
                             ('cleanup-isolated.sh', ['--project', 'sentinel', '--run-marker', 'sentinel'])]:
            p = subprocess.run(['bash', str(ROOT / 'scripts/cloud-delivery' / script)] + args, capture_output=True, text=True)
            self.assertEqual(p.returncode, 2, p.stderr)
            self.assertIn('BLOCKED', p.stderr)


if __name__ == '__main__':
    unittest.main()
