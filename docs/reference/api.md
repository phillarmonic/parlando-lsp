---
description: Public packages, central types and worked examples for the Parlando Go module.
---

# Public API reference

Parlando is the Go module `github.com/phillarmonic/parlando-lsp`, targeting Go
1.27.5 and using Jsonetto v0.2.0 as its only runtime dependency. The public
library packages are `jsonrpc`, `transport`, `protocol`,
`protocol/lsp317`, `protocol/lsp318`, `document`, `workspace`, `server` and
the eight `feature/*` packages. `internal/*`, `cmd/*`, `tools/*`,
`examples/*` and `testdata/*` are outside the public API. The committed
declarations live under `testdata/api/` and are checked by `xdrun api-check`;
see the [Architecture](../architecture.md) page for the dependency boundaries.

Handlers, feature providers and the client proxy use `protocol/lsp318` types.
LSP 3.18 is a wire-level superset of 3.17, so 3.17 messages decode into the
`lsp318` shape. `protocol/lsp317` is the conformance oracle used by generated
tests, not the handler-facing package.

## `jsonrpc`

JSON-RPC 2.0 messages, error codes, Content-Length framing and request
correlation. It imports only the standard library and Jsonetto.

| Declaration | Purpose |
| --- | --- |
| `Message`, `MessageKind`, `EncodeMessage`, `DecodeMessage` | Request, notification and response envelope with deterministic encoding and duplicate-member validation |
| `Request`, `Notification`, `Response`, `NewRequest`, `NewNotification`, `NewResponse`, `NewErrorResponse` | Constructors for the three message kinds |
| `ID`, `StringID`, `IntegerID`, `NumberID`, `ParseID`, `NullID` | Request ids that preserve string or numeric lexemes |
| `Error`, `ErrorCode`, `NewError` | JSON-RPC error object with integer code, non-empty message and optional raw JSON data |
| `FrameReader`, `FrameWriter`, `NewFrameReader`, `NewFrameWriter`, `FrameError`, `DefaultMaxFrameBytes` | Content-Length framer with a 64 MiB default body limit and typed framing errors |
| `Conn`, `ConnOptions`, `Handler`, `HandlerFunc` | Bidirectional connection with a read loop, serialized writer, outbound request ids and pending-call correlation |

The package defines the JSON-RPC and LSP error code constants listed in
[Errors and failure modes](errors.md).

```go
import (
	"encoding/json/jsontext"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
)

msg := jsonrpc.NewRequest(
	jsonrpc.IntegerID(1),
	"initialize",
	jsontext.Value(`{"capabilities":{}}`),
)
body, err := jsonrpc.EncodeMessage(msg)
if err != nil {
	return err
}

// Wrap any stream in a framed connection.
conn, err := jsonrpc.NewConn(jsonrpc.ConnOptions{
	Stream:  stream,
	Handler: jsonrpc.HandlerFunc(handleMessage),
})
if err != nil {
	return err
}
defer conn.Close()
```

`Conn.Call` sends a server-to-client request and returns the raw JSON result;
cancelling its context sends `$/cancelRequest` and an error response is
returned as `*jsonrpc.Error`. Closing a connection fails every pending call
with `*jsonrpc.ConnectionClosedError`, which matches `jsonrpc.ErrConnClosed`.

## `transport`

Stdio and TCP byte streams with no protocol or framing types.

| Declaration | Purpose |
| --- | --- |
| `Conn` | `io.Reader`, `io.Writer`, `Close`, `CloseWrite` and `CloseRead` |
| `StdioConn`, `NewStdioConn` | Wraps injected reader and writer streams; the example's `main` injects `os.Stdin` and `os.Stdout` |
| `TCPConn`, `NewTCPConn`, `DialTCP` | Wraps or dials one TCP connection with tracked half-close behaviour |
| `TCPListener`, `NewTCPListener`, `ListenTCP` | Accepts connections until closed and tracks active `Serve` sessions |

