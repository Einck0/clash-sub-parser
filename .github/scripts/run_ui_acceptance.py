#!/usr/bin/env python3
"""Hosted same-SHA acceptance. No build, Docker, production defaults or raw uploads.

The existing Actions job is the outer owner. Each subprocess also has a small
 Linux subreaper/deadline owner, so a killed Python worker cannot leave an
 unbounded service or detached browser. Import-safe for contract tests.
"""
import argparse
import ctypes
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import subprocess
import tempfile
import time
import sys
import threading
from datetime import datetime, timezone
from urllib.error import HTTPError
from urllib.request import Request, build_opener, ProxyHandler

ROOT = Path(__file__).resolve().parents[2]
HTTP = build_opener(ProxyHandler({}))
MODES = ('open', 'protected', 'evidence-probe')
COMPARISON_MODES = ('compare-early', 'compare-late')


def descendants(root):
    """Owned descendant identities, including detached sessions adopted by subreaper."""
    rows = {}
    for entry in Path('/proc').glob('[0-9]*/stat'):
        try:
            fields = entry.read_text().rsplit(')', 1)[1].split()
            rows[int(entry.parent.name)] = (int(fields[1]), fields[19], fields[0])
        except (FileNotFoundError, ProcessLookupError):
            pass
    owned = {root}
    while True:
        more = {pid for pid, row in rows.items() if row[0] in owned}
        if more <= owned:
            break
        owned |= more
    return {pid: rows[pid] for pid in owned - {root}}


def signal_owned(identities, sig):
    for pid, (_, start, state) in identities.items():
        if state == 'Z':
            continue
        try:
            fd = os.pidfd_open(pid)
            try:
                current = Path(f'/proc/{pid}/stat').read_text().rsplit(')', 1)[1].split()
                if current[19] == start:
                    signal.pidfd_send_signal(fd, sig)
            finally:
                os.close(fd)
        except (FileNotFoundError, ProcessLookupError):
            pass


def supervise(seconds, command):
    """Independent deadline owner: survives caller SIGKILL and catches setsid Chrome."""
    check(ctypes.CDLL(None).prctl(36, 1, 0, 0, 0) == 0, 'Cannot establish subprocess reaper')
    interrupted = False
    def stop(signum, frame):
        nonlocal interrupted
        interrupted = True
    for sig in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
        signal.signal(sig, stop)
    deadline = time.monotonic() + seconds
    child = subprocess.Popen(command)
    while child.poll() is None and not interrupted and time.monotonic() < deadline:
        time.sleep(.05)
    code = child.poll()
    code = code if code is not None else 124 if time.monotonic() >= deadline else 130
    # A successful CLI exit does not prove its detached browser has exited.
    return code if cleanup_descendants(child) else 4


def cleanup_descendants(child=None):
    """Called only by the dedicated task/subprocess owner, never a shared parent."""
    for sig in (signal.SIGTERM, signal.SIGKILL):
        end = time.monotonic() + 2
        while time.monotonic() < end:
            owned = descendants(os.getpid())
            if not owned:
                break
            signal_owned(owned, sig)
            if child is not None:
                child.poll()
            while True:
                try:
                    pid, _ = os.waitpid(-1, os.WNOHANG)
                    if not pid:
                        break
                except ChildProcessError:
                    break
            time.sleep(.05)
    return not descendants(os.getpid())


class AcceptanceError(RuntimeError):
    """Only fixed, authored reasons can be included in public failure evidence."""


def check(value, message):
    if not value:
        raise AcceptanceError(message)


def private_json(path, value):
    path.write_text(json.dumps(value), encoding='utf-8')
    path.chmod(0o600)


def api(origin, route, method='GET', data=None, token='', headers=None):
    request_headers = {'Content-Type': 'application/json', **(headers or {})}
    if token:
        request_headers['Authorization'] = f'Bearer {token}'
    request = Request(origin + route, data=None if data is None else json.dumps(data).encode(), headers=request_headers, method=method)
    try:
        response = HTTP.open(request, timeout=5)
    except HTTPError as error:
        response = error
    with response:
        text = response.read().decode()
        try:
            body = json.loads(text)
        except ValueError:
            body = text
        return response.status, body


