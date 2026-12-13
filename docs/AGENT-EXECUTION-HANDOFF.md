# AI Gateway implementation assignment

Copy the following brief into the implementing agent's chat from the AI Gateway repository.

---

Read [docs/AGENT-EXECUTION-GUIDE.md](AGENT-EXECUTION-GUIDE.md) in full. Treat its 15 sections and A01–A25 acceptance matrix as the implementation scope. Work in this gateway repository. Keep business workflows and customer-specific integrations outside it.

Start by checking the current branch, uncommitted changes, repository instructions, actual routes, migrations, workers, adapters, API schema, console and CI. The guide was written against `d0cde6f`. Identify changes since then and reuse anything already implemented. Preserve unrelated work. Create a dedicated branch. Record a baseline and a tracked checklist before implementing.

Proceed through all increments in section 12. Deliver working code across server, runner, persistence, migrations, providers, application client, admin UI, observability and operations. Keep existing clients compatible. Build a runnable synthetic reference client and prove the complete workflow using public APIs. Avoid a wholesale rewrite. Submit small reviewable changes, keep unfinished features disabled and continue independent work while checks run.

For every gate, record the exact commit, commands, environment, observed results, missing coverage and links to evidence. Test restart recovery, concurrent messages, approval, uncertain tool outcomes, cross-application isolation, actual file bytes, provider fallback and cleanup. Run deterministic tests locally and in CI. Use real providers only where authorized. Do not label missing credentials, skipped integration tests or simulated results as a live pass.

Deliver a final report against section 15 with the compatibility matrix, remaining risks, screenshots of the operator journeys, migration plan, rollback commands and exact release status. Keep production changes separate until explicitly authorized. Do not change a live application's permissions, credentials or data to make a test pass.
