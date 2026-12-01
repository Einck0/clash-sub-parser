// Legacy entry delegates to the actual serial full-Chromium consumer. No
// default production URL, private evidence export or standalone browser owner.
const { spawnSync } = require('node:child_process');
const path = require('node:path');
const { pathToFileURL } = require('node:url');

(async () => {
  if (process.argv.length > 2 || process.env.CSP_TEST_URL || process.env.BASE_URL || process.env.EVIDENCE_DIR) {
    throw new Error('Use the supervised CSP_ACCEPTANCE_INSTANCE contract, not legacy URL/evidence overrides');
  }
  const { instance } = await import(pathToFileURL(path.join(__dirname, '../web/e2e/instance.mjs')));
  const result = spawnSync('npm', ['run', 'test:playwright'], {
    cwd: path.join(__dirname, '../web'), env: process.env, stdio: 'inherit',
    timeout: Math.min(240000, Date.parse(instance.deadlineUtc) - Date.now()),
  });
  process.exitCode = result.status === 0 ? 0 : 1;
})().catch(() => {
  console.error('UI acceptance requires a ready supervised isolated instance; see scripts/cloud-delivery/run-acceptance.sh');
  process.exitCode = 2;
});
