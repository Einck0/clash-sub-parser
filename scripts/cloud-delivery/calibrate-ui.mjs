#!/usr/bin/env node
// Local calibration only: full system Chrome, real isolated DNS UI, no package
// install/build. Cloud regression remains Playwright; this is one CDP scene.
import fs from 'node:fs';
import path from 'node:path';
import { spawn, execFileSync } from 'node:child_process';
import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';

// Record the exit event when Node observes it, not when the shutdown wait ends.
export function observeBrowserExit(browser) {
  const observed = { exitObserved: false, endedMonotonic: null, exitCode: null, exitSignal: null };
  browser.once('exit', (code, signal) => {
    Object.assign(observed, { exitObserved: true, endedMonotonic: Number(process.hrtime.bigint()) / 1e9,
      exitCode: code, exitSignal: signal });
  });
  return observed;
}

export async function settleBrowser(browser, observed, businessResult, timeoutMs = 3000) {
  if (!browser) return businessResult;
  let requestedTermination = false;
  if (!observed.exitObserved) {
    await new Promise(resolve => {
      const done = () => { clearTimeout(timer); browser.off('exit', done); resolve(); };
      const timer = setTimeout(done, timeoutMs);
      browser.once('exit', done);
      // A failed signal request is not an exit receipt. The owner still reclaims
      // the whole cgroup after the consumer reports failure.
      try { requestedTermination = browser.kill('SIGTERM'); } catch { /* wait for actual exit or timeout */ }
    });
  }
  const reason = !observed.exitObserved ? 'browser-exit-unobserved'
    : observed.exitCode === 0 || (requestedTermination && observed.exitSignal === 'SIGTERM')
      ? null : 'browser-exit-unsuccessful';
  if (!observed.exitObserved) browser.unref(); // Let a failed consumer return to its owning supervisor.
  if (!reason) return businessResult;
  // Business assertions remain the primary failure; lifecycle evidence is extra.
  return { ...businessResult, status: 'failed',
    reason: businessResult.status === 'failed' ? businessResult.reason : reason, browserExitReason: reason };
}

