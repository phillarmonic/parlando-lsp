---
description: Completion and hover feature packages for Parlando, covering provider contracts, capability options, item defaults, text-edit validation, client-aware markup formats and null results.
---

# Completion and hover

`feature/completion` and `feature/hover` provide provider contracts and
validation on top of the generated `lsp318` types. Completion registers
`textDocument/completion` and optionally `completionItem/resolve`; hover
registers `textDocument/hover` and shapes markup content for the client's
advertised content formats.

Both packages follow the diagnostics provider model: a provider receives an
immutable `*document.Snapshot`, returns generated `lsp318` values, and its
results are validated against that snapshot before the server encodes them.
The server's profile encoder still applies protocol-version shaping, such as
omitting 3.18-only fields for a 3.17 or compatible session.

## Completion

A completion provider implements one method:

```go
type Provider interface {
    Complete(ctx context.Context, snapshot *document.Snapshot, params lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error)
}
```

Return either the array variant with
`lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem` or the list
variant with `lsp318.NewTextDocumentCompletionResultFromCompletionList`.

```go
type tinyCompletionProvider struct{}

func (tinyCompletionProvider) Complete(ctx context.Context, snapshot *document.Snapshot, params lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
    if err := ctx.Err(); err != nil {
        return lsp318.TextDocumentCompletionResult{}, err
    }
    return lsp318.NewTextDocumentCompletionResultFromCompletionList(lsp318.CompletionList{
        IsIncomplete: false,
        Items: []lsp318.CompletionItem{{
            Label:  "tiny",
            Kind:   new(lsp318.CompletionItemKindKeyword),
            Detail: new("tiny fixture keyword"),
        }},
    }), nil
}
```

Register the provider with a `*completion.Manager`:

```go
manager, err := completion.NewManager(provider, completion.Options{
    TriggerCharacters:   []string{"."},
    AllCommitCharacters: []string{" "},
    ResolveProvider:     true,
    WorkDoneProgress:    new(true),
    ItemDefaults: &lsp318.CompletionItemDefaults{
        InsertTextFormat: new(lsp318.InsertTextFormatPlainText),
    },
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

### Capabilities and resolve

`Options` maps directly onto the advertised `completionProvider` capability:

| Option | Effect |
| --- | --- |
| `TriggerCharacters` | Advertises `completionProvider.triggerCharacters` only when configured. |
| `AllCommitCharacters` | Advertises `completionProvider.allCommitCharacters` only when configured. |
| `ResolveProvider` | Registers `completionItem/resolve` and advertises `completionProvider.resolveProvider` only when true. |
| `WorkDoneProgress` | Advertises `completionProvider.workDoneProgress` only when configured. |
| `ItemDefaults` | Applies defaults to `CompletionList` results when the client advertises support. |

Resolve is only registered when `ResolveProvider` is true and the provider also
implements `completion.Resolver`:

```go
type Resolver interface {
    Resolve(ctx context.Context, item lsp318.CompletionItem) (lsp318.CompletionItem, error)
}
```

A client advertising `textDocument.completion.completionItem.resolveSupport`
does not make the server advertise resolve: the provider must declare it with
`ResolveProvider` and implement `Resolver`. Calling `NewManager` with
`ResolveProvider` enabled for a provider without `Resolve` returns
`completion.ErrInvalidResolver`.

`manager.CompletionOptions()` returns a copy of the computed capability options
and `manager.ItemDefaults()` returns a copy of the declared defaults. Both are
nil-safe and independent of later caller mutations.

### Result validation

Completion items are validated against the snapshot before encoding:

- `textEdit` and `itemDefaults.editRange` must be valid against the snapshot,
  must be single-line, and must contain the completion position. An
  `InsertReplaceEdit` is checked for both ranges and requires the insert range
  to be a prefix of the replace range.
- `additionalTextEdits` ranges must be valid against the snapshot.
- `kind`, `tags`, `insertTextFormat` and `insertTextMode` values must be valid
  generated enum values. The helper never fills in a zero or fabricated
  `insertTextFormat`; leaving it nil omits the field and uses the client's
  plaintext default.
- `documentation` may be a string or a `MarkupContent`; a markup kind is
  validated and shaped to the client's `documentationFormat` (Markdown when
  offered, plaintext otherwise).
- A nil `[]CompletionItem` and a nil `CompletionList.items` are encoded as
  empty arrays rather than JSON null.

Invalid results return a `*completion.ValidationError` wrapping
`completion.ErrInvalidCompletion` plus `completion.ErrInvalidEdit`,
`completion.ErrInvalidEnum` or `completion.ErrInvalidResult`. Through the
server, a provider validation failure is returned as an internal error rather
than sending invalid edits or enum values to the client.

If a client does not advertise `insertReplaceSupport`, an
`InsertReplaceEdit` is downgraded to a plain `TextEdit` using its replace range.
If a client supports `insertReplaceSupport`, the insert-replace edit is
preserved.

### Item defaults

`CompletionList.itemDefaults` is only emitted for fields the client lists in
`textDocument.completion.completionList.itemDefaults`. Configured manager
defaults apply when a provider returns a `CompletionList` without its own
defaults; provider-supplied defaults take precedence. Unsupported default
fields are omitted, and a `CompletionItemDefaults` that becomes empty is
removed. A plain array result has no place for item defaults.

## Hover

A hover provider returns a nullable generated `Hover`:

```go
type Provider interface {
    Hover(ctx context.Context, snapshot *document.Snapshot, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error)
}
```

Return `protocol.NullOf[lsp318.Hover]()` when no hover applies. The handler
returns that as an explicit JSON `null` result field, never as an omitted
result on a successful response.

```go
type tinyHoverProvider struct{}

