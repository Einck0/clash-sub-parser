# Chain workspace (011)

`ChainsPage.vue` uses the new `desk.ts` and `EffectsLedger.vue`; legacy `ChainsView.vue`, `useChains.ts` and `useChainDraft.ts` are not routed dependencies.

- Config, candidate options, saved effects and exact draft preview have independent facts/error/loading state. Candidate failure is unverified, not proof of a missing reference. Effects carry their config version. Mutation/readback and explicit reconciliation invalidate older config-list reads without invalidating independent candidate requests. A new preview attempt clears prior counts before dispatch, so a failed same-input refresh cannot label earlier results current.
- CRUD uses `/api/v1/proxy-chains`; preview uses `/preview`. Every write sends `config_version`, existing bindings also send `expected_revision`. DELETE uses shared `api.delete(path, { body, signal })`.
- References remain editable even when absent. Users may disable a binding to repair it; the server remains authoritative for precedence, overlaps, cycles and target support. Real 422 is not success.
- A 409 retains the entire draft. The explicit whole-binding choice adopts a fresh revision or server copy; nothing silently merges or resubmits. Accepted/uncertain writes are GET-only until confirmed/reconciled. Failed mutations use shared `classifyMutationFailure`, including timeout/abort/unknown-outcome quarantine.
- Shared session cleanup aborts and clears private data. App owns `chainDesk` message registration.

`desk.test.ts` covers payloads, partial failures, delayed pre-mutation config reads, same-input failed preview invalidation, stale preview, conflict, 422, DELETE confirmation, create uncertainty and cleanup. The actual routed page has DOM coverage in `../settings/configurationPages.test.ts`. Tests/typecheck/build run only in existing cloud Actions. Multi-device visual acceptance remains a same-SHA isolated-image operation, not a JSDOM claim.
