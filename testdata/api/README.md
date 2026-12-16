# API snapshots

This directory holds the public API snapshots checked by `tools/apisnap`.
Update them with `go run ./tools/apisnap`; verify them with
`go run ./tools/apisnap -check`.

The protocol packages (`protocol`, `protocol/lsp317` and
`protocol/lsp318`) share `protocol.txt`. Every other public package has one
snapshot file named after its package path with
slashes replaced by hyphens, for example `feature-hover.txt`.
