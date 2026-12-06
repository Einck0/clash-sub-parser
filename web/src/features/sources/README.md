# Sources workspace (011)

`SourcesPage.vue` replaces the registered summary-only route with the source inventory, row actions, refresh facts, editor and source-entry classification consumer. `SourceEditor.vue`, `SourceEntries.vue` and `model.ts` are new domain code; they do not import the old subscription state machine/UI/API/locales.

- Saved source URLs are removed at the wire projection. Edit forms start with a blank secret field and omit it from PATCH unless explicitly replaced. A URL suggests the second-last host label only until a user edits the name.
- Source edits use their confirmed `If-Match` revision. Refresh uses an explicit idempotency key and never automatically repeats a POST. Accepted writes and failed canonical reads are distinct; ambiguity blocks a new write until state is inspected.
- Applied snapshots and latest attempts are different displayed records. Counts, usage and expiration distinguish unknown from zero. Running refresh activity is read without clearing already displayed rows or resetting drafts.
- Entry queries are keyed by source identity, session and actual payload data, with client paging of the source-entry API's complete response (the endpoint itself is unpaginated). Override/revert is row-scoped; conflicts retain inputs and require reread. Submitted input is snapshotted; newer kind/reason edits made while POST/GET is pending remain unsaved drafts after canonical confirmation instead of being reset. These entries are not reconstructed from global nodes.
- `messages.ts` exports `zh` and `en` for the `sourceEditor` namespace. The app owner registers the namespace. Page-level `useLeaveGuard` protects unsaved editor/entry input; modal close protection is explicit, and the parent clears its dirty flag only on an actually accepted close/discard.

## Verification

`model.test.ts`, `SourcesPage.behavior.test.ts`, `SourceEditor.behavior.test.ts` and `SourceEntries.behavior.test.ts` use native Vitest and synthetic fixtures. They cover secrets/policy preservation, auto naming, 409 input retention, accepted/readback separation, source-switch races and real override/page controls. They have **not been executed on the host**. Verification belongs in the existing GitHub Actions pipeline, then same-SHA isolated image acceptance, not local builds/tests.