```go
conn := transport.NewStdioConn(os.Stdin, os.Stdout)
if err := srv.Serve(ctx, conn); err != nil {
	return err
}
```

`TCPListener.Serve(ctx, handle)` accepts connections concurrently and passes
each to its handler with a derived context. Closing the listener stops
accepting; cancelling `ctx` cancels active sessions. Closing a connection
fails pending operations with `transport.ErrClosed`, and a stream that cannot
close one direction reports `transport.ErrHalfCloseUnsupported`.

## `protocol`

The version-neutral runtime shared by the generated protocol packages:
versions and profiles, `Nullable`, raw JSON values, or-type matching helpers and
typed method descriptors.

### Versions, profiles and nullability

- `Version` (`V317`, `V318`), `ParseVersion`.
- `Profile` (`Profile317`, `Profile318`, `ProfileCompatible`), `ParseProfile`,
  and `ErrUnknownProfile`. An empty profile in `server.Options` defaults to
  `ProfileCompatible`; see [Protocol versions and profiles](protocol-versions.md).
- `Nullable[T]` with `NullableAbsent`, `NullableNull` and `NullableValue`
  states. `Some(value)` holds a value, `NullOf[T]()` holds explicit JSON `null`,
  and the zero value is an absent member that `omitzero` fields omit. `Get`,
  `IsAbsent`, `IsNull`, `State` inspect it.
- `ProfileError` reports a value with no representation in the active profile.
  It names the profile, containing type, field, offending value type and
  reason. Profile encoders never mutate handler values.

```go
profile, err := protocol.ParseProfile("compatible")
if err != nil {
	return err
}
result := protocol.Some("hover text")
if value, ok := result.Get(); ok {
	fmt.Println(value) // hover text
}
empty := protocol.NullOf[int32]() // explicit JSON null
```

### Raw JSON and or-types

`RawValue` wraps one valid JSON value and preserves its exact bytes, including
member order and number lexemes. `ParseRawValue` validates raw bytes;
`Bytes`, `Clone`, `IsNull` and `Kind` inspect the value. `RawObject` is an
ordered JSON object whose member values remain raw (`Get`, `Set`, `Delete`,
`Keys`, `Len`, `Clone`), and `RawArray` is a slice of `RawValue` preserving
element order. Invalid raw input matches `protocol.ErrInvalidRawValue`.

`ResolveVariant(value, typeName, members, matchers...)` picks the unique best
or-type member and returns a `*protocol.VariantError` when no member matches,
two members tie, a member fails to decode, or an unsupported Go value is
encoded. Helper matchers include `MatchAny`, `MatchNull`, `MatchBool`,
`MatchString`, `MatchDecimal`, `MatchInteger`, `MatchUinteger`,
`MatchStringLiteral`, `MatchEnum`, `MatchArray`, `MatchTuple`, `MatchMap`,
`MatchOr`, `MatchObject` and `Best`, with scores `NoMatch`, `KindMatch` and
`ExactMatch`.

### Method descriptors

`Request[P, R]` and `Notification[P]` are immutable typed descriptors carrying
`MethodMeta`: method name, direction, server and client capability paths,
registration options and partial/error data types. Generated packages declare
one descriptor variable per LSP method. `Request.Method()`,
`ServerCapability()`, `ClientCapability()`, `Direction()`,
`RuntimeOwned()`, `ParamsType()`, `ResultType()` and sibling methods inspect a
descriptor without reflection in application code.

## Generated protocol packages

`protocol/lsp317` and `protocol/lsp318` are produced by `parlando-gen` from
the vendored metaModels under `internal/metamodel/data/`. Never hand-edit
them; run `go run ./cmd/parlando-gen` after changing the generator or a
metaModel and verify with `xdrun gen-check` and `xdrun metacheck`.

Each package exposes:

- `Version` (`"3.17"` or `"3.18"`).
- Structures, enumerations, aliases and or-types with constructors such as
  `NewProgressTokenFromString`, `NewHoverContentsFromMarkupContent` and
  `NewDocumentFilterFromTextDocumentFilter`.
