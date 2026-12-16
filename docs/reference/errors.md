---
description: JSON-RPC and LSP wire error codes, typed Go errors and failure modes across framing, protocol encoding, documents, workspace edits, the server runtime and feature packages.
---

# Errors and failure modes

Parlando exposes errors on two surfaces. Protocol failures that can be
answered on the wire become JSON-RPC error responses; framing failures close
the connection; and Go API calls return typed errors with sentinels so callers
can inspect causes with `errors.Is` and `errors.AsType`. This page lists the
wire codes, how the server maps handler errors, and the typed errors returned
by every public package.

## JSON-RPC and LSP wire error codes

`jsonrpc` defines the standard codes as `jsonrpc.ErrorCode` constants.
`jsonrpc.NewError(code, message, data)` builds an error object; `message` must
be non-empty and `data` is optional raw JSON. Application-defined errors use
the range below the reserved JSON-RPC and LSP codes; `ErrorCode.IsApplication`
tests membership. The constants below are declared in package `jsonrpc`.

| Constant | Code | Meaning and when Parlando emits it |
| --- | --- | --- |
| `ParseError` | `-32700` | The frame body is not valid JSON or the envelope cannot be decoded (for example an empty body or malformed JSON syntax). Responded to with a null id when a response can still be correlated. |
| `InvalidRequest` | `-32600` | The JSON is valid but the JSON-RPC shape is wrong: batch arrays, missing or non-`"2.0"` `jsonrpc`, invalid or absent id, method combined with result/error, response with both or neither result and error, or params that are not an object or array. The server also uses it for a second `initialize` and any request after `shutdown`. |
| `MethodNotFound` | `-32601` | No handler is registered for a request method, including unknown `$/` requests, or a 3.18-gated method is called under `ProfileCompatible` before the governing client capability is advertised. |
| `InvalidParams` | `-32602` | Typed parameter decoding fails, duplicate member names are rejected, a command's JSON arguments do not decode into the handler's element type, or `initialize` validation fails (negative `processId`, invalid `rootUri`, invalid workspace folder URI). |
| `InternalError` | `-32603` | A handler panicked or returned an unexpected error that is not a JSON-RPC error, `*server.RequestError` or context cancellation. The wire message is the generic `internal error`; details stay in the server log and never include a stack trace or source path. |
| `ServerNotInitialized` | `-32002` | A request other than `initialize` arrives before initialization completes, or `shutdown` arrives before initialization. |
| `RequestFailed` | `-32803` | A server command is unknown, a command handler returns an error, or a handler returns `*server.RequestError` with `Code` zero or `-32803`. Also used by feature code such as an invalid rename name. |
| `ServerCancelled` | `-32802` | Reserved LSP code defined by the package for server-side cancellation responses. |
| `ContentModified` | `-32801` | Reserved LSP code defined by the package for content changes that invalidate a request. |
| `RequestCancelled` | `-32800` | A handler returns `context.Canceled` (`request cancelled`), exceeds its server or per-method timeout (`request timed out`), or is cancelled by `$/cancelRequest` and returns a cancellation-related error without a more specific JSON-RPC error. |
| `ApplicationErrorMin` to `ApplicationErrorMax` | `-33999` to `-32900` | Application error range below the JSON-RPC and LSP reserved ranges. |

JSON-RPC errors on the wire are ordered `code`, `message`, `data`.

## How the server maps handler errors

The dispatch boundary normalizes every failed request to exactly one response:

1. A returned `*jsonrpc.Error` is sent unchanged, including its code, message
   and `data`.
2. A `*server.RequestError` maps to `Code` (default `RequestFailed` when zero)
   with the user-facing message; `RequestError.Cause` remains inspectable in
   the process through `errors.Is` and `errors.AsType` but is not sent to the
   client.
3. `context.DeadlineExceeded` becomes `RequestCancelled` with message
   `request timed out`; `context.Canceled` becomes `RequestCancelled` with
   message `request cancelled`.
4. Any other error becomes `InternalError` with message `internal error`.
   The actual error, method, request id and session id are logged on the
   server. Exposing an intentional validation message to the client requires a
   `*server.RequestError` or `*jsonrpc.Error`.

A handler panic is recovered at the dispatch boundary, logged with the method
and request id, and answered with `InternalError` and a generic message. A
panic in a command handler is converted into a `RequestFailed` response with
message `command handler failed`. For notifications, failures and panics are
logged with the method and session id and never produce a response because
JSON-RPC forbids one.

