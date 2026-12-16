---
description: LSP 3.17 and 3.18 profiles, profile encoding, every downgrade rule and the reviewed compatible-profile gating table.
---

# Protocol versions and profiles

Parlando supports LSP 3.17 and 3.18 from the vendored metaModels under
`internal/metamodel/data/`. Handlers, feature providers and the client proxy
use only `protocol/lsp318` types. LSP 3.18 is a wire-level superset of 3.17, so
3.17 messages decode into the `lsp318` shape. `protocol/lsp317` is the
conformance oracle used by tests, never the handler-facing package.

## Profiles

The three `protocol.Profile` constants are:

| Profile | Constant | Wire output | Registration and dispatch |
| --- | --- | --- | --- |
| LSP 3.17 | `Profile317` | Emits only 3.17-defined properties, capabilities and methods. | 3.18-only methods are rejected at registration with `server.ErrCapabilityUnsupported`. |
| LSP 3.18 | `Profile318` | Emits 3.18-defined properties without per-field gating. | Every registered 3.18 method is available. |
| Compatible (default) | `ProfileCompatible` | Emits 3.17 output plus each 3.18 addition whose governing client capability the client advertised in `initialize`. A 3.18 addition with no governing client capability is ungated and is never emitted in compatible mode. | A gated 3.18 method answers `MethodNotFound` (`-32601`) until the client advertises its governing capability. |

A client trimmed to 3.17 cannot advertise a 3.18 client capability, so
compatible output to it is valid 3.17. An application targeting only one
revision selects that exact profile; a server that must pass both
`lspdev --spec 3.17` and `--spec 3.18` uses the compatible profile. Every
profile advertises a capability only when the corresponding handler exists.

For server authors, the capability differences that matter most are:

- 3.18 adds `workspace.textDocumentContent` (the document content request and
  refresh), `workspace.workspaceEdit.metadataSupport`,
  `workspace.workspaceEdit.snippetEditSupport`,
  `textDocument.diagnostic.markupMessageSupport`, `textDocument.filters` and
  relative pattern filters, and null `activeParameter` in signature help.
- Completion list `applyKind`, code action tags and documentation, diagnostic
  code descriptions/data/related information/tags, and code lens resolve
  support are gated on their client capabilities.
- `Command.tooltip` and the widened diagnostic partial-result union have no
  governing client capability, so compatible mode omits or rejects them while
  `Profile318` emits them.
- Position encodings are negotiated independently of the protocol profile; see
  [Documents, positions and edits](../guides/positions-and-edits.md).

## Profile encoding

`parlando-gen` structurally diffs the two vendored metaModels rather than
trusting `since` annotations. Pure literal-to-structure extractions with the
same wire shape produce no delta entry. The derived delta table drives
`protocol/lsp318/profile_gen.go`:

- `lsp318.ProfileMarshalers(profile, caps)` returns a `*json.Marshalers` value
  to pass to `encoding/json/v2` through `json.WithMarshalers`. It returns nil
  for `Profile318`. For `Profile317` all 3.18-only additions are downgraded or
  rejected; for `ProfileCompatible` a gated addition is kept only when its
  client capability is present in the supplied `*lsp318.ClientCapabilities`.
- `lsp318.ProfileMethodAllowed(profile, caps, method)` applies the same gating
  to the two methods added in 3.18. Methods that existed in 3.17 are always
  allowed.

Profile marshalers never mutate handler values. They copy the value or encode
a transformed copy, so a handler can safely reuse its result object.

## Downgrade rules

Under `Profile317`, and under `ProfileCompatible` when the governing client
capability is not advertised (or when the addition is ungated):

- **3.18-only optional properties are omitted.** This covers every
  `property:` row in the table below, including properties added inside
  structures that replaced 3.17 structural literals.
- **`Diagnostic.message` MarkupContent is downgraded to its `value` text.**
  When the message holds `MarkupContent`, the emitted JSON is the plain string
  from `MarkupContent.value`. The governing capability is
  `textDocument.diagnostic.markupMessageSupport`.
- **A `null` `activeParameter` is omitted.** For both `SignatureHelp` and
  `SignatureInformation`, an explicit `null` `activeParameter` is emitted as
  an absent property. Non-null indexes are unchanged. The governing capability
  is `textDocument.signatureHelp.signatureInformation.noActiveParameterSupport`.
- **Values with no 3.17 representation fail with `*protocol.ProfileError`.**
  `SnippetTextEdit` in `TextDocumentEdit.edits` and `RelativePattern` in the
  document/notebook filter `pattern` fields are never silently converted or
  dropped. The error is wrapped by `encoding/json/v2` and names the profile,
  containing type, field and offending value type:
  - `TextDocumentEdit.edits` / `SnippetTextEdit`, governed by
    `workspace.workspaceEdit.snippetEditSupport`;
  - `TextDocumentFilterLanguage.pattern`, `TextDocumentFilterScheme.pattern`,
    `TextDocumentFilterPattern.pattern`,
    `NotebookDocumentFilterNotebookType.pattern`,
    `NotebookDocumentFilterScheme.pattern` and
    `NotebookDocumentFilterPattern.pattern` / `RelativePattern`, governed by
    `textDocument.filters.relativePatternSupport`.
- **The widened diagnostic partial-result union fails without a 3.17 form.**
  `DocumentDiagnosticReportProgress` may hold `DocumentDiagnosticReport` only
  when emitted at 3.18; under `Profile317` and `ProfileCompatible` that arm
  returns `*protocol.ProfileError` (field `partialResult`), while its
  `DocumentDiagnosticReportPartialResult` arm still encodes as 3.17. This entry
  is ungated.