- Request and notification descriptor variables such as
  `lsp318.TextDocumentHover`, `lsp318.Initialize` and
  `lsp318.WorkspaceExecuteCommand` (generated names drop the slash and
  capitalize components).
- Generated sample tests and strict 3.17 oracle tests. `lsp318` additionally
  exports `ProfileMarshalers(profile, caps)` and
  `ProfileMethodAllowed(profile, caps, method)` for profile encoding.

```go
import (
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

hover := lsp318.Hover{
	Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
		Kind:  lsp318.MarkupKindMarkdown,
		Value: "`name` is a binding.",
	}),
}
result := protocol.Some(hover)
```

## `document`

URIs, line indexes, immutable snapshots, position encodings, range validation,
the open-document store and text-edit application. It imports only the
standard library, `protocol` and `protocol/lsp318`.

| Declaration | Purpose |
| --- | --- |
| `URI`, `ParseURI`, `URIError`, `ErrInvalidURI` | Validated, normalized document URIs; `Scheme`, `IsFile`, `Path`, `Query`, `Fragment`, `Equal`, `String`, `Valid` |
| `LineIndex`, `NewLineIndex` | LF, CRLF and lone CR line start/content-end byte offsets; `LineCount`, `LineStart`, `LineEnd`, `LineOffsets`, `ByteOffsetLine` |
| `Snapshot`, `NewSnapshot` | Immutable URI, version, text, line index and position-encoding conversions; `PositionAt`, `OffsetAt`, `OffsetAtClamped`, `PositionAtRuneOffset`, `RuneOffsetAt`, `ValidateRange`, `ValidateRangeClamped`, `RangeOffsets`, `RangeOffsetsClamped`, `NormalizeRange`, `ContainsRange`, `ComparePositions` |
| `Store`, `NewStore`, `StoreOptions`, `OpenDocument` | Concurrency-safe open-document set with `DidOpen`, `DidChange`, `DidClose`, `DidSave`, `WillSave`, `WillSaveWaitUntil`, `Snapshot`, `Document`, `Snapshots`, `Encoding` |
| `ApplyTextEdits`, `FormattingEdits`, `RenameEdits`, `ValidateSnippetEdits`, `ApplySnippetEdits`, `OffsetTextEdit` | LSP text-edit validation and application, formatting offset conversion, rename validation and non-expanding snippet checks |
| `URIError`, `PositionError`, `RangeError`, `ChangeError`, `EditError` and sentinels | Typed failures with `errors.Is`/`errors.As` support; see [Errors and failure modes](errors.md) |

```go
uri, err := document.ParseURI("file:///workspace/main.tiny")
if err != nil {
	return err
}
snap, err := document.NewSnapshot(uri, 1, "let name = \"value\"\n", lsp318.PositionEncodingKindUTF16)
if err != nil {
	return err
}
pos, err := snap.PositionAt(4)
if err != nil {
	return err
}
text, err := document.ApplyTextEdits(snap, []lsp318.TextEdit{{
	Range: lsp318.Range{
		Start: lsp318.Position{Line: 0, Character: 8},
		End:   lsp318.Position{Line: 0, Character: 12},
	},
	NewText: "answer",
}})
```

The full guide on [Documents, positions and edits](../guides/positions-and-edits.md)
covers encodings, clamping, synchronization semantics, rollback on invalid
changes and workspace edit application.

## `workspace`

Workspace folders, cached configuration, file loading and overlays, immutable
`WorkspaceEdit` values and atomic in-memory application.