def api_checks(origin, token):
    if token:
        for credential, expected in [('', 401), ('invalid-acceptance-token', 401), (token, 200)]:
            status, _ = api(origin, '/api/v1/subscriptions', token=credential)
            check(status == expected, 'Protected API authorization boundary failed')
        return
    for route in ['/yaml', '/script']:
        status, body = api(origin, route)
        check(status == 410 and 'legacy_endpoint_removed' in json.dumps(body) and '<!DOCTYPE html>' not in json.dumps(body), 'Legacy route must return 410, not SPA')
    status, group = api(origin, '/api/v1/policies/groups', 'POST', {'name': 'Acceptance policy', 'group_type': 'select'})
    check(status == 201, 'Policy group creation failed')
    status, rule = api(origin, '/api/v1/policies/rules', 'POST', {
        'kind': 'policy', 'target_group_id': group['data']['id'],
        'expression': 'DOMAIN-SUFFIX,acceptance.invalid', 'position': 0, 'enabled': True,
    })
    check(status == 201 and rule['data'].get('revision_id'), 'Cold revision bootstrap failed')
    route = '/api/v1/policies/rules/' + rule['data']['id']
    check(api(origin, route, 'DELETE')[0] == 204, 'Rule deletion failed')
    check(api(origin, route, 'DELETE')[0] == 404, 'Repeated rule deletion must fail')
    status, result = api(origin, '/api/v1/subscriptions', 'POST', {
        'name': 'Acceptance API source', 'source_url_secret_ref': 'https://example.invalid/api',
        'enabled': False, 'refresh_policy': {'interval_seconds': 3600},
    })
    check(status == 201, 'Synthetic subscription creation failed')
    created = result['data']
    route = '/api/v1/subscriptions/' + created['id']
    status, result = api(origin, route, 'PATCH', {'source_url_secret_ref': '   '}, headers={'If-Match': created['revision']})
    check(status == 422 and result.get('code') == 'invalid_source_url_secret_ref', 'Blank secret reference must be rejected')
    status, actual = api(origin, route)
    check(status == 200 and actual['data']['revision'] == created['revision'] and actual['data']['source_url_secret_ref'] == created['source_url_secret_ref'], 'Rejected update mutated subscription')
    check(api(origin, route, 'DELETE', headers={'If-Match': created['revision']})[0] == 204, 'API fixture cleanup failed')


def group_members(pgid):
    result = []
    for entry in Path('/proc').glob('[0-9]*/stat'):
        try:
            fields = entry.read_text().rsplit(')', 1)[1].split()
            if int(fields[2]) == pgid and fields[0] != 'Z':
                result.append(int(entry.parent.name))
        except (FileNotFoundError, ProcessLookupError):
            pass
    return result


