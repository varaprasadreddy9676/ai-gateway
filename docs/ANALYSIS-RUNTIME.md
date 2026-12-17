# Pinned analysis runtime (opt-in)

For data-analysis tasks the gateway can run the agent in an image that adds a pinned Python toolchain (DuckDB, pandas, numpy, pyarrow, openpyxl). It is **off by default**.

**Enable:** build with `docker/analysis/build.sh` (needs `BASE_IMAGE` = your gateway agent image and a hashed `requirements.lock` you generate with `pip-compile --generate-hashes`; the script refuses to build without hashes, and this repository ships none it has not verified). Push the image, then set `GW_ANALYSIS_IMAGE=<repo>@sha256:<digest>` (a mutable tag is refused) and `GW_ANALYSIS_PACKAGES_FILE=<the JSON build.sh wrote>`.

**Discover:** `GET /v1/analysis/runtime` returns availability, the pinned image digest, architecture, tool/package versions and the controls below.

**Use:** `POST /v1/tasks` with `input.analysis: {"allow_code_execution": true, "seed": 42}` and data in read-only mounts (`input.workspaces`, [FILES.md](FILES.md)). Without explicit `allow_code_execution` the request is refused (`code_execution_not_permitted`); a text-only (`model`) profile is refused with 422 `profile_cannot_execute_code` even when the runtime is configured and permission is given; `workspace_write`/`workspace_copy` are refused. If the runtime is unconfigured at submit, or has changed by dispatch, the task ends (`analysis_runtime_unavailable`) before any container starts.

**Reproducibility manifest:** every analysis run writes `/out/reproducibility.json`: image reference and digest, the seed *as supplied*, input mount manifests (workspace, revision, manifest digest), and a SHA-256 and size for each script and output. Scripts (`.py .sql .r .sh .ipynb`) are recorded only if the program saves them under `/out`. The manifest is deterministic for identical outputs. The gateway cannot verify the program actually used the seed or that its results are deterministic.

**Controls and their limits (be exact about these):**
- Data mounts are read-only; scratch is a 256 MiB memory-backed `/scratch`; results go to `/out`, bounded by the artifact count/byte limits; CPU, memory and time come from the profile and runner limits.
- **Network** is whatever the engine's account network is. CLI engines that talk to their vendor need internet, so analysis tasks on them are *not* network-isolated; program code can reach the network the agent can. Do not treat the analysis runtime as an exfiltration barrier.
- **Secrets:** the engine's credential is injected for the CLI and the generated program runs in the same container, so keep secrets out of mounted data. The gateway does not stop a program from reading its own environment.

## Replaying a run and comparing results

`/out/reproducibility.json` is enough to check a run on a clean machine:

1. Download the task's artifacts (`GET /v1/tasks/{id}/artifacts`, then each file's `/content`). Note the manifest's `image` (a `name@sha256:` reference), `seed`, `inputs[]` (workspace, **revision**, manifest digest) and the saved script under `scripts[]`.
2. Mount the same inputs read-only. Pin the workspace revision the manifest records; an older revision is available only if it was retained ([FILES.md](FILES.md), `POST /v1/workspaces/{id}/revisions`). Confirm the data is the same by its manifest digest.
3. Run the saved script in the pinned image, with the data read-only and a writable output directory, and no network:

```powershell
docker run --rm --network none --read-only --tmpfs /scratch:rw,size=256m `
  -v <data-dir>:/mounts/<alias>:ro -v <empty-out-dir>:/out `
  <image@sha256:digest> python /out/analysis.py
```

   (Adapt the last line to however the program was saved; the gateway records the script, not how the agent invoked it. Copy the saved script into the output directory first.)
4. Compare the SHA-256 of each file in the output directory with `outputs[]` in the manifest.

**Tolerances.** Anything computed with exact types (integers, `Decimal`, strings, sorted row lists, CSV text) must match **byte for byte**, and the live test does exactly that (`TestLiveAnalysisReconciliationIsExactAndReproducible`: the fixture's total is `102.05`, not `102.05000000000001`). For floating-point results the gateway defines no tolerance and does not compare values, only checksums; a different CPU, library build or thread count can change low bits. For such outputs compare numerically instead of by hash: a relative tolerance of `1e-9` for sums and means of up to a million values is a reasonable default, `1e-6` for iterative or parallel algorithms, and always with the manifest's seed. Round money to its minor unit with `Decimal` and compare exactly.

## What is verified, and what is not

Verified by live tests (`internal/tasks/analysis_live_test.go`, real Docker, a local registry serving a digest-pinned image, the deterministic fake CLI standing in for a program, no credentials):
- the container runs the pinned `name@sha256:` image, reads a read-only mount and writes `/out`;
- an exact decimal reconciliation fixture gives the same totals, exception rows and manifest on two clean runs, and the manifest's image digest, seed, input manifest, script checksum and output checksums match the artifacts;
- cancellation, timeout, memory exhaustion (kernel OOM kill) and an artifact flood each end the task with the cause reported (`cancelled`, `timed_out`, `failed` with an error, `files_truncated`); inputs are unchanged, the container and the mount view are removed;
- an unconfigured runtime is `analysis_runtime_unavailable`, a request without explicit permission is `code_execution_not_permitted`, and a text-only profile is `profile_cannot_execute_code`, with nothing queued in each case.

**Not done / not verified:** the production analysis image (`docker/analysis`) has not been built or run in this repository's CI (it needs a hashed lock file and a registry digest), so the Python/DuckDB/pandas stack, its package versions and its architecture have not been exercised, only the gateway around it. The fake program is deterministic by construction; nothing here shows a real generated program is. Also not done: multi-architecture images, per-task package installation (deliberately unsupported), a CPU/time budget separate from the profile's, network isolation for CLI engines that need their vendor API (see above), and failure injection into artifact *storage* (only the collection limits are exercised).