| Declaration | Purpose |
| --- | --- |
| `Workspace`, `NewWorkspace` | Tracks workspace folders from initialize parameters and folder change events; `Initialize`, `DidChangeWorkspaceFolders`, `Folders`, `SupportsWorkspaceFolders` |
| `Configuration`, `ConfigurationOptions`, `ConfigurationSource`, `NewConfiguration` | Caches configuration sections requested through `workspace/configuration`; `Get`, `Cached`, `Refresh`, `DidChangeConfiguration`, `SetClientCapabilities`, `SetSupported`, `Supported` |
| `FileLoader`, `OSLoader`, `OSLoaderOptions`, `NewOSLoader` | Root-confined file loading with percent-decoded file URIs; failures carry `FileError` |
| `Overlay`, `OverlayOptions`, `DocumentSource`, `NewOverlay` | Reads an open snapshot when present, otherwise loads through a `FileLoader`; `Read`, `Encoding` |
| `Edit`, `EditBuilder`, `NewEditBuilder`, `EditFromWorkspaceEdit`, `EmptyEdit` | Immutable `WorkspaceEdit` with ordered `changes`/`documentChanges`, annotations and optional 3.18 metadata; `Build`, `Encode`, `EncodeApplyParams`, `ApplyParams`, accessors |
| `State`, `StateOptions`, `NewState` | In-memory open documents, virtual files and folders; `DidOpen`, `DidClose`, `Snapshot`, `Document`, `SetFile`, `File`, `Read` |
| `ApplyEdit`, `ApplyEditContext`, `DryRunEdit`, `DryRunEditContext`, `ApplyResult`, `AppliedOperation`, `UsedAnnotation` | Atomic application and dry run over overlays; returns structured operations, used annotations and confirmation requirement |

```go
builder := workspace.NewEditBuilder()
version := int32(1)
if err := builder.AddAnnotatedTextEdit("file:///workspace/main.tiny", &version, lsp318.AnnotatedTextEdit{
	Range:        editRange,
	NewText:      "newName",
	AnnotationID: "rename",
}); err != nil {
	return err
}
if err := builder.AddAnnotation("rename", lsp318.ChangeAnnotation{
	Label:             "Rename symbol",
	NeedsConfirmation: new(true),
}); err != nil {
	return err
}
edit, err := builder.Build()
if err != nil {
	return err
}
```

`Edit.Encode(profile, caps)` and `Edit.EncodeApplyParams(profile, caps, label)`
use Jsonetto and the generated profile marshalers; a value with no profile
representation returns a `*protocol.ProfileError`. `ApplyEdit` never writes to
disk, applies `documentChanges` in order when present, checks document versions
and rolls back every operation if any one fails.

## `server`

The LSP runtime: server options and immutable registration, per-connection
sessions, derived capabilities, middleware, cancellation, timeouts, progress,
typed client requests and dispatch.

| Declaration | Purpose |
| --- | --- |
| `Options`, `Server`, `New` | Required `Name`, default `Version` from `internal/version`, default `ProfileCompatible`, protocol versions, logger, timeouts, middleware, optional `processId` watching |
| `Server.HandleRequest`, `HandleNotification`, `HandleRawRequest`, `HandleRawNotification`, `HandleCommand` | Typed descriptor registration with optional generated capability options; raw methods; typed `workspace/executeCommand` commands |
| `Server.Serve`, `ErrInvalidConnection` | Serves one transport stream or `*jsonrpc.Conn`; returns nil after `exit` following `shutdown`, or `ErrExitWithoutShutdown` |
| `Session` | `ID`, `Encoding`, `Snapshot`, `Snapshots`, `Document`, `ClientCapabilities`, `Client`, `StartWorkDoneProgress`, `StartPartialResultProgress` |
| `Middleware`, `Next` | Ordered wrapping of request and notification handlers with access to session, method and raw params |
| `RequestError` | Handler error exposing a deliberate JSON-RPC code and user-facing message while wrapping a cause for logs |
| `WorkDoneProgress`, `PartialResultProgress` | Ordered begin/report/end progress streams; `End`, `Report`, `Supported`, `Token` |
| `Client`, `ClientError` | Typed server-to-client `Call` and `Notify`; `Configuration` implements `workspace.ConfigurationSource` |

