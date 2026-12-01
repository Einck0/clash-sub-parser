// Offline contracts: event peers only; no Chrome, systemd, Docker or project build.
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import test from 'node:test';
import { observeBrowserExit, settleBrowser } from '../../scripts/cloud-delivery/calibrate-ui.mjs';

class BrowserPeer extends EventEmitter {
  constructor(onKill = () => true) { super(); this.onKill = onKill; this.unreferenced = false; }
  kill(signal) { return this.onKill(signal); }
  unref() { this.unreferenced = true; }
}

test('TERM acknowledgement without an exit event cannot report PASS or a lifetime', async () => {
  const browser = new BrowserPeer();
  const observation = observeBrowserExit(browser);
  const result = await settleBrowser(browser, observation, { status: 'passed', scene: 'synthetic-test' }, 1);
  assert.equal(result.status, 'failed');
  assert.equal(result.reason, 'browser-exit-unobserved');
  assert.equal(observation.exitObserved, false);
  assert.equal(observation.endedMonotonic, null);
  assert.equal(observation.exitCode, null);
  assert.equal(observation.exitSignal, null);
  assert.equal(browser.unreferenced, true);
});

test('actual exit receipt retains its observation time rather than finalization time', async () => {
  const browser = new BrowserPeer(() => { throw new Error('already exited must not be signalled'); });
  const observation = observeBrowserExit(browser);
  browser.emit('exit', 0, null);
  const end = observation.endedMonotonic;
  const result = await settleBrowser(browser, observation, { status: 'passed' }, 1);
  assert.equal(result.status, 'passed');
  assert.equal(observation.exitObserved, true);
  assert.equal(Number.isFinite(end), true);
  assert.equal(observation.endedMonotonic, end);
  assert.equal(browser.unreferenced, false);
});

test('requested TERM plus actual exit receipt allows successful shutdown', async () => {
  const browser = new BrowserPeer(signal => { queueMicrotask(() => browser.emit('exit', null, signal)); return true; });
  const observation = observeBrowserExit(browser);
  const result = await settleBrowser(browser, observation, { status: 'passed' }, 100);
  assert.equal(result.status, 'passed');
  assert.equal(observation.exitSignal, 'SIGTERM');
  assert.equal(observation.exitObserved, true);
  assert.equal(Number.isFinite(observation.endedMonotonic), true);
});

test('original business failure remains primary when browser shutdown also fails', async () => {
  const browser = new BrowserPeer();
  const observation = observeBrowserExit(browser);
  const result = await settleBrowser(browser, observation, { status: 'failed', reason: 'original-DNS-assertion' }, 1);
  assert.equal(result.status, 'failed');
  assert.equal(result.reason, 'original-DNS-assertion');
  assert.equal(result.browserExitReason, 'browser-exit-unobserved');
  assert.equal(observation.endedMonotonic, null);
});

test('an abnormal observed exit cannot turn successful business assertions into PASS', async () => {
  for (const [code, signal] of [[1, null], [null, 'SIGKILL']]) {
    const browser = new BrowserPeer();
    const observation = observeBrowserExit(browser);
    browser.emit('exit', code, signal);
    const result = await settleBrowser(browser, observation, { status: 'passed' }, 1);
    assert.equal(result.status, 'failed');
    assert.equal(result.reason, 'browser-exit-unsuccessful');
    assert.equal(observation.exitObserved, true);
  }
});

test('failed signal request is not an exit and does not replace business failure', async () => {
  const browser = new BrowserPeer(() => { throw new Error('signal rejected'); });
  const observation = observeBrowserExit(browser);
  const result = await settleBrowser(browser, observation, { status: 'failed', reason: 'original-failure' }, 1);
  assert.equal(result.reason, 'original-failure');
  assert.equal(result.browserExitReason, 'browser-exit-unobserved');
  assert.equal(observation.endedMonotonic, null);
});
