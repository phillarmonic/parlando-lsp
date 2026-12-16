---
description: How to construct a Parlando server, register typed and raw handlers and feature providers, derive capabilities, configure profiles and middleware, report progress, call the client, and verify the server with lspdev.
---

# Building a server

The `server` package runs LSP sessions over framed JSON-RPC streams. A
`server.Server` is configured once with options and immutable registrations;
each connection served by `Serve` gets its own `server.Session`.

## Construct a server

`server.New` validates the options and installs the runtime-owned lifecycle,
cancellation and document synchronization handlers. `Name` is required, the
version defaults to the build version in `internal/version`, and the protocol
profile defaults to `ProfileCompatible`.

```go
srv, err := server.New(server.Options{
    Name:    "tiny-lsp",
    Version: "0.1.0",
    Logger:  logger,
    Timeout: 5 * time.Second,
    MethodTimeouts: map[string]time.Duration{
        "textDocument/hover": 500 * time.Millisecond,
    },
})
if err != nil {
    return err
}
```

`Timeout` is the server-wide request timeout and is disabled at zero;
`MethodTimeouts` overrides it per LSP method, including zero to disable the
timeout for one method. Negative timeouts and malformed method keys are
rejected with `server.ErrInvalidOptions`. Set `WatchProcess` to poll the
`processId` supplied during `initialize` and cancel session work when the
parent process exits; `ProcessPollInterval` sets the poll interval (one second
by default) and `ProcessAlive` injects a custom liveness check for hosts or
tests.

## Register typed handlers

`HandleRequest` and `HandleNotification` are Go 1.27 generic methods. Their
type arguments are inferred from a generated `lsp318` descriptor and the
handler, so one descriptor supplies the method name, params type and result
type.

```go
err := srv.HandleRequest(lsp318.TextDocumentHover, func(ctx context.Context, session *server.Session, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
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
```

Registering a method twice, including once typed and once raw, is rejected
with `server.ErrDuplicateMethod`. Lifecycle methods (`initialize`,
`initialized`, `shutdown`, `exit`) and `$/` methods belong to the runtime and
return `server.ErrRuntimeMethod`. Registrations after `Serve` starts return
`server.ErrServerStarted`.

Notifications use the same pattern and return only an error. A failed
notification handler is logged with the method and session id and never
produces a response:

```go
err = srv.HandleNotification(lsp318.WorkspaceDidChangeConfiguration, func(ctx context.Context, session *server.Session, params lsp318.DidChangeConfigurationParams) error {
    return reloadConfiguration(ctx, params.Settings)
})
```

## Capabilities and profiles

Capabilities are derived from registered typed handlers. Each descriptor
supplies its `serverCapability` path, so registering a typed handler advertises
that capability in its minimal form. Registering a raw handler never
advertises a capability, and there is no API that sets a capability without a
handler. Registering `textDocument/signatureHelp`, for example, works without a
feature package and advertises `signatureHelpProvider`.

Pass one generated capability options value as the final registration argument
to refine the minimal capability:

```go
err := srv.HandleRequest(lsp318.TextDocumentCompletion, completionHandler, lsp318.CompletionOptions{
    TriggerCharacters: []string{"."},
    ResolveProvider:   new(true),
})
```

The options type is validated against the generated type at registration;
mismatched or incomplete options return `server.ErrInvalidCapability` without
registering the method. Registers made after `Serve` starts, duplicate
methods and options on a descriptor without a server capability are rejected.
Handlers whose capability cannot be expressed in the active profile return
`server.ErrCapabilityUnsupported`; for example a 3.18-only method cannot be
registered under `Profile317`.

The runtime adds the negotiated `positionEncoding` and runtime-owned
`textDocumentSync` options (open/close, incremental change, save, will-save and
will-save-wait-until). Every outbound result value, including `initialize`
results and command results, is encoded deterministically with the generated
profile marshalers for the session. Under `Profile317` and
`ProfileCompatible`, 3.18-only properties are omitted or downgraded according
to the reviewed gating table; under `ProfileCompatible` a gated addition is
emitted only when the client advertised its governing capability. A gated
3.18 method is likewise unavailable until the client advertises that
capability.

## Register commands

