<div align="center">
  <img src="docs/assets/phillarmonic-symbol.png" alt="Parlando" width="120">
  <h1>Parlando</h1>
  <p><strong>Build a Language Server in Go without writing the protocol plumbing.</strong></p>
  <p>Parlando is a Go toolkit for LSP 3.17 and 3.18 servers. You write the language logic. It handles framing, JSON-RPC, typed messages, lifecycle, documents, positions, workspace edits and feature providers.</p>
  <p>
    <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go&amp;logoColor=white" alt="Go 1.27.5"></a>
    <a href="docs/reference/protocol-versions.md"><img src="https://img.shields.io/badge/LSP-3.17%20%7C%203.18-5B5BD6" alt="LSP 3.17 and 3.18"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-green" alt="MIT License"></a>
    <a href=".github/workflows/ci.yml"><img src="https://github.com/phillarmonic/parlando-lsp/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  </p>
</div>

Every LSP server starts with the same pile of work: Content-Length framing, request correlation, capability negotiation, open-document tracking, UTF-16 position math, edit validation and client-shaped responses. Parlando owns that layer. You register typed handlers or feature providers and spend the day on parsing, analysis and edits for your language.

## Why Parlando

- **Typed from the official protocol source.** LSP 3.17 and 3.18 metaModels are vendored and generated into separate packages. Method descriptors carry capability metadata, so `initialize` advertises exactly what your server can dispatch.
- **One JSON layer, deterministic output.** Every message goes through Jsonetto v0.2.0 on `encoding/json/v2`, preserving member order and number lexemes. No `encoding/json` v1, no cgo, no `unsafe`.
- **The boring parts are already built.** Content-Length framing, stdio and TCP transport, request correlation, cancellation, per-method timeouts, progress, middleware, panic recovery, document synchronization, position encodings, workspace configuration and atomic `WorkspaceEdit` application.
- **Feature packages with guardrails.** Diagnostics (push and pull), completion, hover, navigation, symbols, formatting, rename and code actions share provider contracts, capability registration, snapshot validation and typed errors.
- **A complete reference server.** `examples/tiny-lsp` uses only the public packages and wires all eight feature packages over stdio or TCP. It works as a starter template and as the end-to-end lspdev proof.

## Quick start

Create a server, register a typed hover handler and serve it over stdio:

```go
srv, err := server.New(server.Options{
    Name:    "my-lsp",
    Version: "0.1.0",
})
if err != nil {
    log.Fatal(err)
}

err = srv.HandleRequest(lsp318.TextDocumentHover, func(ctx context.Context, session *server.Session, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
    snapshot, ok := session.Snapshot(params.TextDocument.URI)
    if !ok {
        return protocol.NullOf[lsp318.Hover](), nil
    }
    return protocol.Some(lsp318.Hover{
        Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
            Kind:  lsp318.MarkupKindPlainText,
            Value: snapshot.Text(),
        }),
    }), nil
})
if err != nil {
    log.Fatal(err)
}

log.Fatal(srv.Serve(ctx, transport.NewStdioConn(os.Stdin, os.Stdout)))
```

Prefer feature providers? The `feature/*` managers register the methods, advertise the capability options and validate every result for you. The full walkthrough lives in [Building a server](docs/guides/building-a-server.md).

## Try the example server

`tiny-lsp` is a runnable server for a small fixture language. It implements every feature package and builds only on Parlando's public API.

```sh
go build -o bin/tiny-lsp ./examples/tiny-lsp
./bin/tiny-lsp --stdio
# or serve TCP instead:
./bin/tiny-lsp --tcp 127.0.0.1:7777
```

Run its Go tests and the protocol proof:

```sh
go test ./examples/tiny-lsp/...
xdrun lsp-test   # 224 scenario cases across 7 client profiles and both LSP specs
xdrun lsp-check  # 14 conformance cells with zero errors, warnings or info
xdrun lsp-diff   # live interface compared against the committed snapshot
```

## What's inside

