# Benchmarks

The committed benchmarks live in this package and are run with:

```sh
xdrun bench
```

`xdrun bench` runs `go test -run=^$ -bench=. -benchmem -count=3 -benchtime=200ms ./bench/...`
and writes `bench/results/parlando-bench-v1.txt`. The result file records the
corpus (`parlando-bench-v1`), source commit, worktree state, machine and
repetition count, followed by the raw `go test` benchmark output.

The benchmarks cover Content-Length framing (`FrameReader` and `FrameWriter`),
Jsonetto-backed JSON-RPC message encoding and decoding, UTF-8/UTF-16/UTF-32
position conversion, text edit application and in-process request dispatch.

Any performance or latency number cited in `README.md` or `docs/` must cite the
committed result file under `bench/results/`. The `bench` task stays
standalone rather than joining `xdrun ci` because it deliberately updates
machine-specific evidence; release verification records an explicit run.