```go
srv, err := server.New(server.Options{
	Name:    "tiny-lsp",
	Version: "0.1.0",
	Timeout: 5 * time.Second,
})
if err != nil {
	return err
}
err = srv.HandleRequest(
	lsp318.TextDocumentHover,
	func(ctx context.Context, session *server.Session, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		if _, ok := session.Snapshot(params.TextDocument.URI); !ok {
			return protocol.NullOf[lsp318.Hover](), nil
		}
		return protocol.NullOf[lsp318.Hover](), nil
	},
)
if err != nil {
	return err
}
```

Typed registration infers `P` and `R` from the descriptor and handler, rejects
duplicate or runtime-owned methods, and derives the capability from the
descriptor. Passing a generated capability options value refines it.
`server.ErrCapabilityUnsupported` reports a method whose capability the active
profile cannot express. The [Building a server](../guides/building-a-server.md)
guide covers lifecycle negotiation, middleware, cancellation, timeouts,
progress, commands and client calls in depth.

## `feature/*`

Each feature package owns a provider contract, constructs capability options,
registers the methods the provider implements through `server`, and validates
every result against the immutable snapshot before encoding. All eight
packages expose `Feature`, `NewManager`, `Manager.Register` and a shared
`RegistrationError` naming the feature and method and wrapping the server
error. Validation failures carry a package-specific typed error or
`ValidationError` matching the package's sentinel with `errors.Is`.

| Package | Provider contracts | Methods | Guide |
| --- | --- | --- | --- |
| `feature/diagnostics` | `Provider`, `Resolver`, plus `NewPublisher` | `textDocument/diagnostic`, `workspace/diagnostic`, push publishing through `textDocument/publishDiagnostics` and refresh | [Diagnostics](../guides/features/diagnostics.md) |
| `feature/completion` | `Provider`, optional `Resolver` | `textDocument/completion`, optional `completionItem/resolve`, with item defaults and edit validation | [Completion and hover](../guides/features/completion-hover.md) |
| `feature/hover` | `Provider`, `PreferredMarkupKind`, `MarkupContent` | `textDocument/hover`, client-aware Markdown or plaintext shaping | [Completion and hover](../guides/features/completion-hover.md) |
| `feature/navigation` | `DefinitionProvider`, `DeclarationProvider`, `TypeDefinitionProvider`, `ImplementationProvider`, `ReferencesProvider` | The supported navigation methods; locations or location links | [Navigation and symbols](../guides/features/navigation-symbols.md) |
| `feature/symbols` | `Provider`, optional `WorkspaceProvider` | `textDocument/documentSymbol`, optional `workspace/symbol` | [Navigation and symbols](../guides/features/navigation-symbols.md) |
| `feature/formatting` | `Provider`, optional `RangeProvider`, `OnTypeProvider` | `textDocument/formatting`, optional `textDocument/rangeFormatting` and `textDocument/onTypeFormatting` | [Editing](../guides/features/editing.md) |
| `feature/rename` | `Provider`, optional `PrepareProvider` | `textDocument/rename`, optional `textDocument/prepareRename` | [Editing](../guides/features/editing.md) |
| `feature/codeaction` | `Provider`, optional `Resolver` | `textDocument/codeAction`, optional `codeAction/resolve` | [Editing](../guides/features/editing.md) |

```go
manager, err := diagnostics.NewManager(provider, diagnostics.Options{
	Identifier: new("tiny"),
})
if err != nil {
	return err
}
if err := manager.Register(srv); err != nil {
	return err
}
```

The eight managers are wired together in the runnable
[`tiny-lsp` example](../reference/example-server.md).

## API snapshots and verification

`tools/apisnap` records sorted exported declarations under `testdata/api/`.
The protocol packages share `protocol.txt`; every other public package has
one snapshot file. A public API change updates the snapshot in the same commit
and explains the change in the commit message. Verify locally with:

```sh
go run ./tools/apisnap -check
xdrun api-check
```
