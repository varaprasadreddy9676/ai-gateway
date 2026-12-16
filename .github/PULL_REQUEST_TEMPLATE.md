## What and why

## Checks
- [ ] `gofmt -l .` prints nothing, `go vet ./...` and `go test ./...` pass
- [ ] New or changed behaviour has a test and a docs update
- [ ] New routes are in `api/openapi.yaml`; no breaking API change (or an exception is documented)
- [ ] No credentials, tokens, customer data or real prompts in the diff or fixtures
