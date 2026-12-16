---
description: Formatting, rename and code action feature packages for Parlando, covering provider contracts, capability registration, snapshot edit validation, versioned workspace edits, client field gating and command routing.
---

# Formatting, rename and code actions

`feature/formatting`, `feature/rename` and `feature/codeaction` provide
provider contracts, capability advertisement and result validation on top of
the generated `lsp318` types. Like the other feature packages, every provider
receives immutable `*document.Snapshot` values and returns generated values or
typed errors. Managers validate the answer before the server encodes it, and
the server's profile encoder still removes protocol-version fields the active
session cannot receive.

All three packages share the provider-registration error model: a
`RegistrationError` names the feature and failed LSP method and wraps the
server error, so duplicate methods wrap `server.ErrDuplicateMethod` and
unsupported profile capabilities wrap `server.ErrCapabilityUnsupported`.
Registering a feature provider and a raw handler for the same method is a
duplicate registration and is refused.

## Formatting

`feature/formatting` registers `textDocument/formatting` and optionally
`textDocument/rangeFormatting` and `textDocument/onTypeFormatting`. A provider
implements `Provider`:

```go
type Provider interface {
    Format(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)
}
```

Range formatting and on-type formatting use optional interfaces:

```go
type RangeProvider interface {
    FormatRange(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)
}

type OnTypeProvider interface {
    FormatOnType(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentOnTypeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)
}
```

A provider implementing `RangeProvider` registers `textDocument/rangeFormatting`
automatically. On-type formatting is registered only when
`Options.OnTypeFormatting` is configured with a first trigger character and the
provider implements `OnTypeProvider`; configuring it without that method
returns `formatting.ErrInvalidOnTypeProvider` and an empty first trigger
character returns `formatting.ErrInvalidOnTypeOptions`. A provider
without `Provider` returns `formatting.ErrInvalidProvider`.

```go
manager, err := formatting.NewManager(provider, formatting.Options{
    WorkDoneProgress:      new(true),
    RangeWorkDoneProgress: new(true),
    RangesSupport:         new(true),
    OnTypeFormatting: &lsp318.DocumentOnTypeFormattingOptions{
        FirstTriggerCharacter: "}",
        MoreTriggerCharacter:  []string{";"},
    },
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

Capabilities are derived from the registered handlers:

- `documentFormattingProvider` is `true` unless `WorkDoneProgress` is
  configured, in which case it advertises `DocumentFormattingOptions`.
- `documentRangeFormattingProvider` appears only when the provider implements
  `RangeProvider`, as `true` or as `DocumentRangeFormattingOptions` carrying
  `workDoneProgress` and `rangesSupport`.
- `documentOnTypeFormattingProvider` appears only when on-type formatting is
  configured, with the configured trigger characters.

`manager.FormattingOptions()`, `manager.RangeFormattingOptions()` and
`manager.OnTypeFormattingOptions()` return independent copies of the computed
capability options for inspection.

Every returned `TextEdit` list is validated against the original snapshot using
`document.ApplyTextEdits` rules: ranges must be valid in the snapshot's
negotiated encoding, ranges must not overlap, and touching ranges or multiple
inserts at one position are allowed in order. A rejected result returns a
`*formatting.ValidationError` wrapping `formatting.ErrInvalidFormatting` and
`formatting.ErrInvalidEdit` (and the underlying `document` range or overlap
error), which becomes an internal error on the wire instead of sending invalid
edits. A `NullOf` result is emitted as JSON `null`; a present empty or nil edit
slice is emitted as `[]`.

Formatting runs only when one of these requests is dispatched. Opening or
changing a document, or serving another request, never invokes the formatting
provider implicitly.

## Rename

`feature/rename` registers `textDocument/rename` and optionally
`textDocument/prepareRename`. A provider implements `Provider`, returning a
`Result` of text edits keyed by document URI:

```go
type Result struct {
    Changes map[string][]lsp318.TextEdit
}

type Provider interface {
    Rename(ctx context.Context, snapshot *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[rename.Result], error)
}

