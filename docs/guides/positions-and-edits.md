---
description: How Parlando's document and workspace packages model URIs, snapshots, synchronization, position encodings, ranges, workspace folders, configuration, file overlays and workspace edits.
---

# Documents, positions and edits

The `document` package holds the text model handlers share. It parses and
normalizes document URIs, indexes lines, converts between LSP positions and
byte or code point offsets in the negotiated encoding, validates ranges,
tracks open documents across synchronization notifications, and applies text
edits. A `document.Snapshot` is immutable, so a handler can keep the snapshot
it read while newer document versions arrive. The `workspace` package builds on
it for workspace folders, configuration caching, file overlays and atomic
`WorkspaceEdit` handling.

## Parse and normalize a URI

`document.ParseURI` validates a `DocumentUri` and returns a normalized
`document.URI`. The scheme is lowercased, the path keeps its decoded bytes and
percent escapes are written canonically, so equivalent encodings name the same
document:

```go
a, err := document.ParseURI("file:///a/b")
if err != nil {
    return err
}
b, err := document.ParseURI("file:///a/%62")
if err != nil {
    return err
}
fmt.Println(a.Equal(b)) // true
fmt.Println(a.String()) // file:///a/b
fmt.Println(b.Path())   // /a/b
```

Unicode file names round-trip through UTF-8 percent encoding. Reserved bytes
stay encoded: `file:///a%2Fb` keeps `%2F` in `String()` while `Path()` reports
the decoded `/a/b`. An invalid URI returns an error matching
`errors.Is(err, document.ErrInvalidURI)` and carries a `*document.URIError`
with the rejected text and reason.

`URI.String()` returns the normalized identity used by document stores.
`Scheme`, `IsFile`, `Path`, `Query` and `Fragment` expose the parsed pieces.

## Line index

A document is UTF-8 text. `document.NewLineIndex` records line start and
content-end byte offsets for LF, CRLF and lone CR terminators. A trailing
terminator creates an empty final line, an empty document has one empty line,
and no position exists between the CR and LF of a CRLF pair.

`LineIndex.LineCount`, `LineStart`, `LineEnd`, `LineOffsets` and
`ByteOffsetLine` read the index. A line number outside the document returns a
typed `*document.PositionError`.

## Immutable snapshots and position encodings

Create a snapshot for a normalized URI, version, text and encoding:

```go
uri, err := document.ParseURI("file:///workspace/main.go")
if err != nil {
    return err
}
snap, err := document.NewSnapshot(uri, 1, "a😀\n", lsp318.PositionEncodingKindUTF16)
if err != nil {
    return err
}
pos, err := snap.PositionAt(1) // after "a"
```

An empty encoding selects the LSP default `utf-16`. The supported encodings
are `PositionEncodingKindUTF16`, `PositionEncodingKindUTF8` and
`PositionEncodingKindUTF32`. An unsupported value returns an error matching
`document.ErrInvalidEncoding`.

`Snapshot.PositionAt` and `Snapshot.OffsetAt` convert between LSP positions and
UTF-8 byte offsets. `PositionAtRuneOffset` and `RuneOffsetAt` use Unicode code
point offsets in the whole text. The encoding decides the character unit of a
position:

| Encoding | One character unit |
| --- | --- |
| `utf-16` | One UTF-16 code unit; supplementary characters use two units |
| `utf-8` | One UTF-8 byte |
| `utf-32` | One Unicode code point |

An offset or position that falls inside a UTF-8 code point, inside a UTF-16
surrogate pair, or between the CR and LF of a CRLF pair returns a
`*document.PositionError` matching `document.ErrInvalidPosition`.

`OffsetAt` is strict and rejects a character past the line end.
`OffsetAtClamped` is the protocol-facing form: a character past the line end
clamps to the line end, while a missing line or a split code point remains an
error.

`Snapshot.URI`, `Version`, `Text`, `Lines` and `Encoding` read the snapshot.
Snapshots have no mutating methods, so retaining one across concurrent
requests is safe.

## Range validation

`Snapshot.ValidateRange` accepts a range whose start and end are valid
positions and whose end is not before its start. An empty range at the end of
the document is valid. `ValidateRangeClamped` applies the protocol clamp first.
Rejected ranges match `errors.Is(err, document.ErrInvalidRange)` and carry a
`*document.RangeError`; an underlying position failure is also reachable
through the error chain.

`RangeOffsets` and `RangeOffsetsClamped` return half-open UTF-8 byte offsets
for a valid range. `NormalizeRange` clamps overlong characters and returns the
equivalent range in the snapshot's encoding. `ContainsRange` compares two
valid ranges in the same offset model, and `ComparePositions` orders two
positions.

## Document store and synchronization

`document.NewStore` creates a concurrency-safe store over the open-document
set, using the session's position encoding and an optional `*slog.Logger`.
`Store.Snapshot` and `Store.Document` look documents up by normalized URI and
return the current immutable snapshot and its language id. `Store.Snapshots`
returns the snapshots of every open document ordered by normalized URI. A
snapshot already returned to a handler stays readable after later changes or a
close.