class Owner:
    def __init__(self, private, deadline):
        self.private, self.deadline = private, deadline
        self.groups = []
        self.ports = []
        self.events = []

    def event(self, stage, **facts):
        self.events.append({'stage': stage, 'elapsedSeconds': round(time.monotonic() - self.started, 3), **facts})

    def spawn(self, name, command, env):
        remaining = max(1, int(self.deadline - time.monotonic()))
        with (self.private / f'{name}.log').open('wb') as log:
            child = subprocess.Popen([sys.executable, '-B', str(Path(__file__).resolve()), '_supervise', str(remaining), *command],
                                     cwd=ROOT / 'web', env=env, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
        self.groups.append(child)
        return child

    def stop(self, child):
        for sig in (signal.SIGTERM, signal.SIGKILL):
            if not group_members(child.pid):
                break
            try:
                os.killpg(child.pid, sig)
            except ProcessLookupError:
                pass
            end = time.monotonic() + 6
            while group_members(child.pid) and time.monotonic() < end:
                time.sleep(.05)
        child.wait(timeout=2)
        # Adopted zombies from abrupt browser/CLI exits belong to this owner.
        while True:
            try:
                pid, _ = os.waitpid(-child.pid, os.WNOHANG)
                if not pid:
                    break
            except ChildProcessError:
                break
        check(not group_members(child.pid), 'Owned process group survived cleanup')
        if child in self.groups:
            self.groups.remove(child)

    def cleanup(self):
        failures = []
        for child in list(reversed(self.groups)):
            try:
                self.stop(child)
            except Exception:
                failures.append('process-group')
        for port in self.ports:
            with socket.socket() as sock:
                sock.settimeout(.2)
                if sock.connect_ex(('127.0.0.1', port)) == 0:
                    failures.append('listener')
        return not failures

    def prepare(self, binary, sha, checksum, mode, env):
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        check(port not in (17000, 18080), 'Reserved port rejected')
        self.ports.append(port)
        origin = f'http://127.0.0.1:{port}'
        token = '' if mode == 'open' or mode in COMPARISON_MODES else secrets.token_hex(24)
        secret_file = self.private / f'{mode}-secret'
        secret_file.write_text(token)
        secret_file.chmod(0o600)
        manifest = self.private / 'instance.json'
        owner_file = self.private / 'ownership.json'
        private_json(owner_file, {'ownerPid': os.getpid(), 'runDir': str(self.private)})
        private_json(manifest, {
            'schemaVersion': 1, 'taskId': f'cloud-{mode}',
            'instanceId': f'cloud-{mode}', 'url': origin, 'health': origin + '/healthz',
            'origin': origin, 'allowedOrigins': [origin], 'sourceSha': sha,
            'artifactKind': 'actions-binary', 'imageDigest': None, 'binaryChecksum': checksum,
            'authSecretFile': str(secret_file), 'ownershipFile': str(owner_file),
            'deadlineUtc': datetime.fromtimestamp(time.time() + self.deadline - time.monotonic(), timezone.utc).isoformat(),
        })
        child = self.spawn('server-' + mode, [str(binary), 'serve', '-addr', f'127.0.0.1:{port}',
            '-db', str(self.private / f'{mode}.db'), '-disable-subscription-scheduler', '-disable-probe-coordinator'],
            {**env, 'CSP_ADMIN_TOKEN': token})
        end = min(self.deadline, time.monotonic() + 30)
        while time.monotonic() < end:
            check(child.poll() is None, 'Isolated service exited during preparation')
            try:
                if api(origin, '/healthz')[0] == 200:
                    break
            except OSError:
                pass
            time.sleep(.1)
        else:
            raise AcceptanceError('Service readiness deadline exceeded')
        return child, manifest, origin, token


def report_tests(report):
    def walk(suite):
        for spec in suite.get('specs', []):
            for test in spec.get('tests', []):
                yield spec, test
        for child in suite.get('suites', []):
            yield from walk(child)
    return list(walk(report))


def export_report(private, export, mode, expected_failure=False):
    """Reconstruct public evidence; do not redact/copy arbitrary raw JSON or logs."""
    report = json.loads((private / f'report-{mode}.json').read_text())
    tests = report_tests(report)
    statuses = [result['status'] for _, test in tests for result in test.get('results', [])]
    passed = bool(tests) and not report.get('errors') and len(statuses) == len(tests) and all(status == ('failed' if expected_failure else 'passed') for status in statuses)
    probe_proved = False
    if expected_failure and passed and len(tests) == 1:
        errors = tests[0][1]['results'][0].get('errors', [])
        probe_proved = (any('intentional-evidence-probe' in error.get('message', '') for error in errors)
                        and (private / 'mask-canary.json').exists()
                        and json.loads((private / 'mask-canary.json').read_text()) == {'equalPixels': True}
                        and any((private / f'results-{mode}').rglob('trace.zip')))
        passed = passed and probe_proved
    elif expected_failure:
        passed = False
    screenshots, cases = [], []
    for index, (spec, test) in enumerate(tests):
        results = test.get('results', [])
        # File/line and enumerated status establish the assertion site without
        # exporting titles, snippets, errors, request payloads or arbitrary text.
        allowed_files = {'auth-real-server.spec.ts', 'business-real-server.spec.ts', 'evidence-probe.spec.ts', 'comparison.spec.ts', 'dns-scenario.ts'}
        filename = Path(spec.get('file', '')).name
        failure_locations = []
        for result in results:
            for error in result.get('errors', []):
                location = error.get('location') or {}
                error_file = Path(location.get('file', '')).name
                if error_file in allowed_files and type(location.get('line')) is int and type(location.get('column')) is int:
                    failure_locations.append({'file': error_file, 'line': location['line'], 'column': location['column']})
        cases.append({'file': filename if filename in allowed_files else 'unknown',
                      'line': int(spec.get('line', 0)), 'failureLocations': failure_locations,
                      'results': [result['status'] if result.get('status') in ('passed', 'failed', 'timedOut', 'skipped', 'interrupted') else 'unknown' for result in results]})
        attachments = [item for result in results for item in result.get('attachments', [])]
        masked = [item for item in attachments if item.get('name') == 'redacted-screenshot' and item.get('contentType') == 'image/png']
        if len(masked) != 1:
            passed = False
            continue
        source = Path(masked[0]['path']).resolve()
        check(source.is_relative_to((private / f'results-{mode}').resolve()) and source.name == 'masked.png' and source.is_file(), 'Screenshot outside owned private results')
        check(source.read_bytes().startswith(b'\x89PNG\r\n\x1a\n'), 'Invalid screenshot')
        name = f'masked-{mode}-{index + 1}.png'
        shutil.copyfile(source, export / name)
        screenshots.append(name)
    identity = json.loads((private / f'browser-{mode}.json').read_text()) if (private / f'browser-{mode}.json').exists() else {}
    full_browser = (identity.get('channel') == 'chromium' and identity.get('unifiedHeadless') is True
                    and bool(identity.get('executable')) and 'shell' not in identity['executable'].lower())
    passed = passed and full_browser
    return {'mode': mode, 'status': ('expected-failure-proved' if expected_failure else 'passed') if passed else 'failed',
            'testCases': len(tests), 'cases': cases, 'screenshots': screenshots,
            'retainedPrivateTrace': any((private / f'results-{mode}').rglob('trace.zip')),
            'maskCanaryEqualPixels': probe_proved if expected_failure else None,
            'browser': {key: identity.get(key) for key in ('executable', 'version', 'channel', 'unifiedHeadless')}}


def verify_canary_exclusion(export, canary):
    for item in export.iterdir():
        check(item.is_file() and not item.is_symlink() and (item.name == 'summary.json' or re.fullmatch(r'masked-(open|protected|evidence-probe|compare-early|compare-late)-[0-9]+\.png', item.name)), 'Export is not a whitelist')
        check(canary.encode() not in item.read_bytes(), 'Secret canary found in public artifact')


def counter_delta(before, after):
    # memory.events values are cumulative counters. Missing/reset != zero OOM.
    if before is None or after is None or before.keys() != after.keys() or any(after[k] < before[k] for k in before):
        return None
    return {key: after[key] - before[key] for key in before}


def oom_counters():
    try:
        group = Path('/proc/self/cgroup').read_text().strip().split('0::', 1)[1]
        events = Path('/sys/fs/cgroup', group.lstrip('/'), 'memory.events').read_text()
        counters = {key: int(value) for key, value in (line.split() for line in events.splitlines()) if key in ('oom', 'oom_kill')}
        return counters if set(counters) == {'oom', 'oom_kill'} else None
    except (OSError, IndexError, ValueError):
        return None


def memory_metrics(samples, kind):
    live = [row for row in samples if row[kind]['count']]
    check(len(live) >= 2, 'Missing required live process samples')
    check(all(row[kind]['pssBytes'] is not None for row in live), 'Missing required PSS observation')
    first = live[0]
    last = live[-1]
    exits = [row for row in samples if row['at'] > last['at'] and not row[kind]['count']]
    check(exits, 'Missing observed process exit')
    # Do not invent samples at spawn/close or interpolate across missing readings.
    area, covered = 0.0, 0.0
    for left, right in zip(samples, samples[1:]):
        if left[kind]['count'] and right[kind]['count']:
            check(left[kind]['pssBytes'] is not None and right[kind]['pssBytes'] is not None, 'Missing PSS area interval')
            interval = right['at'] - left['at']
            area += interval * (left[kind]['pssBytes'] + right[kind]['pssBytes']) / 2
            covered += interval
    check(covered > 0, 'Missing memory area coverage')
    return {'sampleCount': len(live), 'firstObservedSeconds': first['at'], 'lastObservedSeconds': last['at'],
            'exitObservedSeconds': exits[0]['at'], 'exitObservationWindowSeconds': exits[0]['at'] - last['at'],
            'observedLifetimeSeconds': exits[0]['at'] - first['at'],
            'peakSampledPssBytes': max(row[kind]['pssBytes'] for row in live),
            'pssByteSeconds': area, 'areaCoveredSeconds': covered}


class OwnedMeasurement:
    """Task-descendant procfs observations; raw PIDs/argv/paths never exported."""
    def __init__(self, binary, private):
        self.binary, self.private = binary.resolve(), private
        self.started = time.monotonic()
        self.stage = 'startup'
        self.origin = None
        self.samples, self.errors = [], []
        self.browser_roots, self.browser_identities, self.csp_identities = set(), set(), set()
        self.browser_root_executables = set()
        self.lock = threading.Lock()
        self.done = threading.Event()
        self.thread = threading.Thread(target=self._loop, daemon=True)
        self.oom_before = oom_counters()
        self.health_checks = self.health_failures = 0
        self.last_health = 0
        self.marks = {}

    def start(self):
        self.sample()
        self.thread.start()

    def mark(self, stage):
        self.stage = stage
        self.marks[stage] = time.monotonic() - self.started
        self.sample()

    def sample(self):
        with self.lock:
            row = {'at': time.monotonic() - self.started, 'stage': self.stage,
                   'browser': {'count': 0, 'pssBytes': 0}, 'csp': {'count': 0, 'pssBytes': 0}}
            for pid, (_, start, state) in descendants(os.getpid()).items():
                if state == 'Z':
                    continue
                proc = Path('/proc', str(pid))
                kind = None
                try:
                    executable = (proc / 'exe').resolve(strict=True)
                    if executable == self.binary:
                        kind = 'csp'
                        self.csp_identities.add((pid, start))
                    elif 'chrome' in executable.name.lower() or 'chromium' in executable.name.lower():
                        kind = 'browser'
                        check('shell' not in executable.name.lower(), 'Headless Shell observed in comparison')
                        argv = (proc / 'cmdline').read_bytes().split(b'\0')
                        self.browser_identities.add((pid, start))
                        if not any(arg.startswith(b'--type=') for arg in argv) and any(arg in (b'--headless', b'--headless=new') for arg in argv):
                            self.browser_roots.add((pid, start))
                            self.browser_root_executables.add(executable)
                    else:
                        continue
                    # Read only PSS; missing/live unreadable samples cannot mean zero.
                    text = (proc / 'smaps_rollup').read_text()
                    pss = next(int(line.split()[1]) * 1024 for line in text.splitlines() if line.startswith('Pss:'))
                    row[kind]['count'] += 1
                    if row[kind]['pssBytes'] is not None:
                        row[kind]['pssBytes'] += pss
                except (FileNotFoundError, ProcessLookupError):
                    continue  # Exited while observing; absence confirmed at next scan.
                except PermissionError:
                    if kind is not None:
                        row[kind]['count'] += 1
                        row[kind]['pssBytes'] = None
                except StopIteration:
                    row[kind]['count'] += 1
                    row[kind]['pssBytes'] = None
            self.samples.append(row)
            private_json(self.private / 'measurement-private.json', {'samples': self.samples})
            return row

    def _loop(self):
        while not self.done.wait(.05):
            try:
                self.sample()
                if self.origin and (self.private / 'ui-started.json').exists() and not (self.private / 'ui-ended.json').exists() and time.monotonic() - self.last_health >= .2:
                    self.last_health = time.monotonic()
                    self.health_checks += 1
                    try:
                        self.health_failures += int(api(self.origin, '/healthz')[0] != 200)
                    except OSError:
                        self.health_failures += 1
            except Exception as error:
                self.errors.append(type(error).__name__)
                return

    def finish(self):
        self.done.set()
        self.thread.join(timeout=6)
        check(not self.thread.is_alive() and not self.errors, 'Process sampler failed or did not stop')
        self.sample()

    def report(self, arm):
        check(self.browser_identities and self.csp_identities, 'Missing exact owned process identities')
        check(len(self.csp_identities) == 1, 'Comparison service restarted or overlapped')
        check(len(self.browser_roots) == 1, 'Comparison must reuse one browser process')
        # Actual identities must no longer be alive, not merely a close request.
        for pid, start in self.browser_identities | self.csp_identities:
            try:
                current = Path('/proc', str(pid), 'stat').read_text().rsplit(')', 1)[1].split()
            except FileNotFoundError:
                continue
            check(current[19] != start, 'Observed owned process identity still exists')
        prep = [row for row in self.samples if row['stage'] == 'preparation']
        check(prep and all(row['csp']['count'] > 0 for row in prep), 'Missing real CSP preparation observations')
        observed_during_prep = [row['browser']['count'] > 0 for row in prep]
        check(all(observed_during_prep) if arm == 'compare-early' else not any(observed_during_prep), 'Browser preparation lifetime contract failed')
        check(self.health_checks > 0 and self.health_failures == 0, 'Service unavailable or unobserved during UI')
        ui = {key: json.loads((self.private / f'ui-{key}.json').read_text()) for key in ('started', 'ended')}
        check(ui['started']['viewport'] == ui['ended']['viewport'] == {'width': 1440, 'height': 900}, 'Comparison viewport mismatch')
        start, end = (ui[key]['monotonic'] - self.started for key in ('started', 'ended'))
        check(self.marks['preparation-end'] <= start < end, 'UI and preparation timestamp ordering failed')
        return {'arm': arm, 'browser': memory_metrics(self.samples, 'browser'), 'csp': memory_metrics(self.samples, 'csp'),
                'measurementStartedMonotonicSeconds': self.started,
                'browserLaunchRequestedSeconds': self.marks['browser-launch'],
                'serviceReadySeconds': self.marks['service-ready'],
                'preparationStartedSeconds': self.marks['preparation'], 'preparationEndedSeconds': self.marks['preparation-end'],
                'uiStartedSeconds': start, 'uiEndedSeconds': end, 'oneBrowserReused': True,
                'browserDuringPreparation': all(observed_during_prep), 'preparationSampleCount': len(prep),
                'browserPreparationOverlapSamples': sum(observed_during_prep),
                'serviceHealthChecksDuringUI': self.health_checks,
                'serviceHealthFailuresDuringUI': self.health_failures, 'processIdentitiesClosed': True,
                'viewportWidth': 1440, 'viewportHeight': 900,
                'cgroupOomCounterDelta': counter_delta(self.oom_before, oom_counters()),
                'oomScope': 'hosted-job-cgroup-not-exclusive-task', 'controlledWaitSeconds': 0}


def comparison_state(origin):
    status, result = api(origin, '/api/v1/settings/dns')
    check(status == 200, 'Comparison initial DNS state unavailable')
    # Server-generated revision/timestamp/IDs are not logical fixture state.
    state = {key: result['data'][key] for key in ('enabled', 'config')}
    status, subscriptions = api(origin, '/api/v1/subscriptions')
    check(status == 200 and subscriptions['data']['total'] == 0, 'Comparison must begin with fresh subscription inventory')
    state['subscriptionCount'] = subscriptions['data']['total']
    return hashlib.sha256(json.dumps(state, sort_keys=True, separators=(',', ':')).encode()).hexdigest()


def compare_lifecycle(owner, binary, sha, checksum, env, export, result):
    arms = result['arms']
    for mode in COMPARISON_MODES:
        check(not owner.groups, 'Comparison arms must be serial')
        private = owner.private / mode
        private.mkdir()
        arm_owner = Owner(private, owner.deadline)
        arm_owner.started = time.monotonic()
        measurement = OwnedMeasurement(binary, private)
        measurement.start()
        evidence, metrics, initial = None, None, None
        home = private / 'home'
        home.mkdir()
        arm_env = {**env, 'TMPDIR': str(private), 'HOME': str(home),
                   'XDG_CONFIG_HOME': str(home / '.config'), 'XDG_CACHE_HOME': str(home / '.cache')}
        try:
            service, manifest, origin, _ = arm_owner.prepare(binary, sha, checksum, mode, arm_env)
            measurement.origin = origin
            measurement.mark('service-ready')
            def launch_ui():
                measurement.mark('browser-launch')
                return arm_owner.spawn(mode, ['npm', 'run', 'test:playwright'], {
                    **arm_env, 'CSP_ACCEPTANCE_INSTANCE': str(manifest), 'CSP_UI_MODE': mode,
                })
            ui = None
            if mode == 'compare-early':
                ui = launch_ui()
                end = min(owner.deadline, time.monotonic() + 30)
                while time.monotonic() < end:
                    check(ui.poll() is None, 'Early comparison browser failed before preparation')
                    row = measurement.sample()
                    if (private / f'browser-{mode}.json').exists() and row['browser']['count'] > 0:
                        break
                    time.sleep(.05)
                else:
                    raise AcceptanceError('Early comparison browser was not observed')
            measurement.mark('preparation')
            initial = comparison_state(origin)
            api_checks(origin, '')
            measurement.sample()  # Real end-of-preparation observation, no fixed delay.
            measurement.mark('preparation-end')
            private_json(private / 'preparation-complete.json', {'complete': True})
            if ui is None:
                ui = launch_ui()
            code = ui.wait(timeout=max(1, owner.deadline - time.monotonic()) + 6)
            arm_owner.stop(ui)
            measurement.mark('ui-exited')
            evidence = export_report(private, export, mode)
            check(code == 0 and evidence['status'] == 'passed', 'Comparison UI business or evidence failed')
            check(api(origin, '/healthz')[0] == 200, 'Service unavailable after comparison UI')
            arm_owner.stop(service)
            measurement.mark('service-exited')
        finally:
            cleaned = arm_owner.cleanup()
            measurement.finish()
            result['lastArmObservation'] = {
                'arm': mode, 'sampleCount': len(measurement.samples), 'cleanup': cleaned,
                'lastStage': measurement.stage, 'browserRootCount': len(measurement.browser_roots),
                'healthChecksDuringUI': measurement.health_checks,
                'missingPssSamples': sum(1 for row in measurement.samples for kind in ('browser', 'csp') if row[kind]['pssBytes'] is None),
            }
            if evidence is None and (private / f'report-{mode}.json').exists():
                try:
                    failed_evidence = export_report(private, export, mode)
                    result['lastArmObservation']['businessEvidenceStatus'] = failed_evidence['status']
                except Exception:
                    result['lastArmObservation']['businessEvidenceStatus'] = 'incomplete'
            # Leave private inputs for outer cleanup if validation fails.
        check(cleaned, 'Comparison resources did not close')
        metrics = measurement.report(mode)
        metrics['maskedEvidence'] = {'status': evidence['status'], 'testCases': evidence['testCases'],
                                     'retainedPrivateTrace': evidence['retainedPrivateTrace']}
        identity = evidence['browser']
        check(measurement.browser_root_executables == {Path(identity['executable']).resolve()}, 'Observed browser differs from CDP executable')
        check(hashlib.sha256(binary.read_bytes()).hexdigest() == checksum, 'Comparison binary changed during run')
        metrics.update(sourceSha=sha, binaryChecksum=checksum, initialStateChecksum=initial,
                       browserIdentity={key: identity[key] for key in ('version', 'channel', 'unifiedHeadless')},
                       browserExecutableChecksum=hashlib.sha256(Path(identity['executable']).read_bytes()).hexdigest(),
                       businessPassed=True, portClosed=True)
        shutil.rmtree(private)
        metrics['privateDirectoryClosed'] = not private.exists()
        check(metrics['privateDirectoryClosed'], 'Comparison private directory survived')
        arms.append(metrics)
    validate_comparison(arms)
    result['status'] = 'passed'
    result['serialArms'] = True
    return result


def validate_comparison(arms):
    check(len(arms) == 2 and [arm['arm'] for arm in arms] == list(COMPARISON_MODES), 'Missing comparison arm')
    for key in ('sourceSha', 'binaryChecksum', 'initialStateChecksum', 'browserIdentity', 'browserExecutableChecksum', 'viewportWidth', 'viewportHeight'):
        check(arms[0][key] == arms[1][key], 'Paired source browser viewport or initial state mismatch')
    check(arms[0]['measurementStartedMonotonicSeconds'] + arms[0]['csp']['exitObservedSeconds'] <= arms[1]['measurementStartedMonotonicSeconds'], 'Comparison arms overlapped')
    for arm in arms:
        check(all(arm[key] for key in ('businessPassed', 'portClosed', 'privateDirectoryClosed', 'processIdentitiesClosed', 'oneBrowserReused')), 'Comparison incomplete')
        check(arm['browser']['exitObservedSeconds'] >= arm['uiEndedSeconds'], 'Browser exit precedes real UI completion')
        if arm['arm'] == 'compare-early':
            check(arm['browser']['firstObservedSeconds'] <= arm['preparationStartedSeconds'], 'Early browser was not ready before preparation')
        else:
            check(arm['browser']['firstObservedSeconds'] >= arm['preparationEndedSeconds'], 'Late browser overlapped preparation')
        check(arm['csp']['exitObservedSeconds'] >= arm['browser']['exitObservedSeconds'], 'Service stopped before browser exit')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--export-dir', required=True, type=Path)
    parser.add_argument('--timeout', default=600, type=int)
    args = parser.parse_args()
    check(os.environ.get('GITHUB_ACTIONS') == 'true' and os.environ.get('RUNNER_ENVIRONMENT') == 'github-hosted', 'Use GitHub-hosted Actions; local acceptance uses scripts/cloud-delivery/run-acceptance.sh')
    check(30 <= args.timeout <= 900, 'Bounded acceptance deadline required')
    os.umask(0o077)
    export = args.export_dir.resolve()
    export.mkdir(parents=True, exist_ok=False)
    private = Path(tempfile.mkdtemp(prefix='csp-ui-'))
    deadline = time.monotonic() + args.timeout
    owner = Owner(private, deadline)
    owner.started = time.monotonic()
    # Reap orphaned grandchildren, never unrelated host processes.
    check(ctypes.CDLL(None).prctl(36, 1, 0, 0, 0) == 0, 'Cannot establish child reaper')
    canary = 'CSP_PRIVATE_CANARY_' + secrets.token_hex(16)
    expected_sha = os.environ.get('EXPECTED_REVISION', '')
    summary = {'status': 'failed', 'phases': [], 'cleanup': False, 'privateDeleted': False,
               'canaryExcluded': False, 'sourceSha': expected_sha if re.fullmatch('[a-f0-9]{40}', expected_sha) else '',
               'scope': 'synthetic hosted UI/API only; no deployment or prelease promotion'}
    event = os.environ.get('GITHUB_EVENT_NAME')
    ref = os.environ.get('GITHUB_REF')
    summary['branchApplicability'] = {
        'event': event if event in ('push', 'pull_request', 'workflow_dispatch') else 'other',
        'ref': ref if ref in ('refs/heads/dev', 'refs/heads/main', 'refs/heads/prelease') else 'other',
        'runtimePublication': event != 'pull_request' and ((event == 'push' and ref == 'refs/heads/dev') or ref == 'refs/heads/prelease'),
        'preleasePromotion': event != 'pull_request' and ref == 'refs/heads/prelease',
        'note': 'Applicability only; actual publication/promotion is recorded by downstream Actions jobs.',
    }
    def interrupted(signum, frame):
        raise AcceptanceError('Acceptance interrupted')
    for sig in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
        signal.signal(sig, interrupted)
    try:
        sha = summary['sourceSha']
        check(re.fullmatch('[a-f0-9]{40}', sha), 'Expected source SHA required')
        binary = args.binary.resolve()
        checksum = hashlib.sha256(binary.read_bytes()).hexdigest()
        manifest = binary.with_name(binary.name + '.sha256').read_text().split()
        check(manifest == [checksum, binary.name], 'Binary checksum manifest mismatch')
        binary.chmod(0o700)
        browser_cache = os.environ.get('PLAYWRIGHT_BROWSERS_PATH', str(Path.home() / '.cache/ms-playwright'))
        home = private / 'home'
        home.mkdir()
        env = {key: os.environ[key] for key in ('PATH', 'LANG') if key in os.environ}
        env.update({'CI': 'true', 'HOME': str(home), 'XDG_CONFIG_HOME': str(home / '.config'),
                    'XDG_CACHE_HOME': str(home / '.cache'), 'PLAYWRIGHT_BROWSERS_PATH': browser_cache,
                    'TMPDIR': str(private), 'CSP_EVIDENCE_CANARY': canary})
        version = subprocess.run([str(binary), '--version'], env=env, capture_output=True, text=True, timeout=10, check=True)
        check(f'commit: {sha}, built: ' in version.stdout, 'Binary source SHA mismatch')
        summary['binaryChecksum'] = checksum
        owner.event('artifact-verified')
        for mode in MODES:
            owner.event('prepare', mode=mode)
            child, instance, origin, token = owner.prepare(binary, sha, checksum, mode, env)
            if mode != 'evidence-probe':
                api_checks(origin, token)
                owner.event('api-passed', mode=mode)
            owner.event('ui-start', mode=mode)
            ui = owner.spawn('ui-' + mode, ['npm', 'run', 'test:playwright'], {
                **env, 'CSP_ACCEPTANCE_INSTANCE': str(instance), 'CSP_UI_MODE': mode,
            })
            exit_code = ui.wait(timeout=max(1, deadline - time.monotonic()) + 6)
            owner.stop(ui)
            owner.event('ui-stopped', mode=mode, exitCode=exit_code)
            evidence = export_report(private, export, mode, mode == 'evidence-probe')
            summary['phases'].append(evidence)
            check(exit_code == (1 if mode == 'evidence-probe' else 0), 'Unexpected UI process exit')
            check(evidence['status'] != 'failed', 'UI assertions or required evidence failed')
            owner.stop(child)
        summary['comparison'] = {'status': 'failed', 'artifactKind': 'actions-binary', 'workload': 'hosted-actions-binary-dns', 'arms': [],
                                 'scope': 'hosted-only-not-local-capacity', 'lowerPeakOrFixedSavingRequired': False}
        owner.event('lifecycle-comparison-start')
        compare_lifecycle(owner, binary, sha, checksum, env, export, summary['comparison'])
        owner.event('lifecycle-comparison-passed')
        summary['status'] = 'passed'
    except Exception as error:
        # No arbitrary exception/error/test title/URL/token is public evidence.
        summary['failureClass'] = type(error).__name__
        if isinstance(error, AcceptanceError):
            summary['failureReason'] = str(error)
        summary['failureStage'] = owner.events[-1]['stage'] if owner.events else 'preflight'
        (private / 'failure.txt').write_text(str(error))
        # Attempt only structured whitelisted export, never a raw-directory glob.
        for mode in MODES:
            if (private / f'report-{mode}.json').exists() and not any(phase['mode'] == mode for phase in summary['phases']):
                try:
                    summary['phases'].append(export_report(private, export, mode, mode == 'evidence-probe'))
                except Exception:
                    summary['phases'].append({'mode': mode, 'status': 'evidence-incomplete'})
    finally:
        groups_clean = owner.cleanup()
        descendants_clean = cleanup_descendants()
        summary['cleanup'] = groups_clean and descendants_clean
        summary['stages'] = owner.events
        summary['unrunModes'] = [mode for mode in MODES if not any(phase['mode'] == mode for phase in summary['phases'])]
        shutil.rmtree(private)
        summary['privateDeleted'] = not private.exists()
        summary['status'] = 'passed' if summary['status'] == 'passed' and summary['cleanup'] and summary['privateDeleted'] else 'failed'
        private_json(export / 'summary.json', summary)
        try:
            verify_canary_exclusion(export, canary)
            summary['canaryExcluded'] = True
            private_json(export / 'summary.json', summary)
        except Exception:
            for item in export.iterdir():
                if item.is_file() or item.is_symlink():
                    item.unlink()
            private_json(export / 'summary.json', {'status': 'failed', 'failureClass': 'unsafe-export'})
            summary['status'] = 'failed'
    print(f"UI acceptance: {summary['status']}; private cleanup: {summary['cleanup']}; see redacted summary.json")
    return 0 if summary['status'] == 'passed' else 1


if __name__ == '__main__':
    if len(sys.argv) > 3 and sys.argv[1] == '_supervise':
        raise SystemExit(supervise(int(sys.argv[2]), sys.argv[3:]))
    raise SystemExit(main())
