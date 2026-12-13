# AI Gateway implementation assignment

Read [docs/AGENT-EXECUTION-GUIDE.md](AGENT-EXECUTION-GUIDE.md) in full. Treat its 15 sections and
A01–A15 acceptance matrix as the implementation scope. Work in this gateway repository.

The gateway is a **generic AI execution layer**. Keep business workflows, customer-specific
integrations, tenant/PHI policy and database access outside it. Argus owns the case conversation,
customer identity, masking, evidence, approvals, database reads and retention.

Start by checking the branch, uncommitted changes, repository instructions, actual routes,
migrations, workers, adapters, API schema, console and CI. The guide was written against `e057cac`.
Identify changes since then and reuse anything already implemented. Preserve unrelated work. Create
a dedicated branch and record a baseline before implementing.

Proceed through the increments in section 12. Deliver working code for the generic task contract,
routing/fallback, sessions, files/read-only workspace, console diagnostics, observability and
operations. Do not add business toolsets, approval waits, case mounts, MCP management, a database
broker or PHI policy to the gateway.

For every gate, record the commit, commands, environment, observed result, missing coverage and
evidence. Test duplicate submission, restart recovery, cross-app isolation, provider fallback,
rate-limit/reset display, malformed output, file isolation and no-database-access invariants. Use
real providers only where authorized. Never label a skipped test or simulated result as a live pass.

Deliver a final report against section 15 with the provider matrix, remaining risks, migration
plan, rollback commands, screenshots of the operator journeys and exact release status. Keep
production changes separate until explicitly authorized. Do not change a live application's
permissions, credentials or data to make a test pass.
