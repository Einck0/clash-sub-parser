#!/usr/bin/env python3
"""Bounded local acceptance of a prebuilt CSP image.

A transient systemd *service* owns the process tree and deadline. Docker resources
are outside that tree: an exact ownership ledger and ExecStopPost reclaim them.
The shared lease bridges the lock handoff when systemd kills the main process.
No project build, image pull, production defaults, or recursive artifact export.
"""
import argparse
import datetime as dt
import fcntl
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
import sys
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
SELF = Path(__file__).resolve()
MIB = 1024 * 1024
OWNER = 'csp-acceptance-v1'
LABEL = 'com.csp.acceptance.'
EXIT = {'passed': 0, 'failed': 1, 'blocked': 2, 'deferred': 3,
        'cleanup-incomplete': 4, 'deadline': 124, 'cancelled': 130}
KINDS = ('container', 'network', 'volume')


class Failure(Exception):
    def __init__(self, reason, status='failed'):
        self.reason, self.status = reason, status
        super().__init__(reason)


def save(path, data):
    path = Path(path)
    tmp = path.with_name(path.name + '.new')
    with open(tmp, 'w', opener=lambda p, f: os.open(p, f | os.O_NOFOLLOW, 0o600)) as f:
        json.dump(data, f, indent=2)
        f.write('\n')
    tmp.replace(path)


def load(path):
    return json.loads(Path(path).read_text())


def command(args, *, env=None, timeout=20, check=True):
    try:
        r = subprocess.run(args, env=env, capture_output=True, text=True, timeout=timeout)
    except OSError:
        raise Failure('command-unavailable', 'blocked') from None
    except subprocess.TimeoutExpired:
        raise Failure('command-timeout', 'blocked') from None
    if check and r.returncode:
        # Never emit subprocess output: Docker/systemd may include credentials.
        raise Failure('command-failed')
    return r


def state_root():
    root = Path(os.environ.get('XDG_RUNTIME_DIR', '/run/user/' + str(os.getuid()))) / OWNER
    root.mkdir(mode=0o700, exist_ok=True)
    secure_dir(root)
    return root


def secure_dir(path):
    path = Path(path)
    st = path.lstat()
    if path.is_symlink() or not path.is_dir() or st.st_uid != os.getuid() or st.st_mode & 0o077:
        raise Failure('unsafe-directory', 'blocked')


