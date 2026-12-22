package app

import (
	"io"
	"os"
	"os/signal"
	"syscall"
)

// tolerateClosedStdout: the store is what add/up/sync/init are for; their progress lines are not. A reader that
// goes away (`add . | head -3`) must not kill the gather (ADR 2026-12-22-add-sigpipe-before-store-write).
func tolerateClosedStdout(w io.Writer) io.Writer {
	// Notify, not Ignore: an ignored SIGPIPE would be inherited by the adapter and remote scripts these verbs run.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return lossyWriter{w}
}

type lossyWriter struct{ w io.Writer }

func (l lossyWriter) Write(p []byte) (int, error) {
	_, _ = l.w.Write(p)
	return len(p), nil
}
