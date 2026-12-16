---
description: Current repository layout, dependency diagram and package boundary for Parlando.
---

# Architecture

Parlando is one Go module with its documentation site at the repository root. This page maps the repository as it exists today.

## Repository map

| Path | Responsibility |
| --- | --- |
| `go.mod`, `go.sum` | Declare module `github.com/phillarmonic/parlando-lsp`, Go 1.27.5 and Jsonetto v0.2.0 |
| `jsonrpc/` | JSON-RPC 2.0 messages, error codes, Content-Length framing and request correlation |
| `transport/` | Stdio and TCP byte streams |
| `protocol/` | Shared version, nullable, or-type, raw and method-descriptor runtime |
| `protocol/lsp317/`, `protocol/lsp318/` | Generated LSP types, enums, or-types and method tables |
| `document/` | URIs, line indexes, immutable snapshots, position encodings, synchronization and edits |
| `workspace/` | Workspace folders, configuration cache, file loader and overlay, and atomic workspace edits |
| `server/` | Server options, sessions, lifecycle, derived capabilities, commands, typed and raw registration, dispatch and middleware |
| `feature/*/` | Provider contracts, capability registration, result shaping and validation for diagnostics, completion, hover, navigation, symbols, formatting, rename and code actions |
| `examples/tiny-lsp/` | Runnable Tiny fixture server using every feature package, built only on the public packages |
| `lspdev.toml` | `tiny` profile and workspace settings for lspdev |
| `testdata/lspdev/` | Tiny fixture workspace, scenario suites, golden files and the committed lspdev interface snapshot |
| `internal/version/` | Holds the `Version` constant for build metadata |
| `.drun/spec.drun` | Defines the local and CI check suite (`xdrun ci`) and its individual checks |
| `.github/workflows/ci.yml` | Runs `xdrun ci` on Linux, macOS and Windows with pinned Go, uv and tools |
| `tools/depscheck/` | Enforces the repository package import matrix |
| `tools/docscheck/` | Checks docs navigation and internal links |
| `tools/apisnap/` | Extracts public API declarations into `testdata/api/` snapshots |
| `testdata/api/` | Committed public API snapshots compared by `xdrun api-check` |
| `docs/` | Zensical pages, stylesheets, scripts and component assets |
| `docs/adr/` | Architecture decision records, starting with the founding ADR |
| `overrides/` | Zensical template overrides for structured data |
| `AGENTS.md`, `CLAUDE.md` | Guidance for coding agents, with `CLAUDE.md` pointing at `AGENTS.md` |
| `repertoire.yaml` | Declares the workflow skills used by the repository |
| `.golangci.yml`, `.gitignore`, `.graphifyignore` | Lint rules, ignored build output and Graphify exclusions |

## Current dependency diagram

```mermaid
flowchart LR
  repo["parlando-lsp repository"] --> module["Go module"]
  repo --> docs["Zensical documentation"]
  repo --> tools["tools/* checks"]
  module --> stdlib["Go standard library"]
  module --> jsonetto["Jsonetto v0.2.0"]
  module --> jsonrpc["jsonrpc"]
  module --> transport["transport"]
  module --> protocol["protocol"]
  protocol --> generated["protocol/lsp317, protocol/lsp318"]
  module --> document["document"]
  document --> protocol
  document --> generated
  module --> workspace["workspace"]
  workspace --> document
  workspace --> protocol
  workspace --> generated
  module --> server["server"]
  server --> jsonrpc
  server --> transport
  server --> protocol
  server --> generated
  server --> document
  server --> workspace
  server --> version
  module --> feature["feature/*"]
  feature --> server
  feature --> protocol
  feature --> generated
  feature --> document
  feature --> workspace
  module --> version["internal/version"]
  tools --> stdlib
```

The module declares Jsonetto v0.2.0 as its runtime dependency. `jsonrpc` imports the standard library and Jsonetto, `transport` imports only the standard library, `protocol` and its generated packages share the runtime, `document` imports only the standard library, `protocol` and `protocol/lsp318`, `workspace` imports only the standard library, `protocol`, `protocol/lsp318` and `document`, `server` imports `jsonrpc`, `transport`, `protocol`, `protocol/lsp318`, `document`, `workspace` and `internal/version`, and each `feature/*` package imports only the standard library, `protocol`, `protocol/lsp318`, `document`, `workspace` and `server`. `xdrun deps-check` enforces this dependency direction.

## Public API boundary

The public library packages are `jsonrpc`, `transport`, `protocol`, `protocol/lsp317`, `protocol/lsp318`, `document`, `workspace`, `server` and the `feature/*` packages. `internal/version` sits under `internal/`, and the tools under `tools/` are repository commands, so both are outside the public API. `testdata/api/` records the public API snapshots for the packages that exist.

## Document model

[Documents, positions and edits](guides/positions-and-edits.md) covers the `document` package: URI normalization, LF/CRLF/CR line indexes, immutable snapshots, UTF-8/UTF-16/UTF-32 conversions, range validation, synchronization store, save hooks and text-edit application. It also covers `workspace`: folder tracking, configuration caching, file overlays and atomic `WorkspaceEdit` building and application.

## Server runtime

[Building a server](guides/building-a-server.md) covers `server.New`, typed and raw handler registration, feature providers, descriptor-derived capabilities, profile encoding, typed commands, middleware, cancellation, per-method timeouts, progress reporting, typed client requests, request dispatch, ordered document synchronization, the initialize, shutdown and exit lifecycle and lspdev verification. The `feature/*` packages build on that runtime for diagnostics, completion, hover, navigation, symbols, formatting, rename and code actions; the runnable `examples/tiny-lsp` server wires all eight managers.

## Founding decisions

[ADR 0001](adr/0001-founding-decisions.md) records the accepted founding decisions, including the protocol profiles, handler types and descriptor-derived capabilities.

## Local checks

The local check suite is `xdrun ci`, which runs every current check as its own drun task:

```bash
xdrun ci
```

The individual checks are `xdrun fmt`, `xdrun vet`, `xdrun lint`, `xdrun test`, `xdrun deps-check`, `xdrun docs-check`, `xdrun gen-check`, `xdrun metacheck`, `xdrun api-check`, `xdrun lsp-check`, `xdrun lsp-test`, `xdrun lsp-diff` and `xdrun docs:build`. `xdrun format` rewrites Go files instead of checking them. The three lspdev checks fail with an install message when `lspdev` is unavailable. The GitHub Actions workflow runs the same checks on Linux, macOS and Windows.
