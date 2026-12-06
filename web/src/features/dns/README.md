# DNS workspace (011)

`DnsPage.vue` is the routed editor. It uses `editor.ts` and the shared injected API/session; it does not mount `DnsView.vue` or the legacy draft composable.

- `document.ts` retains the ordered `yaml` document AST from `raw_yaml` as executable authority; API `config` is display-only. Unknown nested mappings, integer-looking string keys and untouched large integers keep their order/value through visual edits, mode switches, validation, save/readback and top-level three-way comparison/merge. Order-only changes are dirty and participate in conflict choices. Mapping/list staging input is retained until explicitly accepted, cleared or discarded.
- `editor.ts` owns confirmed snapshot, local draft, server comparison, validation preview and accepted-write confirmation. GET does not silently replace a draft. PUT sends `expected_revision`; 409 requires explicit comparison/choice. An accepted or uncertain write is GET-only until reconciled. Failed PUTs use shared `classifyMutationFailure`; timeouts, aborts and unknown outcomes cannot enable another PUT.
- `ProbeEvidence.vue` / `probeEvidence.ts` distinguish compile evidence from runtime adoption. Ready is current only with matching revision, saved/default source and non-empty generation. Diagnostic rendering permits only known public field/code tokens.
- `messages.ts` exports namespace content for app-owned `dnsDesk` registration. Shared leave protection and session cleanup own navigation/identity boundaries.

Verification: `editor.test.ts` exercises deliberately different ordered raw YAML/unordered API projections, order-only dirty/conflict choices, canonical readback disagreement, requests, invalid input, conflict/rebase, uncertain writes and cleanup; `../settings/configurationPages.test.ts` mounts the actual routed pages. These run in existing cloud Actions (`npm run type-check`, `npm test`, `npm run build`), not on this server. Real layout/focus/viewport acceptance still requires the same-SHA prebuilt isolated image.

Legacy files remain read-only business references and are not runtime dependencies of this page.
