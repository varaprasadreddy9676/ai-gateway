# Pinned analysis runtime (opt-in)

For data-analysis tasks the gateway can run the agent in an image that adds a pinned Python toolchain (DuckDB, pandas, numpy, pyarrow, openpyxl). It is **off by default**.

**Enable:** build with `docker/analysis/build.sh` (needs `BASE_IMAGE` = your gateway agent image and a hashed `requirements.lock` you generate with `pip-compile --generate-hashes`; the script refuses to build without hashes, and this repository ships none it has not verified). Push the image, then set `GW_ANALYSIS_IMAGE=<repo>@sha256:<digest>` (a mutable tag is refused) and `GW_ANALYSIS_PACKAGES_FILE=<the JSON build.sh wrote>`.

**Discover:** `GET /v1/analysis/runtime` returns availability, the pinned image digest, architecture, tool/package versions and the controls below.

**Use:** `POST /v1/tasks` with `input.analysis: {"allow_code_execution": true, "seed": 42}` and data in read-only mounts (`input.workspaces`, [FILES.md](FILES.md)). Without explicit `allow_code_execution` the request is refused (`code_execution_not_permitted`); `workspace_write`/`workspace_copy` are refused. If the runtime is unconfigured at submit, or has changed by dispatch, the task ends (`analysis_runtime_unavailable`) before any container starts.

**Reproducibility manifest:** every analysis run writes `/out/reproducibility.json`: image reference and digest, the seed *as supplied*, input mount manifests (workspace, revision, manifest digest), and a SHA-256 and size for each script and output. Scripts (`.py .sql .r .sh .ipynb`) are recorded only if the program saves them under `/out`. The manifest is deterministic for identical outputs. The gateway cannot verify the program actually used the seed or that its results are deterministic.

**Controls and their limits (be exact about these):**
- Data mounts are read-only; scratch is a 256 MiB memory-backed `/scratch`; results go to `/out`, bounded by the artifact count/byte limits; CPU, memory and time come from the profile and runner limits.
- **Network** is whatever the engine's account network is. CLI engines that talk to their vendor need internet, so analysis tasks on them are *not* network-isolated; program code can reach the network the agent can. Do not treat the analysis runtime as an exfiltration barrier.
- **Secrets:** the engine's credential is injected for the CLI and the generated program runs in the same container, so keep secrets out of mounted data. The gateway does not stop a program from reading its own environment.

**Not done / not verified:** the image has not been built or run in this repository's CI (it needs a hashed lock file and a registry digest), no live-container test executes analysis code, multi-architecture images, per-task package installation (deliberately unsupported), and a CPU/time budget separate from the profile's.
