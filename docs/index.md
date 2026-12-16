---
description: Parlando is a Go toolkit for building Language Server Protocol servers for LSP 3.17 and 3.18.
---

# Build a Language Server Protocol server in Go with Parlando

Parlando is a Go toolkit for building Language Server Protocol (LSP) servers. Its scope is the common server plumbing (framing, JSON-RPC 2.0, typed LSP 3.17 and 3.18 messages, lifecycle, documents, positions, workspace edits and feature contracts) so a language-server author can focus on language logic. The current build contains the Go module, the Jsonetto v0.2.0 dependency pin, `jsonrpc`, `transport`, `protocol`, `document`, `workspace`, the `server` runtime, the `feature/*` packages for diagnostics, completion, hover, navigation, symbols, formatting, rename and code actions, the runnable `examples/tiny-lsp` example server, repository checks under `tools/`, the `xdrun ci` check suite with its GitHub Actions workflow, and this documentation site.

## What exists today

| Piece | Current state |
| --- | --- |
| Go module `github.com/phillarmonic/parlando-lsp` | Declares Go 1.27.5 and Jsonetto v0.2.0 |
| `jsonrpc` and `transport` | JSON-RPC 2.0 messages, framing and stdio/TCP byte streams |
| `protocol`, `protocol/lsp317`, `protocol/lsp318` | Shared runtime and generated LSP 3.17 and 3.18 types, or-types and method descriptors |
| `document` | URIs, line indexes, immutable snapshots, position encodings, range validation, synchronization store and text edits |
| `workspace` | Workspace folders, configuration cache, file loader and overlay, immutable workspace edits and atomic overlay application |
| `server` | Options, lifecycle, derived capabilities, typed and raw dispatch, commands, middleware, panic recovery, ordered document synchronization, cancellation, per-method timeouts, progress and typed client requests |
| `feature/*` | Provider contracts, capability registration and result validation for diagnostics, completion, hover, navigation, symbols, formatting, rename and code actions |
| `examples/tiny-lsp` | Runnable Tiny fixture server using every feature package over stdio or TCP, with golden tests and an lspdev proof |
| `internal/version` | Exports the module version string (`0.1.0` in this release) |
| `tools/` checks | `depscheck`, `docscheck`, `metacheck` and `apisnap` commands |
| `.drun/spec.drun` | Defines `fmt`, `vet`, `lint`, `test`, `bench`, `deps-check`, `docs-check`, `gen-check`, `metacheck`, `api-check`, `lsp-check`, `lsp-test`, `lsp-diff`, `docs:build`, `prepare-release`, `release-notes` and `ci` |
| `.github/workflows/` | Runs `xdrun ci` on Linux, macOS and Windows, deploys docs to GitHub Pages and publishes tag releases |
| Documentation site | Zensical build with strict validation, glossary and machine-readable surface |
| Repository guidance | `AGENTS.md`, `CLAUDE.md`, `repertoire.yaml` and house configuration |

## Install and check the repository locally

Install the module with `go get github.com/phillarmonic/parlando-lsp@latest`, or work from a checkout to run the example server and the full check suite:

```bash
git clone https://github.com/phillarmonic/parlando-lsp.git
cd parlando-lsp
xdrun ci
```

`xdrun ci` runs every check as its own task, including formatting, vet, lint, tests, the dependency matrix, docs checks, API snapshots, lspdev scenario suites, conformance and snapshot diff checks, and the strict docs build.

## What Parlando does not do

Parlando is a server-side toolkit. It does not implement an editor, a language-specific runtime, a language formatter, or a replacement for `lspdev`. It uses Jsonetto v0.2.0 as its only JSON layer and keeps cgo and `unsafe` out of the implementation.

## Read next

- [Getting started with tiny-lsp](getting-started.md) builds and runs the example server over stdio or TCP and runs its tests and lspdev checks.
- [Architecture](architecture.md) covers the repository map and current dependency diagram.
- [Documents, positions and edits](guides/positions-and-edits.md) explains URIs, snapshots, encodings, range validation, synchronization, text edits, workspace folders, configuration, file overlays and atomic `WorkspaceEdit` application.
- [Building a server](guides/building-a-server.md) shows options, typed and raw registration, feature providers, middleware, cancellation, timeouts, progress, client requests, dispatch, the connection lifecycle and lspdev verification.
- [Public API reference](reference/api.md) lists the public packages, central types and worked examples.
- [Protocol versions and profiles](reference/protocol-versions.md) explains 3.17, 3.18 and compatible-profile gating and lists every downgrade rule.
- [Errors and failure modes](reference/errors.md) maps JSON-RPC/LSP error codes and typed Go errors to their causes.
- [Example server](reference/example-server.md) documents the runnable `tiny-lsp` fixture server, its Tiny language, lspdev suites and snapshot proof.
- [ADR 0001](adr/0001-founding-decisions.md) records the accepted founding decisions.
- [Changelog](changelog.md) records what has shipped.
- [Glossary](glossary.md) defines the vocabulary used by the documentation.
