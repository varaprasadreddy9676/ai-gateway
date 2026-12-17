# Workspace examples (roadmap #47)

Optional, consumer-side examples that sit **outside the gateway core**. Each uses only synthetic fixtures, has tests as its reproducible command (`go test ./examples/...`), includes failure cases, and makes no model calls.

| Example | Issue | What is deterministic and tested |
| --- | --- | --- |
| [evidence-validator](evidence-validator/) | #49 | manifest, claim-to-source verification, stale/revoked/expired, summary rebuild |
| [reconcile](reconcile/) | #53 | exact-cent join, exception categories, totals |
| [template-patch](template-patch/) | #58 | stale/ambiguous/dangling patch rejection, untouched content byte-identical |
| [incremental-extraction](incremental-extraction/) | #60 | digest/revision-keyed reuse, changed-page recompute, escalation |
| [conversation-memory](conversation-memory/) | #51 | append-only log, derived state, corrections, incremental fold |
| [incident-timeline](incident-timeline/) | #57 | skew correction, dedupe, burst summary, evidence-ranked hypotheses |

**What these do not provide:** the matched comparison #47 requires (same questions across a direct API arm, gateway inference and a fresh CLI task, with cost per accepted result, p95 latency, citation precision, reviewer minutes and break-even volume). That needs live model runs with a cost ceiling, which have not been done, so **no comparative result exists** and none is claimed. These examples supply the deterministic checking half; the model half is untested here.

Not yet written: #48 (arm benchmark runner), #50, #52, #54, #55, #56, #59.
