// Package diagnostics provides push and pull diagnostic helpers for Parlando
// servers. A Provider computes lsp318.Diagnostic values for an immutable
// document snapshot; Manager registers textDocument/diagnostic and optional
// workspace/diagnostic handlers, and Publisher sends versioned
// textDocument/publishDiagnostics notifications.
package diagnostics
