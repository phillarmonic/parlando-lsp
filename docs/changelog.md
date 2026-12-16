---
description: Release history for Parlando.
---

# Changelog

All notable changes are recorded here. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

### Changed

- Removed internal design notes, requirement labels and development reports from the repository and documentation.
- Installed `lspdev` in CI and release workflows through `phillarmonic/setup-lspdev` instead of building it from source.

### Fixed

- Enforced LF line endings for tracked text files so the `gofmt` check passes on Windows checkouts, and guarded the Windows process ID before converting it for `OpenProcess` so the `gosec` lint check passes there too.
- Fixed Windows workspace file URI handling so drive-letter roots and loaded files round-trip through canonical file URIs.
- Built the Windows `tiny-lsp` binary with its `.exe` suffix in the lspdev checks.
- Made the CI platform matrix fail fast, kept pull-request and push concurrency groups separate, and serialized Pages and release runs without cancelling an in-progress publish.

## [0.1.0] - 2026-12-16

### Added

- Published the documentation site to GitHub Pages from `master` and added a tag-driven release workflow that verifies `xdrun ci`, writes release notes from the promoted changelog and publishes the GitHub release.
- Added a concise agent setup guide at `docs/llms.txt`, served from the documentation site root, covering install, server wiring, verification and limits; the docs build now serves this curated file instead of the generated page index.
- Committed benchmarks under `bench/` for Content-Length framing, Jsonetto-backed JSON-RPC message encode/decode, UTF position conversion, text edit application and in-process dispatch. `xdrun bench` writes the evidence file `bench/results/parlando-bench-v1.txt` naming the corpus, source commit, machine and repetition count.
- Completed the documentation page map: `docs/getting-started.md`, `docs/reference/api.md` and `docs/reference/errors.md`, with every page pinned in the navigation and included in the `llms.txt` machine surface. The protocol-versions reference records every downgrade rule and the reviewed compatible-profile gating table, and the Shiki highlighter now bundles the Go grammar and custom fence handling used by the guide code blocks.
- `feature/diagnostics`, `feature/completion`, `feature/hover`, `feature/navigation`, `feature/symbols`, `feature/formatting`, `feature/rename` and `feature/codeaction` provider packages with capability registration, client-aware result shaping, snapshot validation, workspace edit validation and typed errors.
- The runnable Tiny example server in `examples/tiny-lsp` now implements the full feature set with deterministic language logic under `examples/tiny-lsp/tiny/`, golden tests, a middleware-based push diagnostic publisher, sample fixtures and reference documentation in `docs/reference/example-server.md`.
- Committed lspdev scenario suites under `testdata/lspdev/suites/` cover lifecycle, capabilities, every Tiny feature, push and pull diagnostics, applied edits and quick fixes, runtime document synchronization and unknown methods. The new `xdrun lsp-test` task runs all 224 cases across seven client profiles and LSP 3.17/3.18, and `xdrun ci` now runs `lsp-test`, `lsp-check` and `lsp-diff` together.
- Minimal `examples/tiny-lsp` server skeleton with `--stdio`, `--tcp` and `--version`, lifecycle, incremental text synchronization and a hover handler built only on the public packages, plus `lspdev.toml`, workspace fixtures, a committed interface snapshot and `lsp-check`/`lsp-diff` drun tasks wired into `xdrun ci`.
- `jsonrpc.Conn` now dispatches stream reads off the reader loop so closing a connection returns promptly even when the underlying stream cannot interrupt an in-progress `Read`.
- `server` package with validated options, per-connection sessions, typed and raw handler registration, ordered middleware, panic recovery, initialize/shutdown/exit lifecycle handling, cancellation and timeout controls.
- `server` cancellation and progress support: `$/cancelRequest` mapping with handler errors and `RequestCancelled` normalization, per-method timeouts that produce exactly one response while ignoring late handler results, opt-in `processId` watching, capability-gated work-done and partial-result progress with ordered begin/report/end and exactly-once termination, and a typed `Session.Client()` proxy with generic `Call`, `ClientError` values, pending-call cancellation on close, and `workspace.ConfigurationSource` implementation.
- Descriptor-derived server capabilities with typed option refinement, minimal capability defaults, runtime-owned `textDocumentSync` options, profile-gated 3.18 capability and method encoding, and position encoding negotiation.
- `server.Server.HandleCommand` typed `workspace/executeCommand` registration with sorted `executeCommandProvider` commands and `RequestFailed` error mapping.
- `jsonrpc.Conn.SetHandler` and `jsonrpc.Conn.Done` so a connection can be attached to a server session and observed for closure.
- `document.Store` with atomic full and incremental `didChange` handling, duplicate-open replacement, save and will-save hooks, and logged protocol violations.
- `document.ApplyTextEdits`, `FormattingEdits`, `RenameEdits` and snippet-edit validation with overlap detection and typed edit errors.
- `document` package with normalized URIs, LF/CRLF/CR line indexes, immutable snapshots, UTF-8/UTF-16/UTF-32 position conversion and typed range and position errors.
- `workspace` package with `Workspace` folder tracking, `ConfigurationSource` and cached `Configuration` sections, `OSLoader` and `Overlay` file resolution, immutable `Edit` building and profile encoding, and atomic `ApplyEdit`/`DryRunEdit` over in-memory document and file overlays.
- Go module `github.com/phillarmonic/parlando-lsp` targeting Go 1.27.5 with Jsonetto v0.2.0 pinned as its runtime dependency.
- `internal/version` package with the module version constant and a unit test.
- House repository files: MIT licence, `AGENTS.md`, `CLAUDE.md`, `repertoire.yaml`, `.golangci.yml`, `.gitignore` and `.graphifyignore`.
- Repository checks under `tools/`: `depscheck` for the repository import matrix, `docscheck` for docs navigation and internal links, and `apisnap` for public API snapshots under `testdata/api/`.
- `.drun/spec.drun` with separate check tasks and the `xdrun ci` check suite, plus `.github/workflows/ci.yml` running the checks on Linux, macOS and Windows.
- Zensical documentation site with strict validation, Phillarmonic theme assets, Shiki code blocks, Mermaid diagram viewer, glossary, and the `llms.txt` and `robots.txt` machine surface.
- Founding architecture decision record [ADR 0001](adr/0001-founding-decisions.md) recording the founding decisions.

[Unreleased]: https://github.com/phillarmonic/parlando-lsp/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/phillarmonic/parlando-lsp/releases/tag/v0.1.0
