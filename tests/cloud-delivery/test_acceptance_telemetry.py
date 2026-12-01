#!/usr/bin/env python3
"""Offline telemetry contracts; no browser, supervisor or Docker workloads."""
import copy
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
MODULE_PATH = ROOT / 'scripts/cloud-delivery/compare-calibration.py'
SPEC = importlib.util.spec_from_file_location('compare_calibration', MODULE_PATH)
comparison = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(comparison)
MIB = 1024**2


class CalibrationTelemetry(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.directory = Path(self.tmp.name)
        self.summary = {'status': 'passed', 'cleanupComplete': True, 'exitCode': 0, 'consumerExit': 0,
                        'sourceSha': 'a' * 40, 'imageDigest': 'example.invalid/csp@sha256:' + 'b' * 64}
        self.business = {'status': 'passed', 'mode': 'late', 'scene': 'synthetic-unit-fixture'}
        self.browser = {'passed': True, 'exitObserved': True, 'exitCode': 0, 'exitSignal': None,
                        'startedMonotonic': 1.5, 'endedMonotonic': 3.5,
                        'version': 'Chrome test fixture', 'executable': '/fixture/chrome'}
        self.rows = [self.sample(1, 0, 'admitted'), self.sample(2, 2), self.sample(3, 4), self.sample(4, 0)]
        self.rows[0]['docker'] = {}  # Explicitly not created yet; not a zero PSS observation.

    def sample(self, stamp, browser_pss, stage='ui'):
        return {'stage': stage, 'monotonic': stamp,
                'supervisor': {'browserPssBytes': browser_pss * MIB, 'oom': 0, 'oomKill': 0},
                'docker': {'pssBytes': 3 * MIB, 'oom': 0, 'oomKill': 0, 'oomKilled': False},
                'host': {'availableBytes': 512 * MIB}}

    def write_run(self, target=None):
        target = target or self.directory
        target.mkdir(exist_ok=True)
        for name, data in [('summary', self.summary), ('business-result', self.business), ('browser-observation', self.browser)]:
            (target / (name + '.json')).write_text(json.dumps(data))
        (target / 'resources.jsonl').write_text(''.join(json.dumps(row) + '\n' for row in self.rows))
        return target

    def test_left_held_integral_uses_observed_lifetime_and_not_sample_count(self):
        result = comparison.read_run(self.write_run())
        self.assertEqual(result['browserLifetimeSeconds'], 2)
        self.assertEqual(result['sampledBrowserPssMiBSeconds'], 4)  # 0*.5 + 2*1 + 4*.5
        self.assertEqual(result['peakDockerPssMiB'], 3)
        self.assertEqual(result['oom']['observedAny'], False)
        # An extra identical sample must not change cumulative-counter meaning.
        self.rows.insert(2, self.sample(2.5, 2))
        self.assertEqual(comparison.read_run(self.write_run())['sampledBrowserPssMiBSeconds'], 4)

    def test_cumulative_oom_repetition_is_observed_any_not_inflated_event_total(self):
        for row in self.rows[1:]:
            row['supervisor']['oom'] = 1
        result = comparison.read_run(self.write_run())
        self.assertNotIn('oomEvents', result)
        self.assertIs(result['oom']['observedAny'], True)
        self.assertEqual(result['oom']['supervisor']['status'], 'complete')
        duplicate = copy.deepcopy(self.rows[2]); duplicate['monotonic'] = 3.2
        self.rows.insert(3, duplicate)
        self.assertEqual(comparison.read_run(self.write_run())['oom'], result['oom'])

    def test_missing_or_reset_oom_is_unknown_not_zero(self):
        for fault in ('missing', 'reset'):
            with self.subTest(fault=fault):
                rows = copy.deepcopy(self.rows)
                if fault == 'missing':
                    del self.rows[2]['docker']['oomKill']
                else:
                    self.rows[1]['docker']['oom'] = 2
                    self.rows[2]['docker']['oom'] = 0
                report = comparison.read_run(self.write_run())['oom']
                self.assertIsNone(report['observedAny'])
                self.assertIsNone(report['docker']['observedAny'])
                self.assertEqual(report['docker']['status'], 'unknown')
                self.assertEqual(report['docker']['missingData'], fault == 'missing')
                self.assertEqual(report['docker']['counterReset'], fault == 'reset')
                if fault == 'reset':
                    self.assertTrue(report['docker']['observedPositive'])
                self.rows = rows

    def test_docker_oom_killed_state_is_preserved(self):
        self.rows[-1]['docker']['oomKilled'] = True
        self.assertIs(comparison.read_run(self.write_run())['oom']['observedAny'], True)

    def test_missing_required_pss_is_rejected_instead_of_defaulting_zero(self):
        for scope, field in [('supervisor', 'browserPssBytes'), ('docker', 'pssBytes'), ('host', 'availableBytes')]:
            with self.subTest(scope=scope):
                value = self.rows[2][scope].pop(field)
                with self.assertRaisesRegex(ValueError, 'missing or invalid measurement'):
                    comparison.read_run(self.write_run())
                self.rows[2][scope][field] = value

    def test_missing_or_nonfinite_actual_exit_cannot_define_lifetime(self):
        for observation in (False, None):
            self.browser['exitObserved'] = observation
            with self.assertRaisesRegex(ValueError, 'exit was not observed'):
                comparison.read_run(self.write_run())
        self.browser['exitObserved'] = True
        for endpoint in (None, float('nan'), float('inf'), -1):
            self.browser['endedMonotonic'] = endpoint
            with self.assertRaisesRegex(ValueError, 'missing or invalid measurement'):
                comparison.read_run(self.write_run())
        self.browser['endedMonotonic'] = self.browser['startedMonotonic']
        with self.assertRaisesRegex(ValueError, 'ordered observed endpoints'):
            comparison.read_run(self.write_run())

    def test_missing_terminal_receipt_is_rejected_despite_pass_label(self):
        for code, exit_signal in ((None, None), (False, None), (1, None), (None, 'SIGKILL')):
            with self.subTest(code=code, exit_signal=exit_signal):
                self.browser.update(exitCode=code, exitSignal=exit_signal)
                with self.assertRaisesRegex(ValueError, 'exit receipt is missing'):
                    comparison.read_run(self.write_run())
        self.browser.update(exitCode=None, exitSignal='SIGTERM')
        self.assertEqual(comparison.read_run(self.write_run())['browserLifetimeSeconds'], 2)

    def test_failed_consumer_is_rejected_even_if_other_labels_claim_pass(self):
        for field in ('consumerExit', 'exitCode'):
            self.summary[field] = 1
            with self.assertRaisesRegex(ValueError, 'successful consumer exit'):
                comparison.read_run(self.write_run())
            self.summary[field] = 0

    def test_integral_requires_coverage_and_order_not_arbitrary_sample_target(self):
        self.rows[-1]['monotonic'] = 3.2
        with self.assertRaisesRegex(ValueError, 'span the observed browser lifetime'):
            comparison.read_run(self.write_run())
        self.rows[-1]['monotonic'] = 3
        with self.assertRaisesRegex(ValueError, 'strictly increasing'):
            comparison.read_run(self.write_run())
        self.rows = [self.sample(1, 1), self.sample(4, 1)]
        self.assertEqual(comparison.read_run(self.write_run())['sampledBrowserPssMiBSeconds'], 2)

    def test_cli_report_explains_limits_and_failure_does_not_write_comparison(self):
        self.business['mode'] = 'early'; early = self.write_run(self.directory / 'early')
        self.business['mode'] = 'late'; late = self.write_run(self.directory / 'late')
        output = self.directory / 'comparison.json'
        args = ['python3', '-B', str(MODULE_PATH), '--early', str(early), '--late', str(late), '--output', str(output)]
        process = subprocess.run(args, capture_output=True, text=True, timeout=10)
        self.assertEqual(process.returncode, 0, process.stderr)
        report = json.loads(output.read_text())
        self.assertIn('left-held', report['limits'])
        self.assertIn('not event totals', report['limits'])
        self.browser['exitObserved'] = False
        self.write_run(late)
        failed_output = self.directory / 'must-not-exist.json'
        args[-1] = str(failed_output)
        process = subprocess.run(args, capture_output=True, text=True, timeout=10)
        self.assertNotEqual(process.returncode, 0)
        self.assertIn('exit was not observed', process.stderr)
        self.assertFalse(failed_output.exists())

    def test_node_exit_observation_contracts(self):
        process = subprocess.run(['node', '--test', str(ROOT / 'tests/cloud-delivery/acceptance_telemetry.test.mjs')],
                                 capture_output=True, text=True, timeout=10)
        self.assertEqual(process.returncode, 0, process.stdout + process.stderr)

    def test_actual_consumer_entry_reports_nonzero_and_null_exit_for_unexited_peer(self):
        # Replace only native browser launch/version boundaries; run the shipped
        # consumer finally and persistence path. No subprocess Chrome or server.
        private = self.directory / 'private'; private.mkdir()
        (private / 'home').mkdir(); (private / 't').mkdir()
        (private / 'auth.json').write_text(json.dumps({'adminToken': 'synthetic-test-token'}))
        manifest = {'origin': 'http://127.0.0.1:12345', 'allowedOrigins': ['http://127.0.0.1:12345'],
                    'authSecretFile': str(private / 'auth.json'), 'authSecretField': 'adminToken', 'sourceSha': 'a' * 40}
        instance = private / 'instance.json'; instance.write_text(json.dumps(manifest))
        script = r'''
import fs from 'node:fs';
import path from 'node:path';
import childProcess from 'node:child_process';
import { syncBuiltinESMExports } from 'node:module';
import { EventEmitter } from 'node:events';
import { pathToFileURL } from 'node:url';
const target = process.env.TEST_CALIBRATOR;
childProcess.execFileSync = () => 'Google Chrome synthetic-test-peer';
childProcess.spawn = (_exe, argv) => {
  const peer = new EventEmitter(); peer.pid = process.pid;
  peer.exitCode = null; peer.signalCode = null;
  peer.kill = () => true; peer.unref = () => {};
  const profile = argv.find(x => x.startsWith('--user-data-dir=')).split('=')[1];
  fs.writeFileSync(path.join(profile, 'DevToolsActivePort'), '12346\nunused\n');
  return peer;
};
syncBuiltinESMExports();
// Both API preparation reads are fixtures, never loopback service calls.
globalThis.fetch = async () => ({ status: 200, json: async () => ({ data: { enabled: false, revision: 1 } }) });
process.argv = [process.execPath, target, 'crash'];
await import(pathToFileURL(target).href);
'''
        env = {**os.environ, 'CSP_ACCEPTANCE_INSTANCE': str(instance), 'CSP_ACCEPTANCE_PHASE': 'ui',
               'CSP_ACCEPTANCE_CHROME': '/usr/bin/node', 'TEST_CALIBRATOR': str(ROOT / 'scripts/cloud-delivery/calibrate-ui.mjs')}
        process = subprocess.run(['node', '--input-type=module', '-e', script], env=env,
                                 capture_output=True, text=True, timeout=10)
        self.assertEqual(process.returncode, 1, process.stdout + process.stderr)
        business = json.loads((self.directory / 'business-result.json').read_text())
        observed = json.loads((self.directory / 'browser-observation.json').read_text())
        self.assertEqual(business['status'], 'failed')
        self.assertEqual(business['reason'], 'deliberate-Chrome-crash')
        self.assertEqual(business['browserExitReason'], 'browser-exit-unobserved')
        self.assertFalse(observed['passed'])
        self.assertFalse(observed['exitObserved'])
        self.assertIsNone(observed['endedMonotonic'])


if __name__ == '__main__':
    unittest.main()
