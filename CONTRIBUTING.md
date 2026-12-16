# Contributing

Thanks for helping. The gateway is application-independent: changes must not add business logic for any one consumer.

## Set up

See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for the full setup. In short: Go (version in `go.mod`), Docker (tests start PostgreSQL), Node for `web/`. The Go tests that touch the runner use Linux-only syscalls, so on Windows or macOS run them in a Linux container.

## Required checks before a pull request

```
gofmt -l .            # must print nothing
go vet ./...
go test ./...         # runs against a throwaway PostgreSQL
```

`TestOpenAPIRouteParity` fails if a route is not documented in `api/openapi.yaml`, and `TestOpenAPICompatibility` fails on a breaking API change (see [docs/COMPATIBILITY.md](docs/COMPATIBILITY.md)). Changes to behaviour need a test and a docs update. Do not commit credentials, tokens or real customer data; fixtures must be synthetic.

## Where things go

- New model/media operations: follow the patterns in `internal/api/media_ops.go` and the contract in [docs/ADAPTERS.md](docs/ADAPTERS.md).
- Agent CLI engines: [docs/CUSTOM-ENGINES.md](docs/CUSTOM-ENGINES.md).
- Migrations: `internal/store/migrations`, numbered, with a working `Down`.

## Reporting problems

Bugs and feature requests: use the issue templates and redact prompts, file names, keys and hostnames from reproductions. **Security issues must not be filed publicly**; follow [SECURITY.md](SECURITY.md).

## Maintenance expectations

Maintainers triage new issues on a best-effort basis; there is no response-time guarantee. Pull requests with passing checks, a clear description and tests are reviewed in order of arrival.
