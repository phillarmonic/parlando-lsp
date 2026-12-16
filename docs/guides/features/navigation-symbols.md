---
description: Navigation and symbol feature packages for Parlando, covering optional provider registration, location and link shaping, document symbol hierarchy validation and workspace symbol capability shaping.
---

# Navigation and symbols

`feature/navigation` and `feature/symbols` provide provider contracts,
capability advertisement and result validation on top of the generated
`lsp318` types. Both packages follow the diagnostics provider model: a provider
receives immutable `*document.Snapshot` values, returns generated `lsp318`
values or typed errors, and the manager validates the answer against the
snapshots before the server encodes it. The server's profile encoder still
applies protocol-version shaping, such as removing 3.18-only fields for a 3.17
or compatible session.

## Navigation

Navigation has one optional provider interface per method:

```go
type DefinitionProvider interface {
    Definition(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[navigation.Result], error)
}

type ReferencesProvider interface {
    References(ctx context.Context, snapshot *document.Snapshot, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error)
}
```

The other interfaces are `DeclarationProvider`, `TypeDefinitionProvider` and
`ImplementationProvider` with the matching generated params. A provider may
implement any subset of them. `NewManager` detects the implemented interfaces
and `Register` installs only those methods, so only the corresponding server
capabilities are advertised.

```go
type tinyNavigation struct{}

func (tinyNavigation) Definition(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[navigation.Result], error) {
    if err := ctx.Err(); err != nil {
        return protocol.NullOf[navigation.Result](), err
    }
    return protocol.Some(navigation.Result{
        Locations: []lsp318.Location{{
            URI:   snapshot.URI().String(),
            Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
        }},
    }), nil
}

manager, err := navigation.NewManager(tinyNavigation{}, navigation.Options{
    WorkDoneProgress: new(true),
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

`navigation.Result` carries either `Locations` or `Links`, never both. A nil
slice pair encodes as an empty array. Return `protocol.NullOf[navigation.Result]()`
when there is no answer; the handler emits an explicit JSON `null` result field
rather than omitting `result`. `References` returns
`protocol.Nullable[[]lsp318.Location]` for the same reason.

### Location links and validation

Navigation results are shaped per method using the client's matching link
capability (`textDocument.definition.linkSupport`,
`textDocument.declaration.linkSupport`, `textDocument.typeDefinition.linkSupport`
and `textDocument.implementation.linkSupport`):

- A provider's `Links` are emitted as `LocationLink` values only when the client
  advertises link support for that method. `targetSelectionRange` and
  `originSelectionRange` are preserved.
- Without link support, each `LocationLink` is downgraded to a `Location` using
  its `targetSelectionRange` as the location range.
- `Locations` are always emitted as `Location` values, even when the client also
  supports links.
- A result containing both `Locations` and `Links` returns
  `navigation.ErrInvalidResult` as a `*navigation.ValidationError`.

Every returned URI is parsed and validated. When a location or link targets
either the request snapshot or another open document snapshot, its ranges are
validated against that snapshot. Ranges for closed or unknown URIs are checked
for ordering and, for links, `targetSelectionRange` must be contained by
`targetRange`; `originSelectionRange` is validated against the request
snapshot. Invalid results return `*navigation.ValidationError` wrapping
`navigation.ErrInvalidLocation` or `navigation.ErrInvalidResult`, and through
the server become internal errors instead of invalid locations on the wire.

For `textDocument/references`, the manager passes `params.Context` through
unchanged. Providers must inspect `params.Context.IncludeDeclaration` and omit
the declaration location when it is false; tests can assert both values are
handled.

## Symbols

A document symbol provider implements `Provider` and returns the generated
`TextDocumentDocumentSymbolResult` union:

```go
type Provider interface {
    DocumentSymbols(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error)
}
```

Return hierarchical `[]lsp318.DocumentSymbol` values with
`NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol`, or flat
`[]lsp318.SymbolInformation` values with
`NewTextDocumentDocumentSymbolResultFromSliceSymbolInformation`.

```go
type tinySymbols struct{}