| Package | What it gives you |
| --- | --- |
| `jsonrpc` | JSON-RPC 2.0 envelopes, Content-Length framing, request correlation, pending calls, outbound cancellation and typed errors. |
| `transport` | Stdio and TCP byte streams with tracked connection lifecycle. |
| `protocol`, `protocol/lsp317`, `protocol/lsp318` | Shared runtime helpers, official generated LSP 3.17 and 3.18 types, or-types, nullability and method descriptors. |
| `document` | Normalized URIs, line indexes, immutable snapshots, UTF-8/UTF-16/UTF-32 positions, range validation, synchronization store and text edits. |
| `workspace` | Workspace folders, configuration caching, file loading and overlays, immutable `WorkspaceEdit` values and atomic overlay application. |
| `server` | Options, lifecycle, derived capabilities, typed and raw handlers, commands, middleware, cancellation, timeouts, progress and typed client requests. |
| `feature/*` | Provider managers for diagnostics, completion, hover, navigation, symbols, formatting, rename and code actions. |

## Tested where it counts

Parlando is developed against the same checks a server needs in production. `xdrun ci` runs 13 checks: formatting, vet, lint, unit tests, import-boundary rules, documentation checks, generated-code checks, metaModel coverage, API snapshots, lspdev conformance and scenarios, interface snapshot diff and a strict Zensical build. The GitHub Actions workflow runs the same checks on Linux, macOS and Windows.

- **Both protocol revisions in lockstep.** Generated packages, downgrade tests, the 3.18 superset check and compatible-profile capability gating are part of the repository.
- **Protocol proof with lspdev.** The example passes 14 conformance cells across 7 client profiles and both LSP specs, 224 scenario case runs, and an interface snapshot diff with no conformance allow-lists.
- **Tests that keep moving parts honest.** The suite includes race-detector runs, fuzz seeds for frame reading and message decoding, seeded property tests for positions and text edits, and goroutine-leak checks.
- **Evidence you can inspect.** Public API snapshots live in `testdata/api/` and benchmark results live in `bench/results/`.
- **Docs that build strict.** Guides, API and error references, protocol version notes, a glossary and a curated `llms.txt` setup guide all ship with the repository.

## Install

```sh
go get github.com/phillarmonic/parlando-lsp@latest
```

Parlando requires Go 1.27.5 and has one runtime dependency, Jsonetto v0.2.0. The first release is v0.1.0; `@latest` resolves to the newest tagged release.

## Documentation

- [Documentation site](https://phillarmonic.github.io/parlando-lsp/) covers the toolkit, guides and references.
- [llms.txt](https://phillarmonic.github.io/parlando-lsp/llms.txt) is a compact setup guide for coding agents.
- [Getting started with tiny-lsp](docs/getting-started.md) builds and runs the example over stdio or TCP.
- [Building a server](docs/guides/building-a-server.md) explains handlers, feature providers, profiles, middleware, cancellation and client requests.
- [Public API reference](docs/reference/api.md) lists the public packages, central types and worked examples.
- [Protocol versions and profiles](docs/reference/protocol-versions.md) records every 3.17/3.18 difference and downgrade rule.
- [Errors and failure modes](docs/reference/errors.md) maps wire errors and Go error values to their causes.
- [Example server](docs/reference/example-server.md) documents Tiny, its fixtures and the lspdev loops.

## Development

The repository is a single Go module. `.drun/spec.drun` defines every check as its own drun task, and `xdrun ci` runs the full check suite. Individual tasks such as `xdrun test`, `xdrun lsp-test`, `xdrun lsp-check`, `xdrun lsp-diff` and `xdrun docs:build` run standalone. The docs build uses `uv`; the lspdev tasks use `lspdev` v0.2.1 and fail with the install command when it is missing.

## Benchmarks

`xdrun bench` runs the benchmarks under `bench/` and writes `bench/results/parlando-bench-v1.txt` with the corpus, source commit, machine, repetition count and raw output. Any performance number in README or docs cites that committed result file because the numbers are machine-specific.

## Licence

MIT. See [LICENSE](LICENSE).

By Phillarmonic Software. If Parlando saves you from writing another Content-Length parser, a star helps other Go developers find it.