## Reviewed gating table

The reviewed gating decisions live in `internal/gen/gating.go`
(`reviewedGating`). Generation fails if a derived delta entry has no reviewed
decision, if a decision is stale, if a reviewed client capability path does
not resolve in `ClientCapabilities`, or if a method row disagrees with its
descriptor's `clientCapability`. Empty cells below are ungated.

| Delta entry | Compatibility condition |
| --- | --- |
| `property:ApplyWorkspaceEditParams.metadata` | `workspace.workspaceEdit.metadataSupport` |
| `property:ClientSignatureInformationOptions.noActiveParameterSupport` | `textDocument.signatureHelp.signatureInformation.noActiveParameterSupport` |
| `property:CodeAction.tags` | `textDocument.codeAction.tagSupport` |
| `property:CodeActionClientCapabilities.documentationSupport` | `textDocument.codeAction.documentationSupport` |
| `property:CodeActionClientCapabilities.tagSupport` | `textDocument.codeAction.tagSupport` |
| `property:CodeActionOptions.documentation` | `textDocument.codeAction.documentationSupport` |
| `property:CodeActionRegistrationOptions.documentation` | `textDocument.codeAction.documentationSupport` |
| `property:CodeLensClientCapabilities.resolveSupport` | `textDocument.codeLens.resolveSupport` |
| `property:Command.tooltip` | *(ungated)* |
| `property:CompletionList.applyKind` | `textDocument.completion.completionList.applyKindSupport` |
| `property:CompletionListCapabilities.applyKindSupport` | `textDocument.completion.completionList.applyKindSupport` |
| `property:DiagnosticClientCapabilities.codeDescriptionSupport` | `textDocument.diagnostic.codeDescriptionSupport` |
| `property:DiagnosticClientCapabilities.dataSupport` | `textDocument.diagnostic.dataSupport` |
| `property:DiagnosticClientCapabilities.markupMessageSupport` | `textDocument.diagnostic.markupMessageSupport` |
| `property:DiagnosticClientCapabilities.relatedInformation` | `textDocument.diagnostic.relatedInformation` |
| `property:DiagnosticClientCapabilities.tagSupport` | `textDocument.diagnostic.tagSupport` |
| `property:InlayHintParams.partialResultToken` | `textDocument.inlayHint` |
| `property:InlineCompletionParams.partialResultToken` | `textDocument.inlineCompletion` |
| `property:InlineValueParams.partialResultToken` | `textDocument.inlineValue` |
| `property:TextDocumentClientCapabilities.filters` | `textDocument.filters` |
| `property:WorkspaceClientCapabilities.textDocumentContent` | `workspace.textDocumentContent` |
| `property:WorkspaceEditClientCapabilities.metadataSupport` | `workspace.workspaceEdit.metadataSupport` |
| `property:WorkspaceEditClientCapabilities.snippetEditSupport` | `workspace.workspaceEdit.snippetEditSupport` |
| `property:WorkspaceOptions.textDocumentContent` | `workspace.textDocumentContent` |
| `union-arm:Diagnostic.message.MarkupContent` | `textDocument.diagnostic.markupMessageSupport` |
| `union-arm:DocumentDiagnosticReportProgress.DocumentDiagnosticReport` | *(ungated)* |
| `union-arm:NotebookDocumentFilterNotebookType.pattern.RelativePattern` | `textDocument.filters.relativePatternSupport` |
| `union-arm:NotebookDocumentFilterPattern.pattern.RelativePattern` | `textDocument.filters.relativePatternSupport` |
| `union-arm:NotebookDocumentFilterScheme.pattern.RelativePattern` | `textDocument.filters.relativePatternSupport` |
| `union-arm:SignatureHelp.activeParameter.null` | `textDocument.signatureHelp.signatureInformation.noActiveParameterSupport` |
| `union-arm:SignatureInformation.activeParameter.null` | `textDocument.signatureHelp.signatureInformation.noActiveParameterSupport` |
| `union-arm:TextDocumentEdit.edits.SnippetTextEdit` | `workspace.workspaceEdit.snippetEditSupport` |
| `union-arm:TextDocumentFilterLanguage.pattern.RelativePattern` | `textDocument.filters.relativePatternSupport` |
| `union-arm:TextDocumentFilterPattern.pattern.RelativePattern` | `textDocument.filters.relativePatternSupport` |
| `union-arm:TextDocumentFilterScheme.pattern.RelativePattern` | `textDocument.filters.relativePatternSupport` |
| `method:workspace/textDocumentContent` | `workspace.textDocumentContent` |
| `method:workspace/textDocumentContent/refresh` | `workspace.textDocumentContent` |

`workspace/textDocumentContent/refresh` has no `clientCapability` in the 3.18
metaModel; the reviewed table places it under the
`workspace.textDocumentContent` feature capability. Every other method row
matches its descriptor's `clientCapability` path.

## Conformance tests

The generated `protocol/lsp318/protocol_test.go` contains
`TestProfile317DeltaOracle`, which encodes a value for every delta entry under
`Profile317`, checks strict decode into the matching `lsp317` type, and
checks gating under `ProfileCompatible` with and without each capability.
`TestProfile317MethodSamplesOracle` runs the generated sample table for every
3.17 method's params and results through the same 3.18 encoder and strict
`lsp317` decoder. Error-shape rules assert `*protocol.ProfileError` and that
handler values are unchanged.