`HandleCommand` registers a typed `workspace/executeCommand` command. The
first command installs the dispatcher and every registered command is
advertised in sorted order through `executeCommandProvider`. Arguments are
decoded from the command's JSON `arguments` array into the handler's typed
element slice:

```go
err := srv.HandleCommand("tiny-lsp.add", func(ctx context.Context, session *server.Session, arguments []int) (int, error) {
    total := 0
    for _, value := range arguments {
        total += value
    }
    return total, nil
})
```

An unknown command or a plain handler error is returned as `RequestFailed`
(-32803); a handler that returns a `*jsonrpc.Error` keeps that JSON-RPC error,
and a malformed argument array is `InvalidParams` (-32602). A command handler
panic is logged without its payload and returned as a generic `RequestFailed`
error. Duplicate commands return `server.ErrDuplicateCommand`, malformed names return
`server.ErrInvalidCommand`, and registrations after `Serve` starts return
`server.ErrServerStarted`.

## Feature providers

The `feature/*` packages are curated helpers over the same registration API.
Each manager owns one provider contract, registers the handlers that contract
supports, contributes the matching capability options, and validates every
result against the immutable snapshot before the session encodes it. A server
can register providers from several managers, or register a typed handler
directly for a method that has no feature package, such as
`textDocument/signatureHelp` or `textDocument/inlayHint`.

```go
provider := tinyProvider{}
diagnosticsManager, err := diagnostics.NewManager(provider, diagnostics.Options{
    Identifier: new("tiny"),
})
if err != nil {
    return err
}
if err = diagnosticsManager.Register(srv); err != nil {
    return err
}

completionManager, err := completion.NewManager(provider, completion.Options{
    ResolveProvider: true,
})
if err != nil {
    return err
}
if err = completionManager.Register(srv); err != nil {
    return err
}
```

The concise managers available today are `diagnostics`, `completion`, `hover`,
`navigation`, `symbols`, `formatting`, `rename` and `codeaction`. Their
capability options are exposed through accessor methods such as
`DiagnosticOptions()` and `CompletionOptions()`. Registration failures return a
`*RegistrationError` naming the feature and method and wrapping the server
error, so a duplicate registration or unsupported capability is easy to
diagnose. Feature guides describe each provider interface and its capability
options, and the runnable [`tiny-lsp`](../reference/example-server.md) example
wires all eight managers in one server.

## Register raw methods

Methods an application defines itself use the raw registration API with
`jsontext.Value` params and result:

```go
err = srv.HandleRawRequest("parlando/status", func(ctx context.Context, session *server.Session, params jsontext.Value) (jsontext.Value, error) {
    return jsontext.Value(`{"ready":true}`), nil
})
```

Unknown requests receive `MethodNotFound`; unknown notifications are ignored
and unknown non-`$/` notifications are logged at debug level.

## Middleware

Middleware wraps both request and notification handlers in registration order,
so the first middleware is outermost. Each middleware receives the session,
method name, raw params and a `Next` function; it may replace the context or
params before calling `next`.

```go
srv, err := server.New(server.Options{
    Name: "tiny-lsp",
    Middleware: []server.Middleware{
        func(ctx context.Context, session *server.Session, method string, params jsontext.Value, next server.Next) (jsontext.Value, error) {
            started := time.Now()
            result, err := next(ctx, params)
            logger.Debug("request completed", "method", method, "duration", time.Since(started))
            return result, err
        },
    },
})
```

Built-in middleware enforces lifecycle state, applies cancellation and the
configured timeout, records request start and end, and recovers panics. A
handler goroutine runs under `pprof.Do` with only the `lsp.method` label.

## Cancellation and timeouts

An inbound `$/cancelRequest` cancels the matching handler context. The handler
should return promptly; its returned `*jsonrpc.Error` is sent unchanged, and a
handler returning `context.Canceled` or another cancellation-related error is
answered with `RequestCancelled` (-32800). A handler that exceeds its timeout
is cancelled through the same context and receives a `RequestCancelled`
response with the message `request timed out`. Every request still produces
exactly one response even when cancellation and completion race, and a late
return from a timed-out handler is discarded. A process watcher configured
with `WatchProcess` cancels in-flight work with the same cancellation path when
the client process disappears.

