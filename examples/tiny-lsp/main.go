// Command tiny-lsp is a minimal LSP server built only on Parlando's public
// packages. It serves a tiny fixture language over stdio or TCP.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync/atomic"

	"github.com/phillarmonic/parlando-lsp/server"
	"github.com/phillarmonic/parlando-lsp/transport"
)

const version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("tiny-lsp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	useStdio := flags.Bool("stdio", false, "serve LSP over stdin and stdout (default)")
	tcpAddress := flags.String("tcp", "", "listen for LSP connections on host:port")
	showVersion := flags.Bool("version", false, "print the server version and exit")
	flags.Usage = func() {
		printTo(stderr, "Usage: tiny-lsp [--stdio | --tcp host:port] [--version]\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *showVersion {
		printTo(stdout, "tiny-lsp %s\n", version)
		return 0
	}
	if flags.NArg() != 0 {
		printTo(stderr, "tiny-lsp: unexpected arguments: %v\n", flags.Args())
		return 2
	}
	if *useStdio && *tcpAddress != "" {
		printTo(stderr, "tiny-lsp: choose --stdio or --tcp, not both\n")
		return 2
	}

	srv, err := newServer()
	if err != nil {
		printTo(stderr, "tiny-lsp: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *tcpAddress != "" {
		return serveTCP(ctx, srv, *tcpAddress, stderr)
	}
	err = srv.Serve(ctx, transport.NewStdioConn(stdin, stdout))
	if err != nil {
		printTo(stderr, "tiny-lsp: %v\n", err)
		return 1
	}
	return 0
}

func serveTCP(ctx context.Context, srv *server.Server, address string, stderr io.Writer) int {
	listener, err := transport.ListenTCP(address)
	if err != nil {
		printTo(stderr, "tiny-lsp: %v\n", err)
		return 1
	}
	var sessionFailed atomic.Bool
	err = listener.Serve(ctx, func(sessionCtx context.Context, conn *transport.TCPConn) {
		if serveErr := srv.Serve(sessionCtx, conn); serveErr != nil {
			printTo(stderr, "tiny-lsp: session ended: %v\n", serveErr)
			sessionFailed.Store(true)
		}
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		printTo(stderr, "tiny-lsp: %v\n", err)
		return 1
	}
	if sessionFailed.Load() {
		return 1
	}
	return 0
}

func printTo(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return
	}
}