type PrepareProvider interface {
    PrepareRename(ctx context.Context, snapshot *document.Snapshot, params lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error)
}
```

`NewManager` detects whether the provider also implements `PrepareProvider`.
`textDocument/prepareRename` is registered and `renameProvider.prepareProvider`
is advertised only for providers that implement it. With no options and no
prepare support the capability is `true`; configured `WorkDoneProgress` or
prepare support advertises `RenameOptions`.

```go
manager, err := rename.NewManager(provider, rename.Options{
    WorkDoneProgress: new(true),
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

`manager.RenameOptions()` returns a copy of the computed capability options.

A provider rejects an invalid new name by returning an error wrapping
`rename.ErrInvalidNewName`, for example
`fmt.Errorf("%w: %q is not an identifier", rename.ErrInvalidNewName, params.NewName)`.
The handler surfaces it to the client as a user-facing
`server.RequestError` with JSON-RPC `RequestFailed` (-32803) and the error
message, rather than hiding it behind the generic internal-error text.

### Workspace edit shaping and validation

The manager builds the `WorkspaceEdit` with `workspace.NewEditBuilder` and
validates every edit before returning it:

- URIs are parsed and normalized; edits for the request document and other open
  documents are validated against their snapshots with `document.RenameEdits`,
  rejecting invalid ranges and overlapping edits. Edits for closed or unknown
  URIs are checked for range ordering and overlap syntactically.
- When the client advertises
  `workspace.workspaceEdit.documentChanges`, each document becomes a versioned
  `TextDocumentEdit` in `documentChanges`, carrying the current open snapshot
  version (or `null` for an unknown/closed document).
- Without that client capability the manager emits plain `changes` entries
  instead; `documentChanges` is never sent to a client that did not advertise
  support for it.
- A rejected edit returns a `*rename.ValidationError` wrapping
  `rename.ErrInvalidRename` and `rename.ErrInvalidEdit` plus the underlying
  `document` range or overlap error. A provider returning a nil result emits
  JSON `null`.

`textDocument/prepareRename` validates a provider result's `Range` or
`PrepareRenamePlaceholder.range` against the request snapshot and rejects an
unsupported union member with `rename.ErrInvalidResult`. A nil result is
emitted as JSON `null`.

## Code actions

`feature/codeaction` registers `textDocument/codeAction` and optional
`codeAction/resolve`. A provider returns a slice of generated
`TextDocumentCodeActionResult` union values, each holding a `Command` or a
`CodeAction`; a resolver adds lazily resolved fields to a `CodeAction`.

```go
type Provider interface {
    CodeActions(ctx context.Context, snapshot *document.Snapshot, params lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error)
}

type Resolver interface {
    Resolve(ctx context.Context, action lsp318.CodeAction) (lsp318.CodeAction, error)
}
```

Declare the advertised kinds and resolve support through `Options`:

```go
manager, err := codeaction.NewManager(provider, codeaction.Options{
    WorkDoneProgress: new(true),
    CodeActionKinds:  []lsp318.CodeActionKind{lsp318.CodeActionKindQuickFix, lsp318.CodeActionKindRefactor},
    ResolveProvider:  true,
})
if err != nil {
    return err
}
if err := manager.Register(srv); err != nil {
    return err
}
```

`CodeActionKinds`, `Documentation`, `WorkDoneProgress` and `ResolveProvider`
become the advertised `codeActionProvider` options;
`manager.CodeActionOptions()` returns an independent copy. Without configured
options the capability is `true`. `ResolveProvider` also registers
`codeAction/resolve`, advertises `resolveProvider` and requires the provider to
implement `Resolver`, otherwise `NewManager` returns
`codeaction.ErrInvalidResolver`.

`textDocument/codeAction` always returns a list. When the provider returns no
actions (or a nil slice), the result is an empty JSON array `[]`, never `null`.

### Client field gating and workspace edit validation

Action results are validated and shaped for the client capabilities recorded at
`initialize`:

- `disabled` is emitted only with `textDocument.codeAction.disabledSupport`.
- `isPreferred` is emitted only with
  `textDocument.codeAction.isPreferredSupport`.
- `data` is emitted only with `textDocument.codeAction.dataSupport`.
- `tags` is emitted only with `textDocument.codeAction.tagSupport`; each tag
  must be a valid generated `CodeActionTag` and is kept only when present in the
  advertised `tagSupport.valueSet`.
- `kind` and `diagnostics` are preserved; diagnostic ranges, severity and tags
  are validated. Titles and command identifiers must be non-empty.

A `WorkspaceEdit` carried by an action is validated through
`workspace.EditFromWorkspaceEdit` plus snapshot/syntactic range and overlap
checks, and the normalized edit is emitted. An invalid workspace edit returns
`*codeaction.ValidationError` wrapping `codeaction.ErrInvalidCodeAction` and
`codeaction.ErrInvalidWorkspaceEdit` (or `codeaction.ErrInvalidEdit`), which
becomes an internal error instead of an invalid edit on the wire. The same
validation and field gating applies to `codeAction/resolve` results.

A `Command` entry, or a `CodeAction` carrying a `Command`, is returned with its
command identifier and arguments unchanged. The client executes it through
`workspace/executeCommand`, which dispatches to the command handler registered
with `server.Server.HandleCommand`.

## Error and registration model

- `formatting.ErrInvalidProvider`, `formatting.ErrInvalidOnTypeProvider`,
  `formatting.ErrInvalidOnTypeOptions`, `formatting.ErrInvalidServer`,
  `formatting.ErrInvalidSession`, `formatting.ErrDocumentNotOpen`,
  `formatting.ErrInvalidFormatting` and `formatting.ErrInvalidEdit`.
- `rename.ErrInvalidProvider`, `rename.ErrInvalidServer`,
  `rename.ErrInvalidSession`, `rename.ErrDocumentNotOpen`,
  `rename.ErrInvalidRename`, `rename.ErrInvalidEdit`,
  `rename.ErrInvalidResult` and `rename.ErrInvalidNewName`.
- `codeaction.ErrInvalidProvider`, `codeaction.ErrInvalidResolver`,
  `codeaction.ErrInvalidServer`, `codeaction.ErrInvalidSession`,
  `codeaction.ErrDocumentNotOpen`, `codeaction.ErrInvalidCodeAction`,
  `codeaction.ErrInvalidWorkspaceEdit`, `codeaction.ErrInvalidEdit` and
  `codeaction.ErrInvalidResult`.
- `server.RequestError` is the handler error transport for deliberate
  user-facing JSON-RPC errors; its wrapped cause stays available to logs and
  `errors.Is`/`errors.As` without being sent to the client.

## See also

- [Diagnostics](diagnostics.md) covers the provider, validation and
  registration-error patterns shared by feature packages.
- [Completion and hover](completion-hover.md) covers capability options and
  client-aware result shaping.
- [Navigation and symbols](navigation-symbols.md) covers optional provider
  interfaces and snapshot range validation.
- [Documents, positions and edits](../positions-and-edits.md) describes
  immutable snapshots, text-edit rules and `workspace.Edit` validation.
