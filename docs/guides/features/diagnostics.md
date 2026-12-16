---
description: Push and pull diagnostics with Parlando's feature/diagnostics package, including the provider API, versioned publishing, unchanged result ids, deterministic ordering, capability options and refresh gating.
---

# Diagnostics

`feature/diagnostics` provides both LSP diagnostic models on top of the
generated `lsp318` types. Push diagnostics send versioned
`textDocument/publishDiagnostics` notifications from a handler. Pull
diagnostics register `textDocument/diagnostic` and optional
`workspace/diagnostic` handlers, returning full or unchanged reports.

Both paths validate diagnostic ranges against the immutable document snapshot
they were computed from, using the snapshot's negotiated position encoding.
Related information, tags, code, codeDescription, source and data fields are
passed through unchanged. The server's profile encoder handles 3.18 shaping,
such as downgrading a markup message when the client did not advertise
`textDocument.diagnostic.markupMessageSupport`.

## Provider API

A provider implements one non-generic method:

```go
type Provider interface {
    Diagnostics(ctx context.Context, snapshot *document.Snapshot) ([]lsp318.Diagnostic, error)
}
```

The provider receives an immutable `*document.Snapshot` and returns generated
diagnostics. It should check `ctx` during long work. Returning `nil` diagnostics
is treated as an empty list.

```go
type tinyProvider struct{}

func (tinyProvider) Diagnostics(ctx context.Context, snapshot *document.Snapshot) ([]lsp318.Diagnostic, error) {
    if err := ctx.Err(); err != nil {
        return nil, err
    }
    if !strings.Contains(snapshot.Text(), "undefined") {
        return []lsp318.Diagnostic{}, nil
    }
    severity := lsp318.DiagnosticSeverityError
    return []lsp318.Diagnostic{{
        Range:    lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 3}},
        Severity: &severity,
        Code:     lsp318.NewDiagnosticCodeFromString("TINY001"),
        Source:   new("tiny"),
        Message:  lsp318.NewDiagnosticMessageFromString("undefined name"),
    }}, nil
}
```

Every diagnostic range must be inside the snapshot. An out-of-range diagnostic
or invalid related-information location fails with a `*diagnostics.DiagnosticError`
wrapping `diagnostics.ErrInvalidDiagnostic`; on a pulled request or publish the
server returns an internal error instead of sending an invalid range.

By default diagnostics in one report are sorted deterministically by document
order (range start line and character), then severity, then message. Set
`Options.PreserveOrder` to keep the provider's order when the provider's
ordering is significant. Diagnostic values remain plain generated `lsp318`
values, so tests can encode them deterministically or inspect them directly.

## Push diagnostics

A `Publisher` is bound to a `*server.Session` and sends
`textDocument/publishDiagnostics` through the session's typed client proxy:

```go
publisher, err := diagnostics.NewPublisher(session)
if err != nil {
    return err
}
snapshot, ok := session.Snapshot(uri)
if !ok {
    return nil
}
return publisher.Publish(ctx, snapshot, items)
```

`Publish` refuses a snapshot whose version is older than the open document's
current version with `diagnostics.ErrStaleVersion` and sends nothing. The
published params carry the normalized URI, the snapshot version and the
ordered diagnostic list. `Clear(ctx, snapshot)` publishes an empty list, which
serializes as `"diagnostics":[]` and clears the document's diagnostics on the
client. It applies the same version check as `Publish`.

Push publishing needs no server capability registration. A typical handler
computes diagnostics from the current snapshot when a document opens or
changes:

```go
if err := srv.HandleNotification(lsp318.TextDocumentDidChange, func(ctx context.Context, session *server.Session, params lsp318.DidChangeTextDocumentParams) error {
    snapshot, ok := session.Snapshot(params.TextDocument.URI)
    if !ok {
        return nil
    }
    items, err := provider.Diagnostics(ctx, snapshot)
    if err != nil {
        return err
    }
    publisher, err := diagnostics.NewPublisher(session)
    if err != nil {
        return err
    }
    return publisher.Publish(ctx, snapshot, items)
}); err != nil {
    return err
}
```