// Importing the telemetry helpers for offline contracts never starts a workload.
if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
const instancePath = process.env.CSP_ACCEPTANCE_INSTANCE;
assert(instancePath && process.env.CSP_ACCEPTANCE_PHASE === 'ui', 'supervised UI manifest required');
const manifest = JSON.parse(fs.readFileSync(instancePath, 'utf8'));
const origin = new URL(manifest.origin);
assert(origin.protocol === 'http:' && origin.hostname === '127.0.0.1' && origin.port, 'isolated loopback only');
assert(manifest.allowedOrigins.includes(origin.origin));
const privateDir = path.dirname(instancePath), runDir = path.dirname(privateDir);
const token = JSON.parse(fs.readFileSync(manifest.authSecretFile, 'utf8'))[manifest.authSecretField];
const chrome = process.env.CSP_ACCEPTANCE_CHROME || '/opt/google/chrome/chrome';
const version = execFileSync(chrome, ['--version'], { encoding: 'utf8' }).trim();
assert(/Google Chrome|Chromium/.test(version) && !/shell/i.test(version + chrome), 'full Chrome required');
const mode = process.argv[2] || 'late';
assert(['early', 'late', 'crash', 'fail'].includes(mode), 'early|late|crash|fail');
const sleep = ms => new Promise(r => setTimeout(r, ms));
const save = (name, value) => fs.writeFileSync(path.join(runDir, name), JSON.stringify(value, null, 2) + '\n', { mode: 0o600 });
const now = () => Number(process.hrtime.bigint()) / 1e9;
const stages = [];
const stage = name => { stages.push({ stage: name, monotonic: now() }); save('consumer-stages.json', stages); };
const api = async () => {
  const res = await fetch(origin.origin + '/api/v1/settings/dns', { headers: { Authorization: `Bearer ${token}` }, signal: AbortSignal.timeout(3000) });
  assert.equal(res.status, 200); return (await res.json()).data;
};
let browser, ws, cdp, observed, browserExit;
async function startBrowser() {
  stage('browser-start');
  const profile = path.join(privateDir, 'profile'); fs.mkdirSync(profile, { mode: 0o700 });
  const log = fs.openSync(path.join(privateDir, 'chrome.log'), 'a', 0o600);
  const startedMonotonic = now();
  browser = spawn(chrome, ['--headless=new', '--no-sandbox', '--disable-dev-shm-usage',
    '--disable-background-networking', '--disable-component-update', '--disable-extensions', '--disable-sync',
    '--no-first-run', '--no-default-browser-check', '--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1',
    '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank'],
    { cwd: privateDir, env: { ...process.env, HOME: path.join(privateDir, 'home'), TMPDIR: 't',
        XDG_CONFIG_HOME: path.join(privateDir, 'home/config'), XDG_CACHE_HOME: path.join(privateDir, 'home/cache') },
      stdio: ['ignore', log, log] });
  browserExit = observeBrowserExit(browser);
  fs.closeSync(log);
  const active = path.join(profile, 'DevToolsActivePort');
  for (let i = 0; !fs.existsSync(active) && i < 100; i++) { assert.equal(browser.exitCode, null, 'Chrome exited before CDP'); await sleep(100); }
  const [port] = fs.readFileSync(active, 'utf8').split('\n');
  observed = { executable: fs.realpathSync(chrome), version, mode, headless: 'new', debugPort: Number(port),
    pid: browser.pid, startTicks: fs.readFileSync(`/proc/${browser.pid}/stat`, 'utf8').split(')')[1].trim().split(/\s+/)[19],
    startedMonotonic, ...browserExit, passed: false };
  save('browser-observation.json', observed);
  if (mode === 'crash') { browser.kill('SIGKILL'); await sleep(100); throw new Error('deliberate-Chrome-crash'); }
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  ws = new WebSocket(targets.find(x => x.type === 'page').webSocketDebuggerUrl);
  await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = reject; });
  let id = 0; const pending = new Map();
  ws.onmessage = event => { const msg = JSON.parse(event.data); if (msg.id && pending.has(msg.id)) {
    const [resolve, reject, timer] = pending.get(msg.id); clearTimeout(timer); pending.delete(msg.id);
    msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result);
  }};
  ws.onclose = () => { for (const [, reject, timer] of pending.values()) { clearTimeout(timer); reject(new Error('Chrome-CDP-closed')); } pending.clear(); };
  cdp = (method, params = {}) => new Promise((resolve, reject) => {
    const next = ++id; const timer = setTimeout(() => { pending.delete(next); reject(new Error('CDP-timeout')); }, 5000);
    pending.set(next, [resolve, reject, timer]); ws.send(JSON.stringify({ id: next, method, params }));
  });
  await cdp('Page.enable'); await cdp('Runtime.enable');
  await cdp('Emulation.setDeviceMetricsOverride', { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
}
const evaluate = async expression => {
  const result = await cdp('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
  assert(!result.exceptionDetails, 'page evaluation failed'); return result.result.value;
};
async function wait(expression) { for (let i = 0; i < 100; i++) { if (await evaluate(expression)) return; await sleep(100); } throw new Error('UI-condition-timeout'); }
const selector = id => `[data-testid="${id}"]`;
async function click(id) {
  const point = await evaluate(`(() => { const e=document.querySelector(${JSON.stringify(selector(id))}); if(!e||e.disabled) return null; e.scrollIntoView({block:'center'}); const r=e.getBoundingClientRect(); return {x:r.x+r.width/2,y:r.y+r.height/2}; })()`);
  assert(point, 'click target ready: ' + id);
  await cdp('Input.dispatchMouseEvent', { type: 'mousePressed', button: 'left', clickCount: 1, ...point });
  await cdp('Input.dispatchMouseEvent', { type: 'mouseReleased', button: 'left', clickCount: 1, ...point });
}
let businessResult;
try {
  if (mode === 'early') await startBrowser();
  stage('api-preparation');
  const before = await api();
  // Equal controlled preparation wait makes browser overlap directly measurable;
  // this is not a claim about the duration of all historical service startup.
  await sleep(3000); await api();
  stage('api-preparation-complete');
  if (!browser) await startBrowser();
  stage('ui-interaction');
  await cdp('Page.navigate', { url: origin.origin + '/#dns' });
  await wait(`!!document.querySelector('[data-testid="auth-gate-token-input"]')`);
  // Actual input and mouse events, not an API-only replacement for the UI path.
  await click('auth-gate-token-input'); await cdp('Input.insertText', { text: token }); await click('auth-gate-submit');
  await wait(`!!document.querySelector('[data-testid="dns-enabled"]') && !document.querySelector('[data-testid="dns-enabled"]').disabled`);
  assert.equal(await evaluate(`document.querySelector('[data-testid="dns-enabled"]').checked`), before.enabled);
  await click('dns-enabled');
  await wait(`!!document.querySelector('[data-testid="dns-dirty-badge"]')`);
  assert.equal((await api()).revision, before.revision, 'unsaved UI edit must not persist');
  await click('dns-save');
  await wait(`!!document.querySelector('[data-testid="dns-clean-badge"]') && document.querySelector('[data-testid="dns-save"]').disabled`);
  const after = await api(); assert.equal(after.enabled, !before.enabled); assert(after.revision > before.revision);
  await cdp('Page.reload', { ignoreCache: true });
  await wait(`!!document.querySelector('[data-testid="dns-enabled"]') && !document.querySelector('[data-testid="dns-enabled"]').disabled`);
  assert.equal(await evaluate(`document.querySelector('[data-testid="dns-enabled"]').checked`), after.enabled, 'save readback after reload');
  if (mode === 'fail') throw new Error('deliberate-business-assertion-failure');
  const shot = await cdp('Page.captureScreenshot', { format: 'png' });
  fs.writeFileSync(path.join(privateDir, 'ui.png'), Buffer.from(shot.data, 'base64'), { mode: 0o600 });
  stage('ui-complete');
  businessResult = { status: 'passed', mode, sourceSha: manifest.sourceSha,
    scene: 'DNS toggle: unsaved does not persist, click-save, API revision+value readback, reload UI readback',
    oldRevision: before.revision, newRevision: after.revision };
} catch (error) {
  if (cdp) { try { const shot = await cdp('Page.captureScreenshot', { format: 'png' });
    fs.writeFileSync(path.join(privateDir, 'failure.png'), Buffer.from(shot.data, 'base64'), { mode: 0o600 }); } catch {} }
  businessResult = { status: 'failed', mode, reason: String(error.message).replaceAll(token, '[REDACTED]') };
} finally {
  if (ws) ws.close();
  businessResult = await settleBrowser(browser, browserExit, businessResult);
  if (businessResult.status !== 'passed') process.exitCode = 1;
  save('business-result.json', businessResult);
  if (observed) save('browser-observation.json', { ...observed, ...browserExit, passed: businessResult.status === 'passed' });
}
}