## Report progress

Handlers report work-done progress with `StartWorkDoneProgress`, passing the
client's `workDoneToken` or a zero token to let the server create one. A
server-created token sends `window/workDoneProgress/create` before the first
progress notification. Begin, report and end notifications are ordered for the
token, `End` is idempotent and emits the terminal end exactly once, and a
report after `End` returns `server.ErrProgressEnded`. The begin, report and end
`Kind` members are set automatically:

```go
func indexWorkspace(ctx context.Context, session *server.Session, token lsp318.ProgressToken) error {
    progress, err := session.StartWorkDoneProgress(ctx, token, lsp318.WorkDoneProgressBegin{
        Title: "Indexing",
    })
    if err != nil {
        return err
    }
    defer func() { _ = progress.End(ctx, lsp318.WorkDoneProgressEnd{}) }()
    return progress.Report(ctx, lsp318.WorkDoneProgressReport{
        Message:    new("50%"),
        Percentage: new(uint32(50)),
    })
}
```

Partial result tokens use `StartPartialResultProgress` and `Report`, and
`End` releases the token without sending a wire notification because partial
progress has no terminal payload. Only one active stream may use a token at a
time; a duplicate returns `server.ErrProgressTokenInUse`, and terminating
releases the token once. Work-done and partial-result streams both check the
client's `window.workDoneProgress` capability: when it is absent, `Supported`
is false, every method is a no-op and no progress or create request is emitted.
Progress notifications are still terminated when a request is cancelled.

## Call the client

`session.Client()` is the separate server-to-client proxy. Its generic `Call`
takes a typed `lsp318` descriptor and params, encodes the params in the
session profile and decodes the typed result:

```go
func confirmReload(ctx context.Context, session *server.Session) (protocol.Nullable[lsp318.MessageActionItem], error) {
    result, err := session.Client().Call(ctx, lsp318.WindowShowMessageRequest, lsp318.ShowMessageRequestParams{
        Type:    lsp318.MessageTypeInfo,
        Message: "Reload the workspace?",
        Actions: []lsp318.MessageActionItem{{Title: "Reload"}},
    })
    if err != nil {
        if clientErr, ok := errors.AsType[*server.ClientError](err); ok {
            // clientErr.Cause wraps a *jsonrpc.Error or a cancellation/closure error.
            logger.Debug("client request failed", "method", clientErr.Method, "error", clientErr)
        }
        return protocol.NullOf[lsp318.MessageActionItem](), err
    }
    return result, nil
}
```

Client failures are returned as `*server.ClientError` naming the method and
wrapping the cause. A JSON-RPC error response is retrievable with
`errors.AsType[*jsonrpc.Error]`; cancelling the call context sends
`$/cancelRequest` to the client; closing the session or connection cancels
every pending call and returns an error matching `server.ErrClientClosed` and,
when the connection closed, `jsonrpc.ErrConnClosed`. The proxy implements
`workspace.ConfigurationSource`, so `workspace.Configuration` can be
constructed with `Source: session.Client()`.

The same proxy sends typed server-to-client notifications with `Notify`:

```go
err := session.Client().Notify(ctx, lsp318.TextDocumentPublishDiagnostics, params)
```

`Notify` encodes the params in the session profile and returns a
`*server.ClientError` when the connection is unavailable, closed or the send
fails. `session.ClientCapabilities()` returns the capabilities recorded from
the client's `initialize` request, and `session.Snapshots()` returns the
current immutable snapshots of all open documents ordered by normalized URI.

## Serve a connection

`Serve(ctx, conn)` accepts either a transport byte stream, such as a
`transport.Conn` or `io.ReadWriteCloser`, or an existing `*jsonrpc.Conn`. It
dispatches requests concurrently, sequences notifications in receipt order so
a request sees earlier document mutations, and returns when the session ends.
Closing the context cancels in-flight handlers and pending client calls and
closes the connection.

```go
if err := srv.Serve(ctx, stdio); err != nil {
    if errors.Is(err, server.ErrExitWithoutShutdown) {
        return err
    }
    return err
}
```