The timeout middleware cancels the handler context and returns `RequestCancelled`
with message `request timed out` when a server or per-method timeout expires.
The late handler result is discarded and exactly one response is sent.
Cancelling one request through `$/cancelRequest` cancels only its handler
context; other requests and the connection continue.

## Lifecycle and dispatch failures

| Situation | Wire response or Go result |
| --- | --- |
| Request before `initialize` succeeds | `ServerNotInitialized` (`-32002`) |
| `shutdown` before `initialize` succeeds | `ServerNotInitialized` (`-32002`) |
| Second `initialize` | `InvalidRequest` (`-32600`) |
| Request after `shutdown` | `InvalidRequest` (`-32600`) |
| Unknown request or `$/` request | `MethodNotFound` (`-32601`) |
| Unknown notification | Ignored; logged at debug level when it is not a `$/` method |
| Gated 3.18 method under `ProfileCompatible` without the governing capability | `MethodNotFound` (`-32601`) |
| `exit` after `shutdown` | `Serve` returns nil |
| `exit` without `shutdown`, or stream closes first | `Serve` returns `server.ErrExitWithoutShutdown` |
| Nil or unsupported connection passed to `Serve` | `server.ErrInvalidConnection` |
| Invalid handler params on a request | `InvalidParams` (`-32602`) |
| Invalid handler params on a notification | Logged; no response |

## Framing and transport failures

`jsonrpc.FrameReader.ReadFrame` returns `io.EOF` only when input ends cleanly
at a frame boundary. Every other failure is `*jsonrpc.FrameError` with the
stream byte `Offset`, a `Reason`, and an optional wrapped `Err`. Errors close
the connection because the stream position can no longer be trusted. Framing
failures include:

- malformed header lines or an empty header name;
- a header line that does not end with CRLF, an overlong header line, or
  malformed header values;
- missing, duplicate, empty, negative or non-decimal `Content-Length`;
- duplicate `Content-Type` or a charset other than `utf-8`;
- a body larger than `FrameReader.MaxFrameBytes` (default
  `jsonrpc.DefaultMaxFrameBytes`, 64 MiB);
- a truncated header or body, or a frame body that is not valid UTF-8.

`jsonrpc.FrameWriter.WriteFrame` rejects a body that is not valid UTF-8 or a
write failure and serializes concurrent writes so frames never interleave.
`jsonrpc.ConnectionClosedError` matches `jsonrpc.ErrConnClosed` and unwraps to
the read, write or framing cause. `transport.ErrClosed` reports use after
close; `transport.ErrHalfCloseUnsupported` reports a stream that cannot close
one direction independently.

## Protocol encoding and profile failures

| Error | Cause and fields |
| --- | --- |
| `*protocol.ProfileError` | A value has no representation in the active profile. `Profile`, `Type`, `Field`, `ValueType` and `Reason` identify the declaration; encoding surfaces it wrapped by `encoding/json/v2`. Examples: `SnippetTextEdit` under `Profile317` or without snippet capability, `RelativePattern` in a filter pattern, and the 3.18-only diagnostic partial-result union arm. |
| `*protocol.VariantError` | An or-type value matches no member, ties ambiguously, fails to decode its chosen member, or holds a Go value outside its allowed types. `Type`, `Member`, `Members`, `Kind`, `Ambiguous`, `Value` and `Cause` describe it. |
| `protocol.ErrInvalidRawValue` | An empty, malformed or unencodable `RawValue` or invalid `RawObject` member. |
| `protocol.ErrUnknownProfile` | `ParseProfile` or `server.New` received a profile outside `3.17`, `3.18` and `compatible`. |
| `protocol.ParseVersion` error | A revision other than `3.17`, `3.17.0`, `3.18` or `3.18.0`. |

Profile encoding never mutates handler values. See
[Protocol versions and profiles](protocol-versions.md) for every downgrade
rule and the complete gating table.

## Document and text-edit failures

All `document` failures support `errors.Is` against their sentinel and expose
a typed wrapper where more detail exists.