```go
store, err := document.NewStore(document.StoreOptions{
    Encoding: lsp318.PositionEncodingKindUTF16,
    Logger:   logger,
})
if err != nil {
    return err
}
err = store.DidOpen(lsp318.DidOpenTextDocumentParams{
    TextDocument: lsp318.TextDocumentItem{
        URI:        "file:///workspace/main.go",
        LanguageID: lsp318.LanguageKindGo,
        Version:    1,
        Text:       "package main\n",
    },
})
```

Synchronization notifications follow the open-document set. Violations are
logged with the URI and versions rather than answered:

- `DidOpen` adds a document. A duplicate `DidOpen` logs `ErrDuplicateOpen`
  and replaces the record with the new text and version.
- `DidChange` applies full-document and ranged changes in array order. Each
  change sees the result of the previous one, and the version must be greater
  than the current version. An invalid range, stale version or unknown event
  logs the violation and returns an error such as `ErrStaleVersion` or a
  `*document.ChangeError` naming the failing index; the old content and
  version remain in place. A successful array advances the version once.
- `DidSave` is accepted only when `SaveNotifications` is enabled or a
  `SaveHandler` is registered. Optional save text replaces the snapshot text
  at the current version, and the handler receives the updated snapshot.
- `DidClose` removes the document from the open set. Its version may restart
  after a close and reopen.
- `WillSave` and `WillSaveWaitUntil` dispatch only when their handlers are
  registered. `WillSaveWaitUntil` returns the handler's typed edits, or an
  empty slice when there is no handler or the handler returns nil.

## Text edits

`document.ApplyTextEdits` applies LSP `TextEdit` values to an immutable
snapshot and returns the resulting text:

```go
text, err := document.ApplyTextEdits(snap, []lsp318.TextEdit{{
    Range: lsp318.Range{
        Start: lsp318.Position{Line: 0, Character: 8},
        End:   lsp318.Position{Line: 0, Character: 12},
    },
    NewText: "world",
}})
```

All ranges refer to the original snapshot before any edit. Ranges must not
overlap, touching ranges are allowed, multiple inserts at one position keep
array order, and an insert at a replacement start comes before the replacement
text. An invalid range or overlap aborts the whole operation with a
`*document.EditError` naming the edit index and ranges; errors match
`document.ErrInvalidEdit` and either `document.ErrInvalidRange` or
`document.ErrOverlappingEdits`.

`document.FormattingEdits` converts `document.OffsetTextEdit` values, measured
in half-open UTF-8 byte offsets, to client-ready `TextEdit` values.
`document.RenameEdits` validates range edits for a rename result. Both reject
overlapping ranges before returning.

Snippet edits are validated with `document.ValidateSnippetEdits` under the same
range and overlap rules. Parlando represents snippets but does not expand them;
`document.ApplySnippetEdits` reports `document.ErrUnsupportedSnippet` when an
application asks to apply snippet edits as plain text.

## Workspace folders

`workspace.Workspace` tracks the folders from initialize parameters.
`Initialize` uses `workspaceFolders` when the client advertises workspace
folder support and otherwise falls back to `rootUri` or `rootPath`.
`DidChangeWorkspaceFolders` accepts added and removed folders only when the
client advertised that support and returns `ErrWorkspaceFoldersUnsupported`
otherwise. Duplicate normalized folder URIs collapse in first-seen order, and
`Folders` returns a copy handlers can read without holding a lock:

```go
folders := workspace.NewWorkspace()
if err := folders.Initialize(params); err != nil {
    return err
}
if err := folders.DidChangeWorkspaceFolders(foldersParams); err != nil {
    return err
}
current := folders.Folders()
```

## Configuration cache

`workspace.ConfigurationSource` is a small non-generic interface the server
can implement with its `workspace/configuration` proxy without `workspace`
importing `server`. `workspace.Configuration` caches sections returned by the
source, serves cached copies to handlers and refreshes previously requested
sections on `workspace/didChangeConfiguration`:

```go
config := workspace.NewConfiguration(workspace.ConfigurationOptions{
    Source:    source,
    Supported: true,
})
config.SetClientCapabilities(params.Capabilities)
value, err := config.Get(ctx, "tiny")
if errors.Is(err, workspace.ErrConfigurationUnsupported) {
    // The client did not advertise workspace.configuration.
}
if err := config.DidChangeConfiguration(ctx, change); err != nil {
    return err
}
```

When the client does not support configuration, `Get`, `Refresh` and
`DidChangeConfiguration` return a `*workspace.ConfigurationError` wrapping
`ErrConfigurationUnsupported` and never call the source. A source error or a
response with the wrong item count leaves the previous cache in place. A nil
source reports `ErrConfigurationSourceMissing` and a wrong-sized response
reports `ErrInvalidConfiguration`.

