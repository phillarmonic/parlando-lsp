---
description: Accepted founding decisions for Parlando.
---

# ADR 0001: Founding decisions

- **Status:** Accepted
- **Date:** 2026-12-15

## Context

Parlando is a Go toolkit for building Language Server Protocol servers. Its
package boundaries, protocol profiles and quality bar are settled by the
founding decisions below. This record keeps those decisions in the
documentation site so later changes can cite them. They are not reopened
without asking the owner.

## Decisions

| Decision | Reason |
| --- | --- |
| Module path `github.com/phillarmonic/parlando-lsp`; library name Parlando; MIT licence | Repository README and house convention; package published as a Go module |
| Go 1.27.5; `drun` + `xdrun ci`; GitHub Actions on Linux, macOS and Windows | Organisation baseline and sibling Go repositories |
| Jsonetto v0.2.0 on `encoding/json/v2`/`jsontext` is the only JSON layer; no other JSON engine, no cgo, no `unsafe` | Owner direction from the Egua protocol revision; Jsonetto is the Phillarmonic JSON foundation |
| Support LSP 3.17 and 3.18 with separate generated packages from vendored official metaModels | `lspdev` supports both; full server toolkit needs complete types for both rather than a narrow hand subset |
| Generate protocol types and method tables; generated files are never edited by hand; `gen-check` and `metacheck` enforce drift | Removes hand-written struct bugs seen in drun and makes metaModel upgrades reviewable |
| Full server toolkit v1: wire/transports, types, lifecycle/dispatch, documents/positions, workspace edits, and feature packages for diagnostics, completion, hover, navigation, symbols, formatting, rename and code actions | Owner selected the full toolkit over core-only scope; Cavalete and other servers should supply language logic only |
| Server-side toolkit only; no LSP client library or editor framework; a minimal client proxy exists only for server-to-client requests | The product is for building language servers; lspdev owns the test client |
| Transports are stdio and TCP; named pipes and Node IPC are out of scope like lspdev | Covers editors on all target platforms; simpler and testable |
| Default profile is compatible: 3.17 output plus each 3.18 addition whose governing client capability the client advertised, from a reviewed gating table; ungated 3.18 additions are dropped; explicit `Profile317` and `Profile318` select one revision | LSP has no wire revision field; one server binary must pass both lspdev spec runs without leaking new fields into 3.17, and per-field gating is ordinary LSP capability negotiation rather than revision guessing (revised 2026-12-15 during review) |
| Ship runnable `examples/tiny-lsp` built only on public API, with an lspdev scenario suite, `check` and snapshot diff in CI | Owner selected shipping an example; provides a starter template and end-to-end oracle |
| lspdev is installed as a pinned external tool in CI, not a library dependency | Keeps the library module graph to Jsonetto; matches lspdev's own release model |
| Public packages are `jsonrpc`, `transport`, `protocol`, `protocol/lsp317`, `protocol/lsp318`, `document`, `workspace`, `server` and `feature/*`; feature packages register into server and server never imports them | Dependency direction stays acyclic and modular; one concern per package |
| One document model owns URIs, line indexes, UTF-8/16/32 conversions, incremental changes and text-edit validation | Prevents every server repeating position bugs; lspdev positions tests become verifiable |
| `workspace.Edit` applies `WorkspaceEdit` atomically to overlays only; the toolkit never writes user files | Keeps IO ownership out of server logic and supports dry-run validation of rename/code-action edits |
| Every change passes `xdrun ci` before commit; checks are not weakened, skipped or replaced with placeholders | Quality verification requirement and house rule; checks stay reproducible |
| Tests are hermetic; race detector; fuzz seeds; property tests for documents; API snapshots; metacheck/depscheck/docscheck/gen-check checks in `xdrun ci` | Quality bar for a library consumed by other tools |
| Any benchmark claim cites a committed result under `bench/results/` produced by `xdrun bench` | House evidence rule |
| Companion skill for agents in the Phillarmonic `ai-skills` repository is created after Parlando is public, outside this repository's initial implementation | Owner direction; publishing consent is separate and skill teaches the released API |
| Handlers, feature providers and the client proxy use only `lsp318` types; generated profile marshalers downgrade output for `Profile317` and, per the gating table, the compatible profile; `lsp317` is the conformance oracle; `metacheck` enforces the superset rule | The vendored metaModels show 3.18 is a wire-level superset of 3.17 with all added properties optional and three widened fields, so one type family serves both revisions (decided 2026-12-15 during review) |
| Typed method descriptors (`protocol.Request[P, R]`, `protocol.Notification[P]`) drive registration and client calls through Go 1.27 generic methods on concrete types; interfaces keep non-generic methods | Removes generated per-method helpers and the import cycle they would need, with inferred type arguments at call sites |
| Typed LSP decoding discards unknown members (the `encoding/json/v2` default) and never rejects them; generated structs do not retain unknowns; a strict reject mode is test-only | Real clients send vendor and newer-revision fields; rejecting breaks `initialize`, and re-emitting unvalidated members could violate the session profile (decided 2026-12-15 during review) |
| Capabilities derive from typed descriptors carrying the metaModel's `serverCapability`/`clientCapability` paths (plus a reviewed table for the 14 methods without them); registering any typed handler advertises its capability, refinable with typed options; the eight feature packages are curated helpers on the same API | Servers need signature help, semantic tokens, inlay hints and other methods without a feature package; registering any typed handler advertises its capability by construction |

## Consequences

- The repository follows the module, licence, Go, check, GitHub Actions,
  Jsonetto pin and external tool decisions above.
- The protocol, runtime, document, workspace, feature and example packages
  follow the remaining decisions, with generated packages owned by the
  generator and never edited by hand.

## References

- [Architecture](../architecture.md)
- [Glossary](../glossary.md)