| Sentinel | Typed wrapper | Failure mode |
| --- | --- | --- |
| `document.ErrInvalidURI` | `*document.URIError` | Empty, malformed or schemeless URI in `ParseURI`. `Text` and `Reason` are set. |
| `document.ErrInvalidEncoding` | — | A position encoding other than empty (defaults to `utf-16`), `utf-16`, `utf-8` or `utf-32`. |
| `document.ErrInvalidPosition` | `*document.PositionError` | Out-of-range line or character, an offset inside a UTF-8 code point or UTF-16 surrogate pair, or a point between CR and LF. `Line`, `Character`, `Encoding`, `Offset` and `Reason` describe it. `OffsetAtClamped` still rejects split code points and missing lines. |
| `document.ErrInvalidRange` | `*document.RangeError` | End before start, invalid start/end position, or a range outside the document. `RangeError.Cause` exposes the underlying position error. |
| `document.ErrInvalidChange` | `*document.ChangeError` | A `didChange` event array contains a change that cannot be applied: an invalid range, an unsupported or nil change value, or a malformed snapshot. `Index` names the failing array element. The whole array is rejected atomically and the old content and version remain. |
| `document.ErrStaleVersion` | — | A `didChange` whose version is not greater than the open document's current version. |
| `document.ErrDuplicateOpen` | — | A `didOpen` for an already open URI. The violation is logged and the new text and version still replace the record. |
| `document.ErrDocumentNotOpen` | — | `DidChange`, `DidClose`, `DidSave`, `WillSave` or `WillSaveWaitUntil` for a URI not in the open set. Notifications are logged and not answered on the wire. |
| `document.ErrSaveNotRegistered` | — | `didSave` when neither `SaveNotifications` nor a `SaveHandler` is registered. |
| `document.ErrInvalidEdit` | `*document.EditError` | A text edit has an invalid range, invalid offset or malformed snippet kind. `Index`, `Range` and `Reason` locate it. |
| `document.ErrOverlappingEdits` | `*document.EditError` | Two edits overlap. `OtherIndex` and `OtherRange` identify the earlier edit; touching ranges are allowed. |
| `document.ErrUnsupportedSnippet` | `*document.EditError` | `ApplySnippetEdits` is asked to apply non-empty snippet edits as plain text. Snippets are represented and validated but not expanded. |

Because synchronization messages are notifications, the server logs these
violations with the URI and versions rather than sending an error response.

## Workspace failures

### Configuration and folders

| Error | Failure mode |
| --- | --- |
| `*workspace.ConfigurationError` wrapping `workspace.ErrConfigurationUnsupported` | `Get`, `Refresh` or `DidChangeConfiguration` when the client did not advertise `workspace.configuration`; the source is never called. `Section` names the rejection when one is involved. |
| `workspace.ErrConfigurationSourceMissing` | A configuration lookup with no `ConfigurationSource`. |
| `workspace.ErrInvalidConfiguration` | A source response whose item count does not match the requested sections; the previous cache stays intact. |
| `workspace.ErrWorkspaceFoldersUnsupported` | `DidChangeWorkspaceFolders` when the client did not advertise workspace folders. |
| `workspace.ErrInvalidWorkspaceFolder` | A folder or root URI/path cannot be parsed or normalized. |

### File loading and overlays

Every loader failure is a `*workspace.FileError` naming the `URI` and
`Operation` and wrapping one of the sentinels below or an operating-system
error. `OSLoader` resolves symlinks and checks configured roots.

| Sentinel | Failure mode |
| --- | --- |
| `workspace.ErrUnsupportedScheme` | The URI is not a `file:` URI or has an empty path. |
| `workspace.ErrOutsideRoot` | The resolved path or symlink escapes every configured root while `AllowOutsideRoot` is false. |
| `workspace.ErrFileNotFound` | The file does not exist. |
| `workspace.ErrFilePermission` | The process cannot read the file. |
| `workspace.ErrFileRead` | Another read failure. |
| `workspace.ErrNoLoader` | `Overlay.Read` has neither an open snapshot nor a configured loader. |

### Building and encoding edits

| Error | Failure mode |
| --- | --- |
| `workspace.ErrInvalidEdit` | A malformed URI, operation, versioned edit, unsupported union arm or profile output that fails strict `WorkspaceEdit` validation. Wrapped errors name the offending operation or URI. |
| `workspace.ErrMissingAnnotation` | A `documentChanges` operation or edit references an `annotationId` absent from `changeAnnotations`. |
| `workspace.ErrInvalidAnnotation` | An empty change annotation identifier. |

`Edit.Encode` and `Edit.EncodeApplyParams` use Jsonetto and the profile
marshalers, so a value with no 3.17 representation returns the
`*protocol.ProfileError` directly. An unknown profile wraps
`workspace.ErrInvalidEdit` and `protocol.ErrUnknownProfile`; an encoded value
that fails strict output validation wraps `workspace.ErrInvalidEdit`.

### Applying edits

`ApplyEdit` and `DryRunEdit` validate and apply atomically; any failure aborts
all operations and leaves open document versions unchanged. The returned
`*workspace.ApplyError` names the failing `Operation` index, `URI` and `Kind`
and unwraps to the cause.

