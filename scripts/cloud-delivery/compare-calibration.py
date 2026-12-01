#!/usr/bin/env python3
"""Compare observed, same-scene local lifecycles; never fill missing metrics with zero."""
import argparse
import json
import math
from pathlib import Path


def number(value, field):
    if type(value) not in (int, float) or not math.isfinite(value) or value < 0:
        raise ValueError('missing or invalid measurement: ' + field)
    return value


def oom_observation(samples, include_docker_state=False):
    """Cgroup counters are cumulative: report observation, not a sum of samples.

    Missing values or a decrease make coverage unknown. Positive observations
    remain recorded, but cannot turn incomplete coverage into a known total.
    """
    missing, reset, positive = not samples, False, False
    previous = {}
    for sample in samples:
        for key in ('oom', 'oomKill'):
            value = sample.get(key)
            if type(value) is not int or value < 0:
                missing = True
                continue
            positive = positive or value > 0
            if key in previous and value < previous[key]:
                reset = True
            previous[key] = value
        if include_docker_state:
            killed = sample.get('oomKilled')
            if type(killed) is not bool:
                missing = True
            else:
                positive = positive or killed
    complete = not missing and not reset
    return {'status': 'complete' if complete else 'unknown',
            'observedAny': positive if complete else None,
            'observedPositive': positive, 'missingData': missing, 'counterReset': reset}


def read_run(directory):
    summary = json.loads((directory / 'summary.json').read_text())
    business = json.loads((directory / 'business-result.json').read_text())
    browser = json.loads((directory / 'browser-observation.json').read_text())
    rows = [json.loads(line) for line in (directory / 'resources.jsonl').read_text().splitlines()]
    if (summary.get('status') != 'passed' or summary.get('cleanupComplete') is not True
            or type(summary.get('exitCode')) is not int or summary['exitCode'] != 0
            or type(summary.get('consumerExit')) is not int or summary['consumerExit'] != 0):
        raise ValueError('not a successfully reclaimed run with successful consumer exit')
    if business.get('status') != 'passed' or browser.get('passed') is not True:
        raise ValueError('business UI unverified')
    if browser.get('exitObserved') is not True:
        raise ValueError('browser exit was not observed')
    code, exit_signal = browser.get('exitCode'), browser.get('exitSignal')
    if not ((type(code) is int and code == 0 and exit_signal is None)
            or (code is None and exit_signal == 'SIGTERM')):
        raise ValueError('successful browser exit receipt is missing')
    start = number(browser.get('startedMonotonic'), 'browser.startedMonotonic')
    end = number(browser.get('endedMonotonic'), 'browser.endedMonotonic')
    if end <= start:
        raise ValueError('browser lifetime must have ordered observed endpoints')
    # An integration interval is required, not an arbitrary workload/sample count.
    if len(rows) < 2:
        raise ValueError('resource samples do not contain an integration interval')
    times, browser_pss, docker_pss, host_available, docker_samples = [], [], [], [], []
    for row in rows:
        times.append(number(row.get('monotonic'), 'sample.monotonic'))
        browser_pss.append(number(row.get('supervisor', {}).get('browserPssBytes'), 'supervisor.browserPssBytes'))
        host_available.append(number(row.get('host', {}).get('availableBytes'), 'host.availableBytes'))
        docker = row.get('docker')
        # This stage explicitly precedes Docker creation. Missing data in any
        # applicable stage is an evidence gap, not a zero-memory container.
        if row.get('stage') == 'admitted' and docker == {}:
            continue
        if not isinstance(docker, dict):
            raise ValueError('missing Docker measurement')
        docker_pss.append(number(docker.get('pssBytes'), 'docker.pssBytes'))
        docker_samples.append(docker)
    if any(b <= a for a, b in zip(times, times[1:])):
        raise ValueError('resource sample times are not strictly increasing')
    if times[0] > start or times[-1] < end:
        raise ValueError('resource samples do not span the observed browser lifetime')
    if not docker_pss:
        raise ValueError('no applicable Docker PSS measurement')
    area = 0
    for index, (left, right) in enumerate(zip(times, times[1:])):
        # Left-held samples, clipped to the actually observed browser lifetime.
        duration = max(0, min(right, end) - max(left, start))
        area += browser_pss[index] * duration
    supervisor_oom = oom_observation([row['supervisor'] for row in rows])
    docker_oom = oom_observation(docker_samples, include_docker_state=True)
    known_oom = supervisor_oom['status'] == docker_oom['status'] == 'complete'
    return {'mode': business['mode'], 'sourceSha': summary['sourceSha'], 'imageDigest': summary['imageDigest'],
            'scene': business['scene'], 'chrome': browser['version'], 'executable': browser['executable'],
            'browserLifetimeSeconds': end - start,
            'sampledBrowserPssMiBSeconds': area / 1024**2,
            'peakBrowserPssMiB': max(browser_pss) / 1024**2,
            'peakDockerPssMiB': max(docker_pss) / 1024**2,
            'hostAvailableRangeMiB': [min(host_available) / 1024**2, max(host_available) / 1024**2],
            'oom': {'observedAny': (supervisor_oom['observedAny'] or docker_oom['observedAny']) if known_oom else None,
                    'supervisor': supervisor_oom, 'docker': docker_oom}}


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--early', required=True, type=Path)
    ap.add_argument('--late', required=True, type=Path)
    ap.add_argument('--output', required=True, type=Path)
    args = ap.parse_args()
    early, late = read_run(args.early), read_run(args.late)
    if early['mode'] != 'early' or late['mode'] != 'late':
        raise ValueError('early and late modes required')
    for key in ('sourceSha', 'imageDigest', 'scene', 'chrome', 'executable'):
        if early[key] != late[key]:
            raise ValueError('comparison identity mismatch: ' + key)
    report = {'early': early, 'late': late,
              'browserLifetimeReductionSeconds': early['browserLifetimeSeconds'] - late['browserLifetimeSeconds'],
              'sampledBrowserPssMiBSecondsReduction': early['sampledBrowserPssMiBSeconds'] - late['sampledBrowserPssMiBSeconds'],
              'limits': 'One protected lifecycle comparison: same real DNS scene, controlled 3-second API preparation. '
                        'Lifetime endpoints are launch attempt/observed process exit, not exact kernel timestamps. '
                        'PSS area uses left-held samples clipped to that lifetime; sampling is non-atomic, '
                        'can miss peaks/transitions and is not exact memory-time. OOM fields report whether '
                        'nonzero cumulative counters or OOMKilled were observed, not event totals; missing '
                        'or reset counters make coverage unknown. Not raw historical startup replay, '
                        'universal capacity, or a claim of lower active Chrome peak.'}
    with args.output.open('x') as f:
        json.dump(report, f, indent=2, allow_nan=False)
        f.write('\n')


if __name__ == '__main__':
    main()