func (tinySymbols) DocumentSymbols(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
    if err := ctx.Err(); err != nil {
        return lsp318.TextDocumentDocumentSymbolResult{}, err
    }
    return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol([]lsp318.DocumentSymbol{{
        Name:           "tiny",
        Kind:           lsp318.SymbolKindFunction,
        Range:          lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
        SelectionRange: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
    }}), nil
}
```

Register it with a `*symbols.Manager`:

```go
manager, err := symbols.NewManager(provider, symbols.Options{
    Label:            new("tiny"),
    WorkDoneProgress: new(true),
    WorkspaceSymbols: true,
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

`Options.Label` and `Options.WorkDoneProgress` become the advertised
`documentSymbolProvider` options. `Options.WorkspaceSymbols` also registers
`workspace/symbol` and advertises `workspaceSymbolProvider`; when enabled the
provider must also implement `symbols.WorkspaceProvider`, otherwise
`NewManager` returns `symbols.ErrInvalidWorkspaceProvider`.

### Document symbol hierarchy

`textDocument/documentSymbol` honours the client's
`textDocument.documentSymbol.hierarchicalDocumentSymbolSupport` capability:

- With hierarchical support, provider `[]DocumentSymbol` results stay
  hierarchical.
- Without hierarchical support, the manager flattens the hierarchy into
  `SymbolInformation` entries using the document URI, each symbol's `range`,
  the immediate parent's name for `containerName`, and the same kind and tags.
- A provider that returns flat `SymbolInformation` values keeps that shape.
- An unsupported or empty result union returns `symbols.ErrInvalidResult`.

Validation walks the whole hierarchy. Each symbol's `range` and
`selectionRange` must be valid in the document snapshot, each
`selectionRange` must sit inside its `range`, and every child's `range` must sit
inside its parent's `range`. Every `SymbolKind` and `SymbolTag` must be a valid
generated enum value. Failures return `*symbols.ValidationError` wrapping
`symbols.ErrInvalidSymbol`, `symbols.ErrInvalidEnum` or
`symbols.ErrInvalidResult`; through the server they become internal errors.

### Workspace symbols

A `WorkspaceProvider` implements:

```go
type WorkspaceProvider interface {
    WorkspaceSymbols(ctx context.Context, snapshots []*document.Snapshot, params lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error)
}
```

It receives the session's open document snapshots in normalized URI order and
returns either `[]SymbolInformation` or `[]WorkspaceSymbol`. For
`WorkspaceSymbol` results:

- When the client advertises `workspace.symbol.resolveSupport`, `WorkspaceSymbol`
  values are returned unchanged, including `LocationUriOnly` locations and
  `data`.
- Without that capability, symbols with full `Location` values are downgraded
  to `SymbolInformation`. A `LocationUriOnly` location cannot be downgraded and
  returns a validation error.

Workspace symbol kinds, tags, URIs and full locations are validated against open
snapshots when available and syntactically otherwise. The manager accessors
`manager.DocumentSymbolOptions()` and `manager.WorkspaceSymbolOptions()` return
independent copies for inspection.

## Error and registration model

Both packages share the provider-registration error shape:

- `navigation.ErrInvalidProvider`, `navigation.ErrInvalidServer`,
  `navigation.ErrInvalidSession`, `navigation.ErrDocumentNotOpen`,
  `navigation.ErrInvalidNavigation`, `navigation.ErrInvalidLocation` and
  `navigation.ErrInvalidResult`.
- `symbols.ErrInvalidProvider`, `symbols.ErrInvalidWorkspaceProvider`,
  `symbols.ErrInvalidServer`, `symbols.ErrInvalidSession`,
  `symbols.ErrDocumentNotOpen`, `symbols.ErrInvalidSymbolResult`,
  `symbols.ErrInvalidSymbol`, `symbols.ErrInvalidEnum` and
  `symbols.ErrInvalidResult`.
- `navigation.RegistrationError` and `symbols.RegistrationError` name the
  feature and failed LSP method and wrap the server error. Duplicate methods
  wrap `server.ErrDuplicateMethod`; unsupported capabilities wrap
  `server.ErrCapabilityUnsupported`.

Registering a feature provider and a raw handler for the same method is a
duplicate registration and is refused. Registering the same provider twice is
never silently idempotent.

## Common pitfalls

- Do not set both `Result.Locations` and `Result.Links`; choose one shape and
  let the manager downgrade links for clients without link support.
- Honor `params.Context.IncludeDeclaration` in a references provider; the
  manager preserves the request flag rather than filtering results itself.
- Validate nested symbol ranges before returning them; a child outside its
  parent or a selection range outside its symbol range is rejected.
- Use generated `lsp318.SymbolKind` and `lsp318.SymbolTag` constants instead of
  raw numbers so enum validity and wire serialization stay aligned.
- `LocationUriOnly` workspace symbols require the client's
  `workspace.symbol.resolveSupport`; provide full locations for other clients.

## See also

- [Diagnostics](diagnostics.md) covers the provider, validation and
  registration-error patterns shared by feature packages.
- [Completion and hover](completion-hover.md) covers completion and hover
  shaping, including explicit JSON null results.
- [Building a server](../building-a-server.md) covers sessions, typed
  registration, derived capabilities and the client proxy.
- [Documents, positions and edits](../positions-and-edits.md) describes the
  immutable snapshots passed to providers.
