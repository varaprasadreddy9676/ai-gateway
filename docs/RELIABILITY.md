# Reliability test suite

Run the isolated Compose reliability suite with:

```sh
./scripts/reliability.sh
```

The script uses Compose project `gw-rel`, binds the gateway to `127.0.0.1:18280`, generates a temporary master key, builds the `ai-gateway-fakecli:local` runner image, runs the `reliability` tagged Go package, and tears down only the `gw-rel` project. Task state is created through the admin and application HTTP APIs. Docker operations are scoped to project containers or task IDs created by the tests.

## Baseline results (before the fixes)

The table below is the pre-fix baseline from the first two complete runs. The current state is
recorded under [Fixed (10 December 2026)](#fixed-10-december-2026), where all scenarios pass.

Two complete runs were performed on 2026-12-10. Each scenario creates its own application and accounts; scenario cleanup cancels any task left active after a failure.

| Scenario | Run 1 | Run 2 | Evidence |
| --- | --- | --- | --- |
| R1 worker killed during task | **Fail** | **Fail** | After restarting `gw-worker`, task remained `running` for 75.7 s and 76.0 s respectively. An earlier run also found its exited task container still present. |
| R2 gateway restarted during sync wait | **Pass** | **Pass** | Client received EOF; task reached a terminal state. Run 1 ended `failed`; Run 2 ended `succeeded`. Recovery took about 19–21 s. |
| R3 50 tasks, three accounts, limit 2 | **Fail** | **Fail** | Sampling found 3 active runner containers assigned to one account, above its configured limit of 2. |
| R4 20 parallel duplicate submissions | **Pass** | **Pass** | Each run returned one unique task ID for all 20 requests using the same `Idempotency-Key`. |
| R5 disable an account with tasks queued | **Pass** | **Pass** | Tasks queued at disable time used the other allowed account; usage rows stayed within the application’s allowed account list. All tasks reached terminal states. |
| R6 auth failure, fallback, cooldown, recovery | **Pass** | **Pass** | First account entered cooldown, the second handled the failing request, and the first account succeeded after the 60 s cooldown expired. |
| R7 cancel ten active tasks | **Blocked** | **Pass** | Run 1 could not observe four active runner containers within 25 s. Run 2 cancelled all ten tasks and removed their containers within the 5 s per-task limit (3.7 s total). |
| R8 Postgres restart during tasks | **Blocked** | **Fail** | Run 1 did not observe a runner before the setup timeout. In Run 2, after a runner started and Postgres was restarted, a task remained `running` after 60 s of polling. |
| R9 zero owned task containers and running tasks | **Pass** | **Pass** | After scenario cleanup, no test-owned task containers or running tasks remained. |

Run durations were 232 s and 279 s. The cooldown recovery scenario accounts for about 62 s per run. “Blocked” means the test could not reach its fault-injection point because its setup threshold was not met; it is not a successful scenario result.

## Fixed (10 December 2026)

All scenarios R1–R9 passed in two consecutive full runs after these fixes:

- **Stuck tasks after a worker or PostgreSQL restart (R1, R8).** The worker re-queues any running task whose heartbeat is older than 30 s, at start-up and every 15 s, in the same transaction as a new queue job. It fails the task as `worker_lost` once its 3 attempts are used. The attempt number is bumped only by the next claim, which fences off the old worker. Heartbeat and status checks tolerate database outages instead of cancelling.
- **Concurrency cap exceeded (R3).** A task is claimed in a transaction that locks the account row, counts the account's running tasks, and only then marks the task running. Only `queued` tasks can be claimed.
- **Tasks failing instead of waiting (found while fixing R3; broke R5 and R7).** When every allowed account is merely busy or cooling down, the job is snoozed for 2 s (up to the task's timeout) instead of failing with `no_eligible_account`.
- **One task at a time per account (found while fixing R5 and R7).** The session code held a per-account advisory lock for the whole run. The lock now covers only the copying of sign-in files in and out. Each run gets its own copy of the account's CLI state: the session's volume, or a throwaway volume for one-off tasks.
- **Flaky orphan cleanup.** A container that's already gone counts as cleaned up.

## Previously found bugs (all fixed above)

- **Worker restart leaves an active task stuck.** R1 reproduced in both complete runs: after `docker kill` on the project’s worker and a Compose restart, the task was still `running` after 75 seconds. An earlier R9 check also observed the associated exited task container left behind. The scenario test is retained as a failing regression test.
- **Per-account concurrency can exceed its configured cap.** R3 reproduced in both complete runs. During 500 ms sampling of active task containers, one account had 3 running containers while `max_concurrency` was 2. The scenario test is retained as a failing regression test.
- **Postgres restart can leave an active task stuck.** In Run 2, R8 restarted only the project’s Postgres container while tasks were running. One task remained `running` for the full 60-second recovery window, although the worker and gateway containers stayed up. The scenario test is retained as a failing regression test.

No gateway implementation files were changed; the brief limits this work to `test/reliability/`, `scripts/reliability.sh`, and this report. Follow-up fixes for these findings belong in the gateway code and need a separate scoped change.