## File loading and overlay

File reads go through `workspace.FileLoader`. `OSLoader` converts file URIs
with percent decoding, resolves paths and rejects paths outside its configured
roots unless `AllowOutsideRoot` is set. Every failure is a typed
`*workspace.FileError` naming the URI and wrapping a sentinel such as
`ErrFileNotFound`, `ErrFilePermission`, `ErrOutsideRoot`,
`ErrUnsupportedScheme` or `ErrFileRead`.

`workspace.Overlay` resolves a document URI by preferring an open snapshot
from a `DocumentSource` such as `*document.Store` or `*workspace.State`; when
the document is not open it loads through the `FileLoader` and returns a
version-less snapshot with version 0 in the overlay encoding:

```go
loader, err := workspace.NewOSLoader(workspace.OSLoaderOptions{
    Roots: []string{workspaceRoot},
})
if err != nil {
    return err
}
overlay, err := workspace.NewOverlay(workspace.OverlayOptions{
    Documents: store,
    Loader:    loader,
})
if err != nil {
    return err
}
snapshot, err := overlay.Read(ctx, "file:///workspace/main.tiny")
```

An empty overlay encoding inherits the document source's negotiated encoding
and otherwise defaults to `utf-16`. With no open document and no loader,
`Read` returns a `FileError` wrapping `ErrNoLoader`.

## Building and encoding a workspace edit

`workspace.Edit` is an immutable description of a `WorkspaceEdit`.
`workspace.NewEditBuilder` adds `changes` or ordered `documentChanges`
operations (`TextDocumentEdit`, `CreateFile`, `RenameFile`, `DeleteFile`),
change annotations and optional 3.18 apply metadata. `Build` validates URIs,
operation kinds and every annotation reference before returning the value;
accessors return copies:

```go
builder := workspace.NewEditBuilder()
if err := builder.AddAnnotation("rename", lsp318.ChangeAnnotation{
    Label:             "Rename symbol",
    NeedsConfirmation: new(true),
}); err != nil {
    return err
}
version := int32(1)
if err := builder.AddAnnotatedTextEdit(uri, &version, lsp318.AnnotatedTextEdit{
    Range:        editRange,
    NewText:      "newName",
    AnnotationID: "rename",
}); err != nil {
    return err
}
if err := builder.AddCreateFile("file:///workspace/new.tiny", nil, nil); err != nil {
    return err
}
edit, err := builder.Build()
```

`Edit.Encode(profile, caps)` serializes the `WorkspaceEdit` deterministically
through Jsonetto and the generated profile marshalers. A snippet edit under
`Profile317` or a compatible session without snippet capability returns a
`*protocol.ProfileError` instead of emitting an illegal 3.18 member.
`Edit.EncodeApplyParams(profile, caps, label)` encodes the surrounding
`ApplyWorkspaceEditParams` so 3.18 metadata is gated by
`workspace.workspaceEdit.metadataSupport`.

## Applying an edit to workspace state

`workspace.State` is an in-memory workspace of open documents, virtual files
and folders. `workspace.ApplyEdit` applies an `Edit` atomically without writing
to disk:

```go
state, err := workspace.NewState(workspace.StateOptions{
    Loader: loader,
})
if err != nil {
    return err
}
if err := state.DidOpen(lsp318.DidOpenTextDocumentParams{
    TextDocument: lsp318.TextDocumentItem{
        URI:        "file:///workspace/main.tiny",
        LanguageID: "tiny",
        Version:    1,
        Text:       "let name = value\n",
    },
}); err != nil {
    return err
}
result, err := workspace.ApplyEdit(state, edit)
if err != nil {
    return err
}
```

When `documentChanges` is present, operations run in order and `changes` is
ignored; otherwise each document in `changes` is edited in sorted URI order.
A versioned `TextDocumentEdit` applies only to an open document at that exact
version, while a null version skips the check. Edits inside one document
follow the same non-overlap and insert-order rules as
`document.ApplyTextEdits`. Create and rename obey `overwrite` and
`ignoreIfExists` with overwrite winning when both are set; delete obeys
`recursive` and `ignoreIfNotExists`. Snippet edits cannot be applied as plain
text and report `document.ErrUnsupportedSnippet`.

If any operation fails, no part of the edit takes effect, edited open documents
keep their old versions, and the returned `*workspace.ApplyError` names the
operation index and cause. After a successful edit, each edited open document
advances its version once. The result lists the structured operations, the
annotations actually used and whether any used annotation requires
confirmation. `DryRunEdit` applies the same validation and returns those
structured operations without mutating the state, which lets a
rename or code-action provider check a candidate edit against overlays before
sending it to the client.

## See also

- [Architecture](../architecture.md) places the package in the dependency
  graph.
- The [Protocol versions](../reference/protocol-versions.md) page explains
  how position encodings are negotiated with the client.
- [Glossary](../glossary.md) defines snapshot, position encoding, incremental
  sync and text edits.
