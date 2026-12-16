# tiny-lsp

`tiny-lsp` is a runnable example Language Server Protocol server built only on
Parlando's public packages and the Go standard library. It serves Tiny, a small
deterministic fixture language, and wires every Parlando feature package:
diagnostics (push and pull), completion with resolve, hover, definition,
references, document and workspace symbols, formatting, prepare-rename and
rename, and code actions.

## Build and run

From the repository root:

```sh
go build -o bin/tiny-lsp ./examples/tiny-lsp

# Serve LSP over stdin and stdout (the default).
./bin/tiny-lsp --stdio

# Listen for LSP connections on a TCP address.
./bin/tiny-lsp --tcp 127.0.0.1:7777

# Print the version and exit.
./bin/tiny-lsp --version
```

`--stdio` is the default when neither transport flag is used. Passing both
`--stdio` and `--tcp` or extra positional arguments exits with a usage error.
Protocol bytes are written only to the connection stream; errors are written to
stderr.

## Tiny language

- `#` starts a comment line.
- `let name = "text"` declares a string binding.
- `let name = other` declares a binding and references another binding.
- Undefined names produce error `TINY001` (`undefined name "name"`).
- Repeated declarations produce warning `TINY002`
  (`duplicate declaration "name"`) with a quick fix that removes the duplicate
  line.
- Formatting trims trailing whitespace, normalizes `let name = value` spacing
  and ends the document with a newline.

## Code layout

- `tiny/analysis.go` parses declarations and references and computes
  diagnostics, completion, hover, navigation and symbols. It uses only
  `document`, `protocol/lsp318` and the standard library; it has no transport,
  framing or lifecycle dependencies.
- `tiny/edits.go` computes formatting edits, prepare-rename ranges, rename edits
  and duplicate-declaration quick fixes.
- `server.go` adapts the language functions to Parlando's feature-provider
  interfaces, registers each feature manager, and uses a server middleware to
  publish push diagnostics after document notifications update the store.
- `tiny/tiny_test.go` holds language and golden-edit tests.
- `testdata/workspace/` holds the sample Tiny documents used by the tests.

The lspdev workspace fixtures live in `testdata/lspdev/workspace/` at the
repository root, the scenario suites live in `testdata/lspdev/suites/`, and the
committed interface snapshot is `testdata/lspdev/snapshot.json`.

## Test and protocol proof

```sh
go test ./examples/tiny-lsp/...
xdrun lsp-test
xdrun lsp-check
xdrun lsp-diff
```

`go test ./examples/tiny-lsp/...` covers Tiny language semantics and golden
results without needing lspdev. `xdrun lsp-test` runs the committed scenario
suites across all seven client profiles and LSP 3.17/3.18 with warnings treated
as failures. `xdrun lsp-check` builds `bin/tiny-lsp` and runs lspdev
conformance checks over the `.tiny` fixtures across the same matrix.
`xdrun lsp-diff` compares the live interface with the committed snapshot;
update the snapshot in the same change whenever advertised capabilities
change.

See `docs/reference/example-server.md` for the full reference page.

## Limits

Tiny is a fixture language, not a product. It has no scopes, expressions,
string escapes or cross-file symbol resolution; workspace symbols only
aggregate open snapshots. Diagnostics cover only undefined names and duplicate
declarations. No benchmark numbers are claimed here without committed evidence
in the repository, and the example makes no production packaging, safety or
installation guarantees.