def locked():
    root = state_root()
    path = root / 'lock'
    fd = os.open(path, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    st = os.fstat(fd)
    if st.st_uid != os.getuid() or st.st_mode & 0o077:
        os.close(fd)
        raise Failure('unsafe-lock', 'blocked')
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        os.close(fd)
        raise Failure('serialized-owner-busy', 'deferred') from None
    return fd


def host_sample():
    mem = {line.split(':')[0]: int(line.split()[1]) * 1024
           for line in Path('/proc/meminfo').read_text().splitlines()}
    vm = dict(line.split() for line in Path('/proc/vmstat').read_text().splitlines())
    psi = {}
    for line in Path('/proc/pressure/memory').read_text().splitlines():
        fields = line.split()
        psi[fields[0]] = float(dict(x.split('=') for x in fields[1:])['avg10'])
    return {'monotonic': time.monotonic(), 'availableBytes': mem['MemAvailable'],
            'swapUsedBytes': mem['SwapTotal'] - mem['SwapFree'],
            'swapPages': int(vm['pswpin']) + int(vm['pswpout']),
            'psiSome10': psi['some'], 'psiFull10': psi['full']}


def admission(first, second, needed, cfg):
    swap_rate = (second['swapPages'] - first['swapPages']) * os.sysconf('SC_PAGE_SIZE') / max(.01, second['monotonic'] - first['monotonic'])
    if min(first['availableBytes'], second['availableBytes']) < needed + cfg['reserve_mib'] * MIB:
        return 'host-headroom'
    if max(first['psiSome10'], second['psiSome10']) > cfg['psi_some'] or max(first['psiFull10'], second['psiFull10']) > cfg['psi_full']:
        return 'host-memory-pressure'
    if swap_rate > cfg['swap_rate_mib'] * MIB:
        return 'host-swap-activity'
    return None


def admit(run, cfg, needed, stage):
    first = host_sample()
    time.sleep(.3)
    second = host_sample()
    reason = admission(first, second, needed, cfg)
    save(run / ('admission-' + stage + '.json'), {'first': first, 'second': second,
         'neededBytes': needed, 'reserveBytes': cfg['reserve_mib'] * MIB, 'reason': reason})
    if reason:
        raise Failure(reason, 'deferred')


def inspect(kind, name):
    r = command(['docker', kind, 'inspect', name], check=False)
    if r.returncode:
        error = r.stderr.lower()
        if r.stdout.strip() == '[]' and name.lower() in error and ('no such' in error or 'not found' in error):
            return None
        raise Failure('docker-inspection-unavailable', 'cleanup-incomplete')
    items = json.loads(r.stdout)
    if len(items) != 1:
        raise Failure('ambiguous-docker-identity', 'cleanup-incomplete')
    return items[0]


def labels(item, kind):
    return item.get('Config', {}).get('Labels', {}) if kind == 'container' else item.get('Labels', {})


def identity(item, kind):
    return item['CreatedAt'] if kind == 'volume' else item['Id']


def system_state(unit):
    r = command(['systemctl', '--user', 'show', unit, '-p', 'ActiveState', '-p', 'SubState',
                 '-p', 'Result', '-p', 'ControlGroup', '-p', 'MainPID'], check=False)
    if r.returncode:
        raise Failure('supervisor-query-failed', 'blocked')
    return dict(line.split('=', 1) for line in r.stdout.splitlines() if '=' in line)


def cgroup_sample(group):
    base = Path('/sys/fs/cgroup') / group.lstrip('/')
    result = {'processes': 0, 'pssBytes': 0, 'browserPssBytes': 0, 'browserProcesses': 0,
              'headlessBrowserRoots': 0, 'shellProcesses': 0,
              'memoryCurrentBytes': 0, 'memoryPeakBytes': 0, 'oom': 0, 'oomKill': 0}
    try:
        result['memoryCurrentBytes'] = int((base / 'memory.current').read_text())
        result['memoryPeakBytes'] = int((base / 'memory.peak').read_text())
        events = dict(line.split() for line in (base / 'memory.events').read_text().splitlines())
        result['oom'], result['oomKill'] = int(events['oom']), int(events['oom_kill'])
        for pid in (base / 'cgroup.procs').read_text().split():
            try:
                p = Path('/proc') / pid
                argv = p.joinpath('cmdline').read_bytes().replace(b'\0', b' ')
                exe = p.joinpath('exe').resolve().name.lower()
                result['processes'] += 1
                result['browserProcesses'] += int('chrome' in exe or 'chromium' in exe)
                result['shellProcesses'] += int('headless_shell' in exe or b'headless_shell' in argv)
                result['headlessBrowserRoots'] += int(('chrome' in exe or 'chromium' in exe)
                                                      and b'--headless' in argv and b'--type=' not in argv)
                for line in p.joinpath('smaps_rollup').read_text().splitlines():
                    if line.startswith('Pss:'):
                        pss = int(line.split()[1]) * 1024
                        result['pssBytes'] += pss
                        if 'chrome' in exe or 'chromium' in exe:
                            result['browserPssBytes'] += pss
            except (OSError, ValueError):
                pass  # Processes can exit between the two procfs reads.
    except FileNotFoundError:
        pass
    return result


def measure(run, ledger, stage):
    group = system_state(ledger['unit']).get('ControlGroup', '')
    row = {'stage': stage, 'monotonic': time.monotonic(), 'host': host_sample(),
           'supervisor': cgroup_sample(group) if group else {}, 'docker': {}}
    record = ledger['resources'].get('container')
    if record:
        item = inspect('container', record['name'])
        if item:
            pid = item['State']['Pid']
            row['docker'] = {'running': item['State']['Running'], 'oomKilled': item['State']['OOMKilled'],
                             'exitCode': item['State']['ExitCode']}
            if pid:
                try:
                    cg = Path('/proc', str(pid), 'cgroup').read_text().strip().split('::', 1)[1]
                    row['docker'].update(cgroup_sample(cg))
                except (FileNotFoundError, IndexError):
                    pass
    try:
        fd = os.open(run / 'resources.jsonl', os.O_WRONLY | os.O_APPEND | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    except OSError:
        raise Failure('unsafe-metrics-path', 'blocked') from None
    with os.fdopen(fd, 'a') as f:
        f.write(json.dumps(row) + '\n')
    return row


def health(origin, route='healthz'):
    try:
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        with opener.open(origin + '/' + route, timeout=1) as response:
            return response.status == 200
    except (OSError, ValueError):
        return False


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def verify_image(cfg):
    item = inspect('image', cfg['image'])
    if not item or cfg['image'] not in item.get('RepoDigests', []) or item.get('Config', {}).get('Labels', {}).get('org.opencontainers.image.revision') != cfg['expected_revision']:
        raise Failure('image-digest-or-revision-mismatch', 'blocked')
    return item['Id']


def write_ledger(run, ledger):
    save(run / 'ownership.json', ledger)


def new_ledger(run, cfg):
    marker = secrets.token_hex(16)
    project = 'csp-accept-' + marker[:16]
    now = time.time()
    return {'schemaVersion': 1, 'owner': OWNER, 'uid': os.getuid(), 'runDir': str(run),
            'taskId': cfg['task_id'], 'marker': marker, 'project': project,
            'unit': cfg['unit'], 'createdEpoch': now, 'deadlineEpoch': now + cfg['timeout'],
            'image': cfg['image'], 'revision': cfg['expected_revision'], 'resources': {},
            'ports': [], 'cleanupComplete': False, 'leaseAcquired': False}


def lease_path():
    return state_root() / 'lease.json'


def verify_ledger(run):
    secure_dir(run)
    path = run / 'ownership.json'
    if path.is_symlink() or path.stat().st_uid != os.getuid() or path.stat().st_mode & 0o077:
        raise Failure('unsafe-ownership-file', 'cleanup-incomplete')
    ledger = load(path)
    if (ledger.get('owner') != OWNER or ledger.get('uid') != os.getuid()
            or ledger.get('runDir') != str(run) or not re.fullmatch(r'[0-9a-f]{32}', ledger.get('marker', ''))
            or ledger.get('project') != 'csp-accept-' + ledger['marker'][:16]
            or not re.fullmatch(r'csp-accept-[0-9a-f]{24}\.service', ledger.get('unit', ''))):
        raise Failure('invalid-ownership-ledger', 'cleanup-incomplete')
    return ledger


def acquire_lease(run, ledger):
    path = lease_path()
    if path.exists():
        old = load(path)
        old_run = Path(old['runDir'])
        old_ledger = verify_ledger(old_run)
        if old_ledger['marker'] != old['marker']:
            raise Failure('lease-identity-mismatch', 'cleanup-incomplete')
        state = system_state(old_ledger['unit'])
        if (state.get('ActiveState') not in ('inactive', 'failed') or state.get('ControlGroup')
                or time.time() < old_ledger['deadlineEpoch']):
            raise Failure('serialized-owner-busy', 'deferred')
        cleanup_resources(old_run, old_ledger)
        clear_lease(old_ledger)
    ledger['leaseAcquired'] = True
    write_ledger(run, ledger)
    save(path, {'runDir': str(run), 'marker': ledger['marker']})


def clear_lease(ledger):
    path = lease_path()
    if path.exists():
        entry = load(path)
        if entry != {'runDir': ledger['runDir'], 'marker': ledger['marker']}:
            raise Failure('lease-identity-mismatch', 'cleanup-incomplete')
        path.unlink()


def resource_labels(ledger):
    return {LABEL + 'owner': OWNER, LABEL + 'marker': ledger['marker'],
            LABEL + 'task': ledger['taskId'], LABEL + 'run-dir': ledger['runDir'],
            LABEL + 'deadline': str(ledger['deadlineEpoch']), LABEL + 'unit': ledger['unit'],
            'com.csp.isolated.owner': 'cloud-delivery',
            'com.csp.isolated.run-marker': ledger['marker']}


def owned_resources(ledger):
    """Validate *all* resources and relationships before making any deletion."""
    found = {}
    expected_labels = resource_labels(ledger)
    for kind, record in ledger['resources'].items():
        expected_name = ledger['project'] + {'container': '-app', 'network': '-net', 'volume': '-data'}[kind]
        if record['name'] != expected_name:
            raise Failure('resource-name-mismatch', 'cleanup-incomplete')
        item = inspect(kind, record['name'])
        if item is None:
            # Neither a CLI exit nor elapsed client timeout proves that the
            # daemon finished/cancelled its create. Even old records that lost
            # pending=True remain unknown if no identity was ever established.
            if record.get('pending') or not record.get('identity'):
                raise Failure('pending-docker-create', 'cleanup-incomplete')
            continue
        actual_labels = labels(item, kind) or {}
        if any(actual_labels.get(k) != v for k, v in expected_labels.items()):
            raise Failure('resource-ownership-mismatch', 'cleanup-incomplete')
        if record.get('identity') and identity(item, kind) != record['identity']:
            raise Failure('resource-identity-mismatch', 'cleanup-incomplete')
        found[kind] = item
    container = found.get('container')
    if container:
        if container['Image'] != ledger['imageId']:
            raise Failure('container-image-mismatch', 'cleanup-incomplete')
        mounts = container['Mounts']
        if len(mounts) != 1 or mounts[0].get('Name') != ledger['project'] + '-data' or mounts[0]['Destination'] != '/data':
            raise Failure('container-mount-mismatch', 'cleanup-incomplete')
        if set(container['NetworkSettings']['Networks']) != {ledger['project'] + '-net'}:
            raise Failure('container-network-mismatch', 'cleanup-incomplete')
        binds = container['HostConfig']['PortBindings']
        expected = [{'HostIp': '127.0.0.1', 'HostPort': str(p)} for p in ledger['ports']]
        if binds != {'18080/tcp': expected}:
            raise Failure('container-port-mismatch', 'cleanup-incomplete')
    network = found.get('network')
    if network and (not network['Internal'] or not set((network.get('Containers') or {}).keys()) <= ({container['Id']} if container else set())):
        raise Failure('network-foreign-member-or-not-internal', 'cleanup-incomplete')
    return found


def create_resource(run, ledger, kind, args, env=None):
    name = ledger['project'] + {'container': '-app', 'network': '-net', 'volume': '-data'}[kind]
    if inspect(kind, name) is not None:
        raise Failure('resource-name-collision', 'blocked')
    # Write intent BEFORE daemon side effect; pending creation is recoverable by
    # exact random marker+name even if SIGKILL lands before inspect records its ID.
    ledger['resources'][kind] = {'name': name, 'identity': None, 'pending': True,
                                 'requestStartedEpoch': time.time()}
    write_ledger(run, ledger)
    label_args = []
    for k, v in resource_labels(ledger).items():
        label_args += ['--label', k + '=' + v]
    response = command(['docker', kind, 'create'] + label_args + args + [name] if kind != 'container'
                       else ['docker', 'container', 'create'] + label_args + ['--name', name] + args,
                       env=env, timeout=30, check=False)
    # The CLI provides no structured daemon rejection receipt for nonzero exits
    # (including killed clients). Leave the create unknown on *any* such result.
    if response.returncode:
        raise Failure('docker-' + kind + '-creation-unacknowledged')
    item = inspect(kind, name)
    if not item:
        raise Failure('created-resource-missing')
    if any((labels(item, kind) or {}).get(k) != v for k, v in resource_labels(ledger).items()):
        raise Failure('resource-ownership-mismatch', 'cleanup-incomplete')
    # One atomic ledger write: pending clears only with an inspected, exact
    # owned identity. A crash before this write leaves the recoverable intent.
    ledger['resources'][kind].update(identity=identity(item, kind), pending=False,
                                      creationEvidence='acknowledged-and-inspected')
    write_ledger(run, ledger)
    return item


def setup(run, cfg, ledger):
    ledger['imageId'] = verify_image(cfg)
    write_ledger(run, ledger)
    token = 'synthetic-' + secrets.token_hex(24)
    private = run / 'private'
    save(private / 'auth-secrets.json', {'adminToken': token})
    create_resource(run, ledger, 'network', ['--internal'])
    create_resource(run, ledger, 'volume', [])
    port = free_port()
    ledger['ports'] = [port]
    write_ledger(run, ledger)
    # Environment values are never arguments; Docker inspect is retained private.
    env = os.environ.copy()
    env['CSP_ADMIN_TOKEN'] = token
    item = create_resource(run, ledger, 'container', [
        '--pull=never', '--memory', str(cfg['docker_memory_mib']) + 'm',
        '--memory-swap', str(cfg['docker_memory_mib']) + 'm', '--cpus', str(cfg['docker_cpus']),
        '--pids-limit', str(cfg['docker_pids']), '--restart=no',
        '--network', ledger['project'] + '-net', '--publish', '127.0.0.1:' + str(port) + ':18080',
        '--mount', 'type=volume,src=' + ledger['project'] + '-data,dst=/data',
        '--env', 'CSP_ADMIN_TOKEN', '--env', 'CSP_ADDR=0.0.0.0:18080',
        '--env', 'CSP_DB_PATH=/data/csp-v1.db', '--env', 'CSP_FETCH_PROXY=',
        cfg['image'], 'serve', '--disable-subscription-scheduler', '--disable-probe-coordinator'], env)
    host = item['HostConfig']
    if (host['Memory'] != cfg['docker_memory_mib'] * MIB or host['MemorySwap'] != host['Memory']
            or host['PidsLimit'] != cfg['docker_pids'] or host['NanoCpus'] != int(cfg['docker_cpus'] * 1e9)):
        raise Failure('docker-budget-not-applied', 'blocked')
    save(run / 'docker-budget.json', {k: host[k] for k in ('Memory', 'MemorySwap', 'PidsLimit', 'NanoCpus')})
    command(['docker', 'start', item['Id']])
    origin = 'http://127.0.0.1:' + str(port)
    direct = None
    ready_until = min(time.time() + 25, ledger['deadlineEpoch'])
    while time.time() < ready_until:
        if health(origin) and health(origin, 'readyz'):
            break
        item = inspect('container', item['Id'])
        if not item['State']['Running']:
            raise Failure('service-exited-before-ready')
        ip = item['NetworkSettings']['Networks'][ledger['project'] + '-net']['IPAddress']
        direct = 'http://' + ip + ':18080'
        if health(direct) and not health(origin):
            # Internal bridges on some hosts don't publish to loopback. The
            # forwarder stays in the owner's cgroup, not a detached daemon.
            command([sys.executable, str(SELF), '_forward-check', str(port)], timeout=2)
            log = (private / 'forwarder.log').open('ab')
            subprocess.Popen([sys.executable, str(SELF), '_forward', str(port), ip], stdout=log, stderr=log)
            log.close()
        measure(run, ledger, 'prepare')
        time.sleep(.3)
    else:
        raise Failure('service-readiness-timeout')
    item = inspect('container', ledger['project'] + '-app')
    checksum = command(['docker', 'exec', item['Id'], 'sha256sum', '/app/csp']).stdout.split()[0]
    if not re.fullmatch('[0-9a-f]{64}', checksum):
        raise Failure('binary-checksum-invalid')
    manifest = {'schemaVersion': 1, 'taskId': cfg['task_id'], 'sourceSha': cfg['expected_revision'],
                'artifactKind': 'oci-image', 'imageDigest': cfg['image'], 'binaryChecksum': checksum,
                'origin': origin, 'url': origin, 'allowedOrigins': [origin],
                'authSecretFile': str(private / 'auth-secrets.json'), 'authSecretField': 'adminToken',
                'ownershipFile': str(run / 'ownership.json'),
                'deadlineUtc': dt.datetime.fromtimestamp(ledger['deadlineEpoch'], dt.timezone.utc).isoformat(),
                'instanceId': ledger['project'], 'health': 'healthy'}
    save(private / 'instance.json', manifest)
    ledger['binaryChecksum'] = checksum
    write_ledger(run, ledger)
    measure(run, ledger, 'ready')
    return manifest


def require_owner(ledger):
    if os.environ.get('INVOCATION_ID') is None or ledger['unit'] not in Path('/proc/self/cgroup').read_text():
        raise Failure('requires-owning-systemd-service', 'blocked')


def verify_supervisor_budget(run, cfg, ledger):
    group = system_state(ledger['unit']).get('ControlGroup', '')
    if not group:
        raise Failure('supervisor-cgroup-missing', 'blocked')
    base = Path('/sys/fs/cgroup') / group.lstrip('/')
    limits = {key: (base / key).read_text().strip()
              for key in ('memory.max', 'memory.swap.max', 'pids.max', 'cpu.max')}
    quota, period = limits['cpu.max'].split()
    if (limits['memory.max'] != str(cfg['memory_mib'] * MIB)
            or limits['memory.swap.max'] != '0' or limits['pids.max'] != str(cfg['pids'])
            or quota == 'max' or abs(int(quota) / int(period) - int(cfg['cpus'] * 100) / 100) > .001):
        raise Failure('supervisor-budget-not-applied', 'blocked')
    save(run / 'supervisor-budget.json', limits)


def validate_workload_sample(row, cfg, previous_host=None):
    """The same service/browser/resource invariants apply through the final sample."""
    sup, docker = row['supervisor'], row['docker']
    if sup.get('shellProcesses'):
        raise Failure('headless-shell-not-full-chrome')
    if cfg['phase'] == 'api' and sup.get('browserProcesses'):
        raise Failure('browser-in-api-phase')
    if any(sample.get(key) for sample in (sup, docker) for key in ('oom', 'oomKill')) or docker.get('oomKilled'):
        raise Failure('owned-memory-limit')
    if docker.get('running') is not True:
        raise Failure('service-exited' if docker.get('running') is False else 'service-state-unavailable')
    if previous_host is not None:
        pressure_reason = admission(previous_host, row['host'], 0, cfg)
        if pressure_reason:
            raise Failure(pressure_reason + '-during-workload', 'deferred')


def worker(run):
    cfg = load(run / 'private' / 'config.json')
    ledger = verify_ledger(run)
    require_owner(ledger)
    os.environ['CSP_ACCEPTANCE_OWNER_UNIT'] = ledger['unit']
    status, reason, code, consumer_code = 'failed', 'worker-interrupted', 1, None
    observed_browser = False
    lock = None
    try:
        lock = locked()
        acquire_lease(run, ledger)
        verify_supervisor_budget(run, cfg, ledger)
        need = (cfg['docker_memory_mib'] + cfg['memory_mib']) * MIB
        admit(run, cfg, need, 'prepare')
        measure(run, ledger, 'admitted')
        setup(run, cfg, ledger)
        row = measure(run, ledger, 'before-consumer')
        validate_workload_sample(row, cfg)
        remaining = max(0, cfg['memory_mib'] * MIB - row['supervisor']['memoryCurrentBytes'])
        remaining += max(0, cfg['docker_memory_mib'] * MIB - row['docker'].get('memoryCurrentBytes', 0))
        admit(run, cfg, remaining, cfg['phase'])
        env = os.environ.copy()
        private = run / 'private'
        env.update(CSP_ACCEPTANCE_INSTANCE=str(private / 'instance.json'),
                   CSP_ACCEPTANCE_PHASE=cfg['phase'], CSP_ACCEPTANCE_RUN_DIR=str(run),
                   HOME=str(private / 'home'), TMPDIR=str(private / 't'),
                   XDG_CONFIG_HOME=str(private / 'home' / 'config'),
                   XDG_CACHE_HOME=str(private / 'home' / 'cache'),
                   XDG_DATA_HOME=str(private / 'home' / 'data'))
        output = (run / 'private' / 'consumer.log').open('ab')
        proc = subprocess.Popen(cfg['consumer'], cwd=ROOT, env=env, stdout=output, stderr=output)
        output.close()
        # Reuse the before-consumer sample: the first trend window must include
        # the admission interval, not a few milliseconds of process spawning.
        previous = row['host']

        def observe_consumer(stage):
            nonlocal previous, observed_browser
            sample = measure(run, ledger, stage)
            # Observation is a fact even if another invariant rejects this sample.
            observed_browser = sample['supervisor'].get('headlessBrowserRoots', 0) > 0 or observed_browser
            validate_workload_sample(sample, cfg, previous)
            previous = sample['host']

        while proc.poll() is None:
            observe_consumer(cfg['phase'])
            time.sleep(.5)
        consumer_code = proc.returncode
        observe_consumer('consumer-exited')
        if consumer_code:
            raise Failure('consumer-exit')
        if cfg['phase'] == 'ui' and not observed_browser:
            raise Failure('ui-consumer-without-observed-headless-browser')
        status, reason, code = 'passed', 'consumer-and-service-completed', 0
    except Failure as e:
        status, reason, code = e.status, e.reason, EXIT[e.status]
    except Exception:
        status, reason, code = 'failed', 'worker-internal-error', 1
    finally:
        save(run / 'outcome.json', {'status': status, 'reason': reason, 'consumerExit': consumer_code,
                                   'exitCode': code, 'observedHeadlessBrowser': observed_browser})
        # Do NOT clean here: systemd kills descendants first, then ExecStopPost
        # owns Docker cleanup even when this finally is never run (SIGKILL/OOM).
        if lock is not None:
            os.close(lock)
    return code


def cleanup_resources(run, ledger):
    ledger['cleanupComplete'] = False
    write_ledger(run, ledger)
    found = owned_resources(ledger)
    # An exact owned resource observed after an unknown create can be reconciled.
    # Freeze its identity *before* deletion, so interruption during cleanup cannot
    # confuse resolved absence with an operation whose outcome is still unknown.
    for kind, item in found.items():
        record = ledger['resources'][kind]
        if record.get('pending') or not record.get('identity'):
            record.update(identity=identity(item, kind), pending=False,
                          creationEvidence='reconciled-exact-resource')
    write_ledger(run, ledger)
    # Remove exact IDs, never compose down/prune/project-wide --remove-orphans.
    for kind in KINDS:
        item = found.get(kind)
        if item is not None:
            target = item['Name'] if kind == 'volume' else item['Id']
            args = ['docker', kind, 'rm'] + (['--force'] if kind == 'container' else []) + [target]
            r = command(args, timeout=6, check=False)
            if r.returncode:
                raise Failure('docker-removal-failed', 'cleanup-incomplete')
    for kind, record in ledger['resources'].items():
        if inspect(kind, record['name']) is not None:
            raise Failure('docker-resource-remains', 'cleanup-incomplete')
    browser_observation = run / 'browser-observation.json'
    extra_ports = []
    if browser_observation.exists():
        observation = load(browser_observation)
        if type(observation.get('debugPort')) is not int or not 0 < observation['debugPort'] < 65536:
            raise Failure('invalid-browser-port-evidence', 'cleanup-incomplete')
        extra_ports.append(observation['debugPort'])
    for port in ledger['ports'] + extra_ports:
        with socket.socket() as s:
            s.settimeout(.2)
            if s.connect_ex(('127.0.0.1', port)) == 0:
                raise Failure('owned-port-still-listening', 'cleanup-incomplete')
    private = run / 'private'
    if private.is_symlink():
        raise Failure('private-directory-symlink', 'cleanup-incomplete')
    if private.exists():
        # Raw failure evidence is private and never part of the export allowlist.
        # Preserve diagnostics, not credentials, profiles, or arbitrary files.
        outcome = load(run / 'outcome.json') if (run / 'outcome.json').exists() else {}
        # Retain only named local evidence, never profiles/auth/config/trace globs.
        evidence_names = ('ui.png', 'failure.png') + (('consumer.log', 'chrome.log') if outcome.get('status') != 'passed' else ())
        for name in evidence_names:
            source = private / name
            if not source.is_file() or source.is_symlink() or source.stat().st_size > 10 * MIB:
                continue
            evidence = run / 'evidence-private'
            evidence.mkdir(mode=0o700, exist_ok=True)
            secure_dir(evidence)
            if source.suffix == '.log':
                text = source.read_text(errors='replace')
                auth = private / 'auth-secrets.json'
                if auth.exists():
                    text = text.replace(load(auth)['adminToken'], '[REDACTED]')
                (evidence / name).write_text(text)
            else:
                shutil.copyfile(source, evidence / name)
            (evidence / name).chmod(0o600)
        shutil.rmtree(private)
    ledger['cleanupComplete'] = True
    write_ledger(run, ledger)


def stop_post(run):
    ledger = verify_ledger(run)
    require_owner(ledger)
    result = os.environ.get('SERVICE_RESULT', 'unknown')
    outcome_path = run / 'outcome.json'
    outcome = load(outcome_path) if outcome_path.exists() else {'status': 'failed', 'reason': 'supervisor-' + result, 'exitCode': 1, 'consumerExit': None}
    if result not in ('success', 'exit-code') or (result == 'exit-code' and outcome['status'] == 'passed'):
        outcome.update(status='deadline' if result == 'timeout' else 'failed',
                       reason='supervisor-' + result, exitCode=124 if result == 'timeout' else 1)
    if (run / 'cancelled.json').exists():
        outcome.update(status='cancelled', reason='caller-cancelled', exitCode=130)
    summary = {**outcome, 'schemaVersion': 1, 'taskId': ledger['taskId'], 'sourceSha': ledger['revision'],
               'artifactKind': 'oci-image', 'imageDigest': ledger['image'],
               'binaryChecksum': ledger.get('binaryChecksum'), 'supervisorResult': result,
               'cleanupComplete': False}
    lock = None
    try:
        if ledger['leaseAcquired'] or ledger['resources']:
            lock = locked()
        if ledger['resources']:
            measure(run, ledger, 'stop-post')
        cleanup_resources(run, ledger)
        if ledger['leaseAcquired']:
            clear_lease(ledger)
        summary['cleanupComplete'] = True
    except Failure as e:
        summary.update(status='cleanup-incomplete', reason=e.reason, exitCode=4)
    except Exception:
        summary.update(status='cleanup-incomplete', reason='cleanup-internal-error', exitCode=4)
    finally:
        save(run / 'summary.json', summary)
        if lock is not None:
            os.close(lock)
    return 0 if summary['cleanupComplete'] else 4


def launch(cfg):
    run = Path(cfg['run_dir']).absolute()
    if run.exists() or run.is_symlink():
        raise Failure('run-directory-must-be-new', 'blocked')
    # Require a real, non-world-writable parent; never follow a supplied symlink.
    if run.parent.resolve() != run.parent or run.parent.stat().st_uid != os.getuid() or run.parent.stat().st_mode & 0o022:
        raise Failure('unsafe-run-parent', 'blocked')
    run.mkdir(mode=0o700)
    private = run / 'private'
    private.mkdir(mode=0o700)
    for name in ('home', 't'):
        (private / name).mkdir(mode=0o700)
    cfg['unit'] = 'csp-accept-' + secrets.token_hex(12) + '.service'
    cfg['run_dir'] = str(run)
    save(private / 'config.json', cfg)
    ledger = new_ledger(run, cfg)
    write_ledger(run, ledger)
    unit = cfg['unit']
    # Paths are quoted using systemd's command-line syntax, not shell syntax.
    quoted = lambda value: '"' + str(value).replace('\\', '\\\\').replace('"', '\\"').replace('%', '%%') + '"'
    post = ' '.join(quoted(x) for x in (sys.executable, SELF, '_stop-post', run))
    args = ['systemd-run', '--user', '--quiet', '--collect', '--unit=' + unit, '--service-type=exec',
            '--property=RuntimeMaxSec=' + str(cfg['timeout']), '--property=TimeoutStopSec=30',
            '--property=KillMode=control-group', '--property=SendSIGKILL=yes',
            '--property=MemoryMax=' + str(cfg['memory_mib']) + 'M', '--property=MemorySwapMax=0',
            '--property=CPUQuota=' + str(int(cfg['cpus'] * 100)) + '%',
            '--property=TasksMax=' + str(cfg['pids']), '--property=OOMPolicy=stop',
            '--property=StandardOutput=null', '--property=StandardError=null',
            '--property=ExecStopPost=' + post, sys.executable, str(SELF), '_worker', str(run)]
    r = command(args, check=False)
    if r.returncode:
        cleanup_resources(run, ledger)
        save(run / 'summary.json', {'schemaVersion': 1, 'status': 'blocked', 'reason': 'supervisor-unavailable', 'exitCode': 2, 'cleanupComplete': True})
        raise Failure('supervisor-unavailable', 'blocked')
    cancelled = False
    def cancel(signum, frame):
        nonlocal cancelled
        cancelled = True
    old_handlers = {sig: signal.signal(sig, cancel) for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)}
    try:
        while True:
            if cancelled:
                save(run / 'cancelled.json', {'cancelled': True})
                command(['systemctl', '--user', 'stop', '--no-block', unit], check=False)
                cancelled = False
            state = system_state(unit)
            if state.get('ActiveState') in ('inactive', 'failed'):
                break
            time.sleep(.3)
        if not (run / 'summary.json').exists():
            raise Failure('stop-post-summary-missing', 'cleanup-incomplete')
        summary = load(run / 'summary.json')
        if summary['cleanupComplete'] and state.get('ControlGroup'):
            summary.update(status='cleanup-incomplete', reason='supervisor-cgroup-remains', exitCode=4,
                           cleanupComplete=False)
            save(run / 'summary.json', summary)
        print(json.dumps({'status': summary['status'], 'reason': summary['reason'], 'summary': str(run / 'summary.json')}))
        return summary['exitCode']
    finally:
        for sig, handler in old_handlers.items():
            signal.signal(sig, handler)
        # Caller SIGKILL bypasses this: RuntimeMaxSec still bounds the owner.
        if system_state(unit).get('ActiveState') in ('inactive', 'failed'):
            command(['systemctl', '--user', 'reset-failed', unit], check=False)


def recover(run, dry_run=False):
    ledger = verify_ledger(run)
    state = system_state(ledger['unit'])
    if state.get('ControlGroup') and state.get('ActiveState') in ('inactive', 'failed'):
        raise Failure('owner-cgroup-not-empty', 'cleanup-incomplete')
    if state.get('ActiveState') not in ('inactive', 'failed'):
        if dry_run:
            raise Failure('owner-still-active', 'blocked')
        command(['systemctl', '--user', 'stop', ledger['unit']], timeout=100)
        summary = load(run / 'summary.json')
        return summary['exitCode'] if not summary['cleanupComplete'] else 0
    fd = locked()
    try:
        owned_resources(ledger)
        if not dry_run:
            cleanup_resources(run, ledger)
            if ledger['leaseAcquired'] and lease_path().exists():
                clear_lease(ledger)
            save(run / 'recovery.json', {'cleanupComplete': True, 'expired': time.time() >= ledger['deadlineEpoch']})
        return 0
    finally:
        os.close(fd)


def export(run, destination):
    """Construct a fresh public document: never copy a private file by glob."""
    summary = load(run / 'summary.json')
    allowed = ('schemaVersion', 'status', 'reason', 'exitCode', 'consumerExit', 'cleanupComplete',
               'sourceSha', 'artifactKind', 'imageDigest', 'binaryChecksum', 'supervisorResult')
    result = {'summary': {k: summary[k] for k in allowed if k in summary}, 'resources': []}
    # Validate fixed strings as well as keys: reject injected secret-canary text.
    if summary.get('status') not in EXIT:
        raise Failure('unsafe-export-status', 'blocked')
    if summary.get('sourceSha') and not re.fullmatch('[0-9a-f]{40}', summary['sourceSha']):
        raise Failure('unsafe-export-revision', 'blocked')
    result['summary'].pop('reason', None)  # Freeform failures remain private.
    for key in ('schemaVersion', 'exitCode', 'consumerExit'):
        if key in result['summary'] and result['summary'][key] is not None and type(result['summary'][key]) is not int:
            raise Failure('unsafe-export-numeric-field', 'blocked')
    if type(result['summary'].get('cleanupComplete')) is not bool or result['summary'].get('artifactKind', 'oci-image') != 'oci-image':
        raise Failure('unsafe-export-summary-field', 'blocked')
    if 'imageDigest' in result['summary']:
        result['summary']['imageDigest'] = result['summary']['imageDigest'].rsplit('@', 1)[-1]
        if not re.fullmatch('sha256:[0-9a-f]{64}', result['summary']['imageDigest']):
            raise Failure('unsafe-export-digest', 'blocked')
    if result['summary'].get('binaryChecksum') and not re.fullmatch('[0-9a-f]{64}', result['summary']['binaryChecksum']):
        raise Failure('unsafe-export-checksum', 'blocked')
    if result['summary'].get('supervisorResult') not in (None, 'success', 'exit-code', 'signal', 'core-dump', 'watchdog', 'timeout', 'oom-kill', 'resources', 'protocol', 'start-limit-hit'):
        raise Failure('unsafe-export-supervisor-result', 'blocked')
    metrics = run / 'resources.jsonl'
    if metrics.exists():
        for line in metrics.read_text().splitlines():
            row = json.loads(line)
            if row.get('stage') not in ('admitted', 'prepare', 'ready', 'before-consumer', 'api', 'ui', 'consumer-exited', 'stop-post'):
                continue
            if type(row.get('monotonic')) not in (int, float):
                raise Failure('unsafe-export-time', 'blocked')
            clean = {'stage': row['stage'], 'monotonic': row['monotonic']}
            for group in ('host', 'supervisor', 'docker'):
                allowed_metrics = {'monotonic', 'availableBytes', 'swapUsedBytes', 'swapPages', 'psiSome10', 'psiFull10',
                                   'processes', 'pssBytes', 'browserPssBytes', 'browserProcesses', 'headlessBrowserRoots', 'shellProcesses', 'memoryCurrentBytes',
                                   'memoryPeakBytes', 'oom', 'oomKill', 'running', 'oomKilled', 'exitCode'}
                clean[group] = {k: v for k, v in row.get(group, {}).items() if k in allowed_metrics and type(v) in (int, float, bool)}
            result['resources'].append(clean)
    if destination.exists():
        raise Failure('export-destination-must-be-new', 'blocked')
    save(destination, result)
    return 0


def forward(port, ip):
    import select
    import socketserver
    class Handler(socketserver.BaseRequestHandler):
        def handle(self):
            with socket.create_connection((ip, 18080), timeout=3) as upstream:
                peers = (self.request, upstream)
                while True:
                    ready, _, _ = select.select(peers, [], [], 5)
                    if not ready:
                        continue
                    for source in ready:
                        data = source.recv(65536)
                        if not data:
                            return
                        (upstream if source is self.request else self.request).sendall(data)
    class Server(socketserver.ThreadingTCPServer):
        allow_reuse_address = True
        daemon_threads = True
    with Server(('127.0.0.1', port), Handler) as server:
        server.serve_forever()


def parser():
    ap = argparse.ArgumentParser(description=__doc__)
    sub = ap.add_subparsers(dest='action', required=True)
    run = sub.add_parser('run')
    run.add_argument('--task-id', required=True)
    run.add_argument('--run-dir', required=True)
    run.add_argument('--image', required=True)
    run.add_argument('--expected-revision', required=True)
    run.add_argument('--phase', required=True, choices=('api', 'ui'))
    run.add_argument('--timeout', required=True, type=int)
    run.add_argument('--memory-mib', type=int)
    run.add_argument('--docker-memory-mib', type=int, default=256)
    run.add_argument('--reserve-mib', type=int, default=512)
    run.add_argument('--cpus', type=float, default=1)
    run.add_argument('--docker-cpus', type=float, default=.5)
    run.add_argument('--pids', type=int, default=256)
    run.add_argument('--docker-pids', type=int, default=128)
    run.add_argument('--psi-some', type=float, default=1)
    run.add_argument('--psi-full', type=float, default=.5)
    run.add_argument('--swap-rate-mib', type=float, default=16)
    run.add_argument('consumer', nargs=argparse.REMAINDER)
    for name in ('cleanup', 'recover'):
        cp = sub.add_parser(name)
        cp.add_argument('--run-dir', required=True)
        cp.add_argument('--dry-run', action='store_true')
    ex = sub.add_parser('export')
    ex.add_argument('--run-dir', required=True)
    ex.add_argument('--output', required=True)
    check = sub.add_parser('check')
    check.add_argument('--image', required=True)
    check.add_argument('--expected-revision', required=True)
    return ap


def main():
    os.umask(0o077)
    if len(sys.argv) > 1 and sys.argv[1].startswith('_'):
        action = sys.argv[1]
        if action in ('_forward', '_forward-check'):
            unit = os.environ.get('CSP_ACCEPTANCE_OWNER_UNIT')
            if not unit or not re.fullmatch(r'csp-accept-[0-9a-f]{24}\.service', unit):
                raise Failure('forwarder-requires-owner', 'blocked')
            require_owner({'unit': unit})
        if action == '_forward':
            forward(int(sys.argv[2]), sys.argv[3])
            return 0
        if action == '_forward-check':
            with socket.socket() as s:
                s.bind(('127.0.0.1', int(sys.argv[2])))
            return 0
        if action not in ('_worker', '_stop-post'):
            raise Failure('unknown-internal-action', 'blocked')
        run = Path(sys.argv[2])
        return worker(run) if action == '_worker' else stop_post(run)
    args = vars(parser().parse_args())
    action = args.pop('action')
    if action == 'run':
        args['consumer'] = args['consumer'][1:] if args['consumer'][:1] == ['--'] else args['consumer']
        args['memory_mib'] = args['memory_mib'] or (512 if args['phase'] == 'ui' else 128)
        if (not re.fullmatch('[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}', args['task_id'])
                or not re.fullmatch(r'[^\s]+@sha256:[0-9a-f]{64}', args['image'])
                or not re.fullmatch('[0-9a-f]{40}', args['expected_revision'])
                or not args['consumer'] or not 5 <= args['timeout'] <= 3600
                or any(args[k] <= 0 for k in ('memory_mib', 'docker_memory_mib', 'reserve_mib', 'cpus', 'docker_cpus', 'pids', 'docker_pids', 'psi_some', 'psi_full', 'swap_rate_mib'))):
            raise Failure('invalid-run-parameters', 'blocked')
        return launch(args)
    if action in ('cleanup', 'recover'):
        return recover(Path(args['run_dir']).absolute(), args['dry_run'])
    if action == 'export':
        return export(Path(args['run_dir']).absolute(), Path(args['output']).absolute())
    verify_image(args)
    return 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except Failure as exc:
        print(json.dumps({'status': exc.status, 'reason': exc.reason}), file=sys.stderr)
        sys.exit(EXIT[exc.status])
