# Provenance

These files are verbatim copies from the official Language Server Protocol
repository. Do not edit them by hand; replace them from upstream and update the
hashes below and in `model_test.go`.

- Repository: https://github.com/microsoft/language-server-protocol
- Commit: `6714b477746a6d4b29fb5510152a3b82206a2e16` (short `6714b47`), committed 2026-11-16
- Retrieval date: 2026-12-15

| Vendored file | Upstream path | SHA-256 |
| --- | --- | --- |
| `3.17/metaModel.json` | `_specifications/lsp/3.17/metaModel/metaModel.json` | `c207890d9e0f54d8f9e462a924670f563423ec9af90a0a369645ff55384c8d6d` |
| `3.18/metaModel.json` | `_specifications/lsp/3.18/metaModel/metaModel.json` | `ce9e95e3c2a1ef333f5b7d64be7c8d31138af736a3d128cd5d99165e9dd26a5d` |

## Licenses

Upstream publishes code under the MIT license (`License-code.txt`, copied here
as `LICENSE-code.txt`) and documentation under Creative Commons Attribution 4.0
International (`License.txt`, copied here as `LICENSE-docs.txt`). Both copies
are kept beside the vendored files.

## Refreshing

```bash
U=/path/to/language-server-protocol
for v in 3.17 3.18; do
  cp "$U/_specifications/lsp/$v/metaModel/metaModel.json" "$v/"
done
shasum -a 256 */*.json
go test ./internal/metamodel/...
```
