---
description: The runnable Tiny example server tiny-lsp, covering build and run commands, the Tiny fixture language, feature-package wiring, fixtures, lspdev suites, snapshot checks and known limits.
---

# Example server: tiny-lsp

`examples/tiny-lsp` is a runnable Language Server Protocol server built only on
Parlando's public packages and the Go standard library. It serves **Tiny**, a
small deterministic fixture language, over stdio or TCP and wires every
protocol feature through Parlando's `feature/*` packages. The server is a
teaching example and protocol proof, not a product or a starting point for a
production language server without additional validation.

## Build and run

From the repository root:

```sh
go build -o bin/tiny-lsp ./examples/tiny-lsp
```

The resulting binary owns process I/O and exit codes. It has three modes:

```sh
# Serve LSP over stdin and stdout (the default).
./bin/tiny-lsp --stdio

# Listen for LSP connections on a TCP address.
./bin/tiny-lsp --tcp 127.0.0.1:7777

# Print the server version and exit.
./bin/tiny-lsp --version
```

`--stdio` is the default when neither transport flag is given. Passing both
`--stdio` and `--tcp` is an error, as are unexpected positional arguments.
Protocol bytes are written only to the connection stream; diagnostics and
startup errors go to stderr.

## Supported features

`examples/tiny-lsp/server.go` registers one provider with Parlando's feature
managers:

| Capability | Feature package | Tiny behaviour |
| --- | --- | --- |
| Diagnostics (push and pull) | `feature/diagnostics` | `didOpen`/`didChange` publish versioned diagnostics and `didClose` clears them; `textDocument/diagnostic` pulls the same results with stable result ids. |
| Completion and resolve | `feature/completion` | Lists declared bindings and the `let` keyword; `completionItem/resolve` adds documentation. |
| Hover | `feature/hover` | Shows binding documentation for a declaration or reference, shaped for the client's content format. |
| Definition and references | `feature/navigation` | Resolves an identifier to its declaration and lists all occurrences, honoring `includeDeclaration`. |
| Document and workspace symbols | `feature/symbols` | Returns one variable symbol per declaration and workspace symbols across open documents. |
| Document formatting | `feature/formatting` | Canonicalizes declaration spacing and line endings as validated snapshot edits. |
| Prepare rename and rename | `feature/rename` | Reports the identifier range and rewrites every occurrence of the symbol. |
| Code actions | `feature/codeaction` | Offers a quick fix that removes a duplicate declaration. |

Push diagnostics are observed in a small server middleware because the runtime
owns `textDocument/didOpen`, `didChange` and `didClose` registration. After the
built-in store handles the notification, the middleware asks
`tiny.Diagnostics` for the current snapshot and publishes through
`diagnostics.NewPublisher`.

## Tiny language

Tiny is a line-oriented fixture language:

- `#` starts a comment line.
- `let name = "text"` declares a binding whose value is a string literal.
- `let name = other` declares a binding and references another binding.
- An identifier that is not declared produces error `TINY001`
  (`undefined name "name"`).
- A repeated declaration produces warning `TINY002`
  (`duplicate declaration "name"`) with a quick fix that deletes the duplicate
  line.

Identifiers are ASCII letters, digits and `_`, starting with a letter or `_`.
The keyword `let` is not an identifier. Formatting trims trailing whitespace,
normalizes `let name = value` spacing, and ends the document with one newline.

## Where the language plugs in

All language rules live in `examples/tiny-lsp/tiny/` and have no `jsonrpc`,
framing or lifecycle dependencies:

- `tiny/analysis.go` parses declarations and references and computes
  diagnostics, completion, hover, definition, references, document symbols and
  workspace symbols as generated `lsp318` values positioned against immutable
  `*document.Snapshot` values.
- `tiny/edits.go` computes formatting edits, prepare-rename ranges, rename
  edits and duplicate-declaration quick fixes as validated text or workspace
  edits.
