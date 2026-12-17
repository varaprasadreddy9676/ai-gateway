# Validated template patching (example for #58)

Edit a large versioned form through small, checked changes. A patch names the **base revision** (a digest of the canonical document) and a few operations (`set`, `add`, `remove`) addressed by stable node IDs. `Apply` returns a preview (`Changes`, new revision, `Untouched` flag) and the patched document; applying it to the real store stays with the caller.

```sh
go test ./examples/template-patch/
```

Checks: stale base revision, unknown or ambiguous ids, ids can't change, duplicate ids, dangling `ref`s (so removing a referenced node fails), allowed field types, an added node must carry an id, atomicity (a failing second op leaves the input untouched), and that every node outside the edit serializes byte-identically (key order, array order and number text such as `1.50` are preserved). The failure examples are the rejection cases in `TestRejections`.

Not shown: producing the patch with a model, or comparing a patch against regenerating the whole template (token cost, error rate, p95). Those need live runs and no such numbers exist.
