# Security policy

## Reporting a vulnerability

Do **not** open a public issue or pull request for a vulnerability. Use GitHub's private vulnerability reporting for this repository ("Security" tab, "Report a vulnerability"). Include the affected version or commit, impact, and a minimal reproduction with all secrets, prompts and file names redacted.

> Maintainer action required: the private route only works once private vulnerability reporting is enabled in the repository settings (Settings, Code security). That setting could not be verified from the code; confirm it is on before relying on this document.

## Supported versions (policy dated 2026-12-17)

| Line | Status |
| --- | --- |
| `main` | Supported; fixes land here first |
| Tagged releases | The latest release and the one before it receive security fixes |
| Anything older | Not supported; upgrade |

The policy is reviewed whenever a release is cut. Trust models and runner isolation are described in [docs/SECURITY.md](docs/SECURITY.md) and [docs/TRUST-BOUNDARIES.md](docs/TRUST-BOUNDARIES.md).
