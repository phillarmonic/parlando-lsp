---
description: Definitions for the vocabulary the Parlando documentation uses.
---

# Glossary

## Parlando

The Go toolkit in this repository for building LSP servers; module `github.com/phillarmonic/parlando-lsp`.

## LSP

Language Server Protocol; Parlando targets revisions 3.17 and 3.18.

## JSON-RPC 2.0

The message envelope protocol carried by LSP, with requests, notifications, responses and error objects.

## Frame

One `Content-Length` header block plus its exact-length UTF-8 JSON body on an LSP stream.

## Jsonetto

`github.com/concertalis/jsonetto` v0.2.0, the order-preserving JSON library on `encoding/json/v2` used for every JSON operation.

## metaModel

The official machine-readable description of an LSP revision's structures, enumerations, aliases, or-types, requests and notifications.

## Generated protocol package

`protocol/lsp317` or `protocol/lsp318`, produced by `parlando-gen` from a vendored metaModel and never edited by hand.

## Protocol profile

The server setting that selects which revision's fields may be emitted: 3.17, 3.18 or the compatible intersection.

## Or-type

An LSP union value that can decode from more than one JSON shape, such as `TextDocumentSyncOptions | TextDocumentSyncKind`.

## Nullable wrapper

A type that distinguishes an absent JSON member, an explicit `null` and a value.

## Snapshot

An immutable view of a document at a URI, version and encoding used by handlers during a request.

## Position encoding

The negotiated counting unit for LSP half-open character offsets: `utf-16` (default), `utf-8` or `utf-32`.

## Incremental sync

Sending `didChange` ranges against the previous document state rather than replacing the whole text.

## WorkspaceEdit

An LSP value containing text edits and/or file operations to apply atomically by the client.

## Provide / provider

A server feature implementation registered with Parlando that contributes capability and handles one or more LSP methods.

## Push diagnostics

Diagnostics sent by the server with `textDocument/publishDiagnostics`.

## Pull diagnostics

Diagnostics requested by the client with `textDocument/diagnostic` or `workspace/diagnostic`.

## Work-done progress

`$/progress` notifications for a client or server token, advertised only when the client supports progress.

## lspdev

The Phillarmonic LSP conformance and scenario test harness used as Parlando's protocol oracle.

## tiny-lsp

The runnable fixture language server under `examples/tiny-lsp` built only on Parlando's public API.

## House rules

The `andy-house-rules` coding-agent guideline collection shared with the project.

## Repertoire skill

A portable agent skill declared in `repertoire.yaml`; the companion Parlando skill arrives in `ai-skills` after public release.