Before `initialize`, requests other than `initialize` receive
`ServerNotInitialized`. A second `initialize` and requests after `shutdown`
receive `InvalidRequest`. `exit` after `shutdown` makes `Serve` return nil;
`exit` without `shutdown`, or a stream that closes first, returns
`server.ErrExitWithoutShutdown`. `initialize` selects the first advertised
position encoding the server supports (`utf-16`, `utf-8` or `utf-32`,
defaulting to `utf-16`) and returns `ServerInfo` plus the computed capabilities
and runtime-owned `positionEncoding` and `textDocumentSync` entries.

A handler panic is recovered at the dispatch boundary, logged with the method
and request id, and returned as `InternalError` with a generic message that
carries no stack trace or source path. A handler that needs to show a
deliberate validation message to the user, such as an invalid rename name, can
return a `*server.RequestError` with a JSON-RPC `Code` (defaulting to
`RequestFailed`) and `Message`; its wrapped `Cause` stays available to logs and
`errors.Is`/`errors.As` without reaching the client.

## Verify with lspdev

`lspdev` is the protocol oracle for a Parlando server. The repository's
`lspdev.toml` defines the `tiny` profile for `bin/tiny-lsp --stdio` with
`vscode` as its default client and LSP 3.17; the runnable example also has
fixtures under `testdata/lspdev/workspace/`, scenario suites under
`testdata/lspdev/suites/` and a committed interface snapshot at
`testdata/lspdev/snapshot.json`.

Build the server once and run the three layers directly when diagnosing a
failure:

```sh
go build -o bin/tiny-lsp ./examples/tiny-lsp

# Scenario suites: 16 cases across all 7 client profiles and LSP 3.17/3.18.
lspdev test --fail-on warning --client all --spec all testdata/lspdev/suites

# Capability probe across all 14 profile/version cells with warnings fatal.
lspdev check --fail-on warning --client all --spec all \
  --workspace testdata/lspdev/workspace --include '*.tiny' \
  -- ./bin/tiny-lsp --stdio

# Interface drift against the committed snapshot.
lspdev diff testdata/lspdev/snapshot.json -- ./bin/tiny-lsp --stdio
```

The drun tasks wrap the same commands and are also called by `xdrun ci`:

```sh
xdrun lsp-test   # lspdev test across every client profile and both LSP specs
xdrun lsp-check  # lspdev check with warnings fatal
xdrun lsp-diff   # lspdev diff against testdata/lspdev/snapshot.json
```

In lspdev v0.2.1, `--client all` selects the seven client profiles
(`minimal`, `maximal`, `vscode`, `neovim`, `zed`, `lsp4ij`, `helix`) and
`--spec all` selects LSP 3.17 and 3.18. `--profile NAME` instead selects a
server profile from `lspdev.toml` and cannot be combined with a server argv
after `--`. The scenario suites under `testdata/lspdev/suites/` also declare
their target profile and matrix, and their assertions are capability-aware:
for example, document symbols assert names and kinds without requiring the
hierarchical-only `detail` field on clients that receive flat
`SymbolInformation`.

Conformance allow-lists stay empty in `lspdev.toml`, the suites and the
snapshots. A real spec violation is fixed in the server or recorded with a
written decision in the repository documentation; it is never suppressed
silently.
When an advertised interface changes, refresh the snapshot with
`lspdev snapshot --out testdata/lspdev/snapshot.json -- ./bin/tiny-lsp --stdio`,
review the diff and commit the snapshot with the server change. Keep the
example's own `go test ./examples/tiny-lsp/...` layer beside the lspdev
suites: unit tests cover Tiny language semantics and golden edits, while
lspdev proves the protocol surface.

## See also

- [Architecture](../architecture.md) places the server layer in the
  dependency graph.
- [Documents, positions and edits](positions-and-edits.md) explains the
  immutable snapshots, synchronization store and workspace configuration cache
  exposed through a session.
- [Protocol versions](../reference/protocol-versions.md) explains how the
  active profile shapes handler results.
- [Example server](../reference/example-server.md) documents `tiny-lsp`, its
  fixtures and the protocol proof commands.
- [Diagnostics](features/diagnostics.md),
  [completion and hover](features/completion-hover.md),
  [navigation and symbols](features/navigation-symbols.md), and
  [editing](features/editing.md) document the feature-provider contracts.