func (tinyHoverProvider) Hover(ctx context.Context, snapshot *document.Snapshot, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
    if err := ctx.Err(); err != nil {
        return protocol.NullOf[lsp318.Hover](), err
    }
    return protocol.Some(lsp318.Hover{
        Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
            Kind:  lsp318.MarkupKindMarkdown,
            Value: "**tiny** symbol",
        }),
    }), nil
}
```

Register it with a `*hover.Manager`:

```go
manager, err := hover.NewManager(provider, hover.Options{
    WorkDoneProgress: new(true),
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

Without configured options the manager advertises `hoverProvider: true`; when
`WorkDoneProgress` is configured it advertises `HoverOptions`. A duplicate
registration returns `*hover.RegistrationError` naming `hover` and
`textDocument/hover` and wrapping `server.ErrDuplicateMethod`.

### Client content formats

Hover markup is shaped from `textDocument.hover.contentFormat`:

- Markdown is used when the client advertises `markdown`.
- Plaintext is used otherwise, including when the client omits the hover
  capability or advertises only `plaintext`.

A provider can build content with the same rule using
`hover.MarkupContent(capabilities, value)` or inspect the chosen kind with
`hover.PreferredMarkupKind(capabilities)`. When the manager shapes a result, a
`MarkupContent` gets the chosen kind. `MarkedString` values are preserved for
Markdown clients and converted to plaintext `MarkupContent` for plaintext-only
clients; a `MarkedString` array is joined as plaintext when Markdown is not
offered.

An optional hover `range` is validated against the snapshot. An empty or
unsupported `contents` variant, an invalid markup kind, or an out-of-document
range returns `*hover.ValidationError` wrapping `hover.ErrInvalidHover` and the
underlying cause; through the server this becomes an internal error.

## error and registration model

Both packages expose the same registration error shape as diagnostics:

- `completion.ErrInvalidProvider`, `completion.ErrInvalidResolver`,
  `completion.ErrInvalidServer`, `completion.ErrInvalidSession` and
  `completion.ErrDocumentNotOpen` cover manager and handler failures.
- `hover.ErrInvalidProvider`, `hover.ErrInvalidServer`,
  `hover.ErrInvalidSession`, `hover.ErrDocumentNotOpen` and
  `hover.ErrInvalidHover` cover hover failures.
- `completion.RegistrationError` and `hover.RegistrationError` name the feature
  and LSP method and wrap the server error. Duplicate methods wrap
  `server.ErrDuplicateMethod`; profile-unsupported capabilities wrap
  `server.ErrCapabilityUnsupported`.

Registering a feature provider and a raw handler for the same method is a
duplicate registration and is refused. Registering the same provider twice is
never silently idempotent.

## Common pitfalls

- Do not set `InsertTextFormat` to zero, and do not invent enum integers. Use
  generated constants such as `lsp318.InsertTextFormatPlainText` or leave the
  optional pointer nil.
- Completion text edits are single-line ranges containing the request position;
  an edit on another line or outside the snapshot is rejected even if it is a
  valid range by itself.
- Advertise only configured completion fields. In particular, resolve requires
  both `ResolveProvider: true` and a provider implementing
  `completion.Resolver`.
- Item defaults are client-negotiated; check
  `textDocument.completion.completionList.itemDefaults` support before relying
  on default edits or formats.
- Return `protocol.NullOf[lsp318.Hover]()` for no hover instead of an empty
  `Hover` value, which is rejected because `contents` is required.

## See also

- [Diagnostics](diagnostics.md) covers the provider, validation and
  registration-error patterns shared by feature packages.
- [Building a server](../building-a-server.md) covers sessions, typed
  registration, derived capabilities and the client proxy.
- [Documents, positions and edits](../positions-and-edits.md) describes the
  immutable snapshots passed to providers.