| Cause | Failure mode |
| --- | --- |
| `workspace.ErrNilState` | Apply called with a nil state. |
| `workspace.ErrVersionMismatch` | A versioned `TextDocumentEdit` targets an open document at a different version. |
| `workspace.ErrDocumentNotOpen` | A versioned edit targets a URI not open in the state. |
| `workspace.ErrFileExists` | A create or rename target exists and neither `overwrite` nor `ignoreIfExists` permits it. |
| `workspace.ErrDirectoryNotEmpty` | A non-recursive delete of a non-empty directory. |
| `workspace.ErrInvalidVersion` | An open document version cannot advance (for example overflow). |
| `document.ErrInvalidRange`, `document.ErrOverlappingEdits`, `document.ErrUnsupportedSnippet` | An edit's ranges are invalid or overlap, or snippet edits are applied as plain text; surfaced through `ApplyError`. |
| `workspace.ErrInvalidEdit`, `workspace.ErrMissingAnnotation` | The workspace edit or annotation references fail validation before or during application. |

Create and rename obey `overwrite` and `ignoreIfExists` with `overwrite`
winning when both are set; delete obeys `recursive` and `ignoreIfNotExists`.

## Server configuration, registration and client failures

### Construction and registration

| Error | Failure mode |
| --- | --- |
| `server.ErrInvalidOptions` | Missing `Name`, unknown profile (`protocol.ErrUnknownProfile` is also matchable), negative timeout or process poll interval, malformed method timeout key, unsupported or duplicate protocol version, nil middleware, or a profile/version combination that contradicts the profile. |
| `server.ErrServerStarted` | Handler or command registration after `Serve` began. |
| `server.ErrDuplicateMethod` | The same LSP method is registered twice, including typed and raw variants or notification/request collisions. |
| `server.ErrDuplicateCommand` | The same `workspace/executeCommand` command is registered twice. |
| `server.ErrRuntimeMethod` | An application tries to register `initialize`, `initialized`, `shutdown`, `exit` or any `$/` method. |
| `server.ErrInvalidMethod` | Empty or malformed method name. |
| `server.ErrInvalidCommand` | Empty or malformed command name. |
| `server.ErrNilHandler` | A nil handler passed to a registration method. |
| `server.ErrInvalidDirection` | A handler is registered for a method whose descriptor is not client-to-server or bidirectional. |
| `server.ErrInvalidCapability` | Capability options have the wrong type, fail strict validation, are supplied for a method with no server capability, have an unknown capability path, or are invalid for a server capability such as a missing command list or legend. |
| `server.ErrCapabilityUnsupported` | A typed or raw 3.18-only method is registered under `Profile317`. |
| `server.ErrInvalidConnection` | `Serve` receives nil or an unsupported connection value. |
| `server.ErrExitWithoutShutdown` | `Serve` ends after `exit` without a preceding `shutdown`, or the stream closes first. |
| `document.*` or `server: document store is not initialized` | Runtime-owned document notification handlers fail when the session cannot access its store. These failures are logged as notification errors. |

### Client proxy and progress

Client failures are returned as `*server.ClientError` naming the `Method` and
unwrapping the cause. A JSON-RPC error response is reachable with
`errors.AsType[*jsonrpc.Error]`; cancellation and close errors remain
inspectable through `errors.Is`.

| Error | Failure mode |
| --- | --- |
| `server.ErrClientUnavailable` | A client call or notification before the session has a connection, or a nil client/session. |
| `server.ErrClientClosed` | The session or connection ended; when the underlying connection closed, `jsonrpc.ErrConnClosed` is also matchable. |
| `server.ErrInvalidClientMethod` | A typed call or notification uses a descriptor that is not server-to-client or bidirectional, or has an empty method. |
| `server.ErrInvalidClientResult` | A successful client response result could not decode into the descriptor's result type. |
| `server.ErrInvalidProgressToken` | A nil or unsupported `ProgressToken` value (neither `int32` nor string), or partial-result progress without a client-supplied token. |
| `server.ErrProgressTokenInUse` | A second active work-done or partial-result stream uses a token that has not ended. |
| `server.ErrProgressEnded` | `Report` after a progress stream ended (or a nil handle). `End` itself is idempotent. |
| `protocol.ProfileError` | Encoding params or a result in the session profile failed because a value has no representation in that profile; wrapped by `*server.ClientError` on the proxy. |

Work-done and partial-result streams emit no notifications and act as no-ops
when the client did not advertise `window.workDoneProgress`. Work-done `End`
still sends its single terminal notification when the request is cancelled.