- `examples/tiny-lsp/server.go` adapts those functions to the feature-provider
  interfaces and registers the managers on a `server.Server`. A future adapter
  for another language replaces the provider methods while keeping Parlando's
  validation, capability advertisement, encoding and lifecycle layers.

## Fixtures, tests and protocol proof

The example's own tests run without `lspdev`:

```sh
go test ./examples/tiny-lsp/...
```

`examples/tiny-lsp/tiny/tiny_test.go` contains golden tests for diagnostics,
completion and resolve, hover, navigation, symbols, formatting, rename and the
code-action quick fix. Sample documents live in
`examples/tiny-lsp/testdata/workspace/` (`main.tiny`, `lib.tiny` and
`broken.tiny`). The lspdev workspace fixtures live in
`testdata/lspdev/workspace/`, and the committed interface snapshot lives in
`testdata/lspdev/snapshot.json`.

The protocol layer is verified by lspdev in three layers, all wired into
`xdrun ci`:

```sh
xdrun lsp-test    # run the scenario suites across all profiles and both specs
xdrun lsp-check   # build bin/tiny-lsp and run lspdev check across all profiles and specs
xdrun lsp-diff    # compare the live advertised interface with the committed snapshot
```

The scenario suites live in `testdata/lspdev/suites/`:

| Suite | Cases | Coverage |
| --- | --- | --- |
| `lifecycle.yaml` | 4 | Capability shape and server info, runtime-owned `save`/`willSave`/`willSaveWaitUntil`, document notifications, unknown request `-32601`, unknown notification and clean shutdown/exit. |
| `diagnostics.yaml` | 4 | Push diagnostics on valid and broken documents, clearing on edit, pull diagnostics and unchanged result ids. |
| `features.yaml` | 4 | Hover, completion and resolve, definition, references, document symbols and workspace symbols. |
| `editing.yaml` | 4 | Formatting edits, prepare-rename and applied rename, rejected rename names, and the duplicate-declaration quick fix with applied edit and refreshed diagnostics. |

Each suite declares all seven lspdev client profiles and LSP 3.17 and 3.18,
so the matrix is 16 cases × 7 profiles × 2 specs = **224 case runs**. The
`xdrun lsp-test` invokes the expanded matrix explicitly:

```sh
lspdev test --fail-on warning --client all --spec all testdata/lspdev/suites
```

The suites use lspdev's capability-aware matchers and declare assertions
against the client profile where the protocol shape depends on it; for
example, document symbols assert names and kinds without requiring the
hierarchical-only `detail` field that minimal and helix clients do not
receive. No conformance rule is allow-listed.

`xdrun lsp-check` builds the binary and runs `lspdev check --fail-on warning
--client all --spec all` over the `.tiny` workspace fixtures. The snapshot
diff fails on any interface change until `testdata/lspdev/snapshot.json` is
updated in the same change:

```sh
lspdev snapshot --out testdata/lspdev/snapshot.json -- ./bin/tiny-lsp --stdio
```

## Limits

- Tiny is a fixture language with no scopes, types, expressions, string
  escapes or multi-file symbol resolution. Each document is analyzed
  independently for navigation and rename; workspace symbols only aggregate
  open snapshots.
- Diagnostics are limited to undefined names and duplicate declarations. The
  quick fix removes the duplicate line; it does not compute an alternate name.
- No performance or benchmark claim is made here; any benchmark figure must
  come from committed evidence in this repository.
- The example is not a template for production safety, packaging or
  installation.

## See also

- [Diagnostics](../guides/features/diagnostics.md) explains push publishing,
  pull reports and capability options.
- [Completion and hover](../guides/features/completion-hover.md) covers the
  completion and hover provider contracts.
- [Navigation and symbols](../guides/features/navigation-symbols.md) covers
  location shaping and symbol hierarchy validation.
- [Editing](../guides/features/editing.md) covers formatting, rename and code
  actions.
- [Building a server](../guides/building-a-server.md) covers the lifecycle,
  registration, commands and middleware used by `tiny-lsp`.
- [Documents, positions and edits](../guides/positions-and-edits.md) describes
  immutable snapshots and validated edits.