## Pull diagnostics

A `Manager` registers pull handlers for one provider:

```go
manager, err := diagnostics.NewManager(provider, diagnostics.Options{
    InterFileDependencies: true,
    WorkspaceDiagnostics:  true,
    Identifier:            new("tiny"),
    WorkDoneProgress:      new(true),
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

`Register` installs `textDocument/diagnostic` with the computed
`lsp318.DiagnosticOptions`: `WorkspaceDiagnostics`, `InterFileDependencies`,
`Identifier` and `WorkDoneProgress` become the advertised `diagnosticProvider`
capability. When `WorkspaceDiagnostics` is true it also installs
`workspace/diagnostic`.

A document pull returns a `DocumentDiagnosticReport`. The manager computes a
stable `resultId` from the snapshot URI, version and ordered diagnostics. When
the request carries a `previousResultId` equal to that result id, the response
is an unchanged report with the same id; otherwise the manager returns a full
report with all diagnostics. A changed snapshot produces a new result id, so an
old `previousResultId` always recomputes the full report.

A workspace pull runs the provider for every open document snapshot in
normalized URI order and returns a `WorkspaceDiagnosticReport`. Each item is a
full or unchanged workspace document report with the document URI and version.
A workspace item is unchanged only when the request's `previousResultIds`
contains the matching URI and result id.

### Refresh gating

`workspace/diagnostic/refresh` is only sent when the client advertises
`workspace.diagnostics.refreshSupport`. Check `manager.SupportsRefresh(session)`
or call `manager.Refresh(ctx, session)`:

```go
if err := manager.Refresh(ctx, session); errors.Is(err, diagnostics.ErrRefreshUnsupported) {
    // The client did not advertise workspace.diagnostics.refreshSupport.
}
```

When the capability is absent, `Refresh` returns
`diagnostics.ErrRefreshUnsupported` and sends no request. When it is present,
the call goes through `session.Client().Call` with the typed
`lsp318.WorkspaceDiagnosticRefresh` descriptor.

## Capability options

| Option | Effect |
| --- | --- |
| `InterFileDependencies` | Advertises whether edits in one file can change diagnostics in another. |
| `WorkspaceDiagnostics` | Advertises workspace diagnostics and registers `workspace/diagnostic`. |
| `Identifier` | Sets the optional `diagnosticProvider.identifier`. |
| `WorkDoneProgress` | Sets the optional `diagnosticProvider.workDoneProgress`. |
| `PreserveOrder` | Keeps provider ordering instead of the deterministic sort. |

`manager.DiagnosticOptions()` returns a copy of the computed generated options
for inspection.

## Error behaviour

- `diagnostics.ErrInvalidProvider` is returned by `NewManager` for a nil
  provider.
- `diagnostics.ErrInvalidSession` is returned by `NewPublisher` and the pull
  handlers for a nil session.
- `diagnostics.ErrStaleVersion` is returned by `Publisher.Publish` and `Clear`
  for an older snapshot version; no notification is sent.
- `diagnostics.ErrInvalidDiagnostic` wraps validation failures as a
  `*diagnostics.DiagnosticError` naming the URI, diagnostic index and field.
- `diagnostics.ErrDocumentNotOpen` is returned when a document pull names a URI
  outside the session's open document set.
- `diagnostics.ErrRefreshUnsupported` is returned by `Manager.Refresh` when the
  client did not advertise refresh support.
- `diagnostics.RegistrationError` names the feature (`diagnostics`) and the
  failed LSP method and wraps the server error. A duplicate provider
  registration returns this error wrapping `server.ErrDuplicateMethod`; an
  unsupported capability wraps `server.ErrCapabilityUnsupported`.

## See also

- [Building a server](../building-a-server.md) covers sessions, typed
  registration, derived capabilities and the client proxy.
- [Documents, positions and edits](../positions-and-edits.md) describes the
  snapshots a provider receives.