## Feature package failures

All feature managers share `RegistrationError`, which names `Feature` and
`Method` and wraps the underlying server error (duplicate method, unsupported
capability, invalid server, and so on). Result validation errors carry the
failing field or item index and match the package's sentinel with
`errors.Is`.

| Error pattern | Meaning |
| --- | --- |
| `<feature>.ErrInvalidProvider`, `ErrInvalidResolver`, `ErrInvalidServer`, `ErrInvalidSession`, `ErrInvalidWorkspaceProvider`, `ErrInvalidOnTypeProvider`, `ErrInvalidOnTypeOptions` | Manager construction or registration was given a nil or incompatible provider, resolver, server or session, or malformed on-type options. |
| `<feature>.ErrDocumentNotOpen` | A feature request names a document outside the session's open set; returned as an internal error on the wire. |
| `<feature>.ValidationError` or package-specific validation error matching `ErrInvalidCompletion`, `ErrInvalidHover`, `ErrInvalidNavigation`, `ErrInvalidSymbol`, `ErrInvalidFormatting`, `ErrInvalidRename`, `ErrInvalidCodeAction` or `ErrInvalidDiagnostic` | A provider returned a result that failed snapshot range, capability, shape or enum validation. The failing field and index are named. |
| `feature/diagnostics.ErrStaleVersion` | `Publisher.Publish` or `Clear` received a snapshot older than the session's current open document version; the publish is refused. |
| `feature/diagnostics.ErrRefreshUnsupported` | Diagnostic refresh was requested without `workspace.diagnostics.refreshSupport`. |
| `feature/diagnostics.ErrInvalidDiagnostic` | A diagnostic's range, severity, tags or related-information location is invalid; a `*DiagnosticError` names URI, index and field. |
| `feature/completion.ErrInvalidResult`, `ErrInvalidEdit`, `ErrInvalidEnum` | Completion returned neither items nor a list, an edit was not a single-line edit containing the completion position, or an enum is outside generated values. |
| `feature/hover.ErrInvalidHover` | Hover content does not fit the client's advertised format or has an invalid shape. |
| `feature/navigation.ErrInvalidResult`, `ErrInvalidLocation`, `ErrInvalidNavigation` | Navigation returned both locations and links, an invalid location/range, or an unsupported result shape. |
| `feature/symbols.ErrInvalidResult`, `ErrInvalidSymbol`, `ErrInvalidEnum`, `ErrInvalidSymbolResult` | Document or workspace symbols returned an unsupported shape, an invalid symbol or enum, or a selection range outside its range or parent. |
| `feature/formatting.ErrInvalidFormatting`, `ErrInvalidEdit` | Formatting returned edits with invalid or overlapping ranges against the snapshot. |
| `feature/rename.ErrInvalidRename`, `ErrInvalidEdit`, `ErrInvalidResult` | Rename returned invalid or overlapping edits or an unsupported prepare result. |
| `feature/rename.ErrInvalidNewName` | The provider rejected a new name as invalid. The handler surfaces a user-facing `RequestFailed` (`-32803`) response with the provider's message. |
| `feature/codeaction.ErrInvalidCodeAction`, `ErrInvalidWorkspaceEdit`, `ErrInvalidEdit`, `ErrInvalidResult` | Code actions returned an invalid action, command, workspace edit or union member. |

## Reporting errors from handlers

For a deliberate user-facing error, return either a `*jsonrpc.Error` when
you need full control of the code and optional `data`, or a
`*server.RequestError` when the code and message belong on the wire while the
wrapped cause stays for logs and tests:

```go
return protocol.NullOf[lsp318.WorkspaceEdit](), &server.RequestError{
	Code:    int32(lsp318.LSPErrorCodesRequestFailed),
	Message: "the new name is not a valid Tiny identifier",
	Cause:   ErrInvalidName,
}
```

Return plain errors only for internal failures: the runtime logs them and sends
a generic `InternalError` without leaking paths or stack traces. For errors
raised by providers, the feature managers wrap them, the dispatch boundary
logs them, and the client receives the normalized code described above.

## See also

- [Building a server](../guides/building-a-server.md) explains lifecycle,
  registration, cancellation, timeouts, progress and the client proxy.
- [Documents, positions and edits](../guides/positions-and-edits.md) explains
  range validation, atomic edits and workspace edit application.
- [Protocol versions and profiles](protocol-versions.md) lists the downgrade
  rules and gating table that produce `ProfileError`.
- [Public API reference](api.md) lists the types and sentinels for each
  package.
