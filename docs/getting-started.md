---
description: Build the runnable tiny-lsp example server, run it over stdio or TCP, and check it with Go tests and the lspdev protocol matrix.
---

# Getting started with tiny-lsp

`examples/tiny-lsp` is a runnable Language Server Protocol server built only on
Parlando's public packages and the Go standard library. It serves the small
Tiny fixture language over stdio or TCP and wires every feature package. Use it
to see a complete Parlando server, run an editor or protocol client against a
real binary, and exercise the same lspdev matrix that runs in CI.

## Prerequisites

- **Go 1.27.5**, the version declared in `go.mod`.
- **`xdrun`** for the repository tasks such as `xdrun ci`.
- **`uv`** for the Zensical documentation build.
- **`lspdev` v0.2.1** for the protocol checks, installed with:

```sh
go install github.com/phillarmonic/lspdev/cmd/lspdev@v0.2.1
```

Building and running `tiny-lsp` itself needs only Go. The full `xdrun ci` check suite
also uses `golangci-lint`, `uv` and `lspdev`.

## Build tiny-lsp

From the repository root:

```sh
go build -o bin/tiny-lsp ./examples/tiny-lsp
./bin/tiny-lsp --version
```

The version command prints `tiny-lsp 0.1.0` and exits. The binary owns process
I/O and exit codes; the library itself never exits the process.

## Run tiny-lsp

`tiny-lsp` has two transport modes and defaults to stdio when no transport flag
is given:

```sh
# Serve LSP over stdin and stdout (the default).
./bin/tiny-lsp --stdio

# Listen for LSP connections on a TCP address.
./bin/tiny-lsp --tcp 127.0.0.1:7777
```

In stdio mode, point an LSP client at the command `./bin/tiny-lsp --stdio` and
set the workspace root to a directory containing `.tiny` files. Protocol bytes
are written only to the connection stream; startup errors and session failures
go to stderr. Over TCP, each accepted connection runs an independent LSP
session with its own document store, lifecycle and client proxy.

`--stdio` and `--tcp` are mutually exclusive. Passing both, passing unexpected
positional arguments, or supplying an invalid address exits with code 2 or 1
and writes a diagnostic to stderr. An LSP `exit` after `shutdown` makes the
session return cleanly; `exit` without `shutdown` or a stream that closes first
fails the session with `server.ErrExitWithoutShutdown`.

## Try the Tiny language

Tiny is a line-oriented fixture language. A declaration binds a name to a
string literal or to another binding:

```text
# A comment line
let greeting = "hello"
let alias = greeting
let missing = unknownName
```

The example provides `#` comments, `let name = value` declarations, undefined
name diagnostics, duplicate-declaration warnings with a quick fix, completion
and resolve, hover documentation, definition, references, document and
workspace symbols, formatting, prepare-rename/rename and code actions. Sample
documents live under `examples/tiny-lsp/testdata/workspace/` and
`testdata/lspdev/workspace/`.

## Check the example

Run the example's own Go tests without `lspdev`:

```sh
go test ./examples/tiny-lsp/...
```

Then run the protocol checks against the built binary:

```sh
# 16 scenarios x 7 client profiles x 2 LSP specs = 224 case runs.
xdrun lsp-test

# Conformance probe across 14 profile/spec cells, warnings fatal.
xdrun lsp-check

# Interface drift against the committed snapshot.
xdrun lsp-diff
```

`xdrun ci` runs those three checks together with formatting, vet, lint, tests,
dependency checks, documentation checks, generated code checks, API snapshot
checks and the strict documentation build:

```sh
xdrun ci
```

## Next steps

- [Example server](reference/example-server.md) documents Tiny's features,
  fixtures and lspdev suites in detail.
- [Building a server](guides/building-a-server.md) explains how to create your
  own server and register handlers and feature providers.
- [Documents, positions and edits](guides/positions-and-edits.md) covers the
  document store, position encodings and workspace edits.
- [Public API reference](reference/api.md) lists the public packages, types and
  examples.
- [Protocol versions and profiles](reference/protocol-versions.md) explains
  LSP 3.17, 3.18 and compatible-profile gating.
- [Errors and failure modes](reference/errors.md) maps JSON-RPC error codes and
  typed Go errors to their causes.
