package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// maxRunText bounds what run reads back from its spool to compress it. A
// stream larger than this is never lost (the spool is kept as the artifact);
// only its tail is printed. A var so a test can shrink it.
var maxRunText int64 = 64 << 20

// runTailBytes is the tail printed for a stream over maxRunText.
const runTailBytes = 16 << 10

// cmdRun is `ctx-optimize run [--out FILE] [--append] -- <cmd> [args...]`
// (ADR 2026-12-04-compress-at-source, issue #54): compression at the source. It
// runs the command, keeps the FULL output, and prints the same preview the
// post-tool hook would. It is an explicit verb: nothing rewrites a command.
//
// It is handled before flag checking and first-run side effects because
// everything after `--` belongs to the child, not to us.
func cmdRun(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	var out string
	var appendOut bool
	var storeFlag string
	i := 0
loop:
	for ; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			i++
			break loop
		case a == "--help" || a == "-h":
			verbHelp(stdout, "run")
			return 0
		case a == "--append":
			appendOut = true
		case a == "--out" || a == "--store":
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "ctx-optimize: run %s needs a value\n", a)
				return 2
			}
			if a == "--out" {
				out = args[i+1]
			} else {
				storeFlag = args[i+1]
			}
			i++
		case strings.HasPrefix(a, "--out="):
			out = strings.TrimPrefix(a, "--out=")
		case strings.HasPrefix(a, "--store="):
			storeFlag = strings.TrimPrefix(a, "--store=")
		default:
			fmt.Fprintf(stderr, "ctx-optimize: run: unknown option %q before `--`\nusage: ctx-optimize run [--out FILE] [--append] -- <cmd> [args...]\n", a)
			return 2
		}
	}
	argv := args[min(i, len(args)):]
	if len(argv) == 0 {
		fmt.Fprint(stderr, "usage: ctx-optimize run [--out FILE] [--append] -- <cmd> [args...]\n")
		return 2
	}
	defer maybeCompact(storeFlag)
	return runCommand(runOpts{out: out, appendOut: appendOut, store: storeFlag}, argv, stdin, stdout, stderr)
}

type runOpts struct {
	out       string
	appendOut bool
	store     string
}

// shellArgv: one argument is a shell command line, several are an argv.
func shellArgv(argv []string) []string {
	if len(argv) != 1 {
		return argv
	}
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/C", argv[0]}
	}
	return []string{"sh", "-c", argv[0]}
}

// countWriter forwards to w and counts bytes.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func runCommand(o runOpts, argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cwd, _ := os.Getwd()
	root, rerr := store.Root(o.store)
	on := rerr == nil && switches.Enabled(root, cwd, switches.InputCompression)

	// --out is opened BEFORE the command runs: a bad path must not cost a run.
	var outF *os.File
	if o.out != "" {
		flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		if o.appendOut {
			flag = os.O_WRONLY | os.O_CREATE | os.O_APPEND
		}
		f, err := os.OpenFile(o.out, flag, 0o644)
		if err != nil {
			fmt.Fprintf(stderr, "ctx-optimize: run: cannot open --out: %v\n", err)
			return 2
		}
		defer f.Close()
		outF = f
	}

	// The stream goes to the spool file while the command runs, so a kill or a
	// timeout leaves the partial output on disk. Off (or no usable store): a
	// transparent exec, straight to stdout.
	var spool *os.File
	var sinks []io.Writer
	if on {
		dir := compress.Dir(root)
		if err := os.MkdirAll(dir, 0o700); err == nil {
			if f, err := os.CreateTemp(dir, "run-*.txt"); err == nil {
				_ = f.Chmod(0o600)
				spool = f
				sinks = append(sinks, f)
			}
		}
		if spool == nil {
			on = false // cannot spool: never buffer in memory, fall back to transparent
		}
	}
	if !on {
		sinks = append(sinks, stdout)
	}
	if outF != nil {
		sinks = append(sinks, outF)
	}
	cw := &countWriter{w: io.MultiWriter(sinks...)}

	argvx := shellArgv(argv)
	cmd := exec.Command(argvx[0], argvx[1:]...)
	cmd.Stdin = stdin
	cmd.Stdout, cmd.Stderr = cw, cw // the same writer: one pipe, stdout and stderr in order
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	code := 0
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "ctx-optimize run: %v\n", err)
		code = 127
	} else {
		done := make(chan struct{})
		go func() { // forward a signal to the child; we still print what it wrote
			for {
				select {
				case s := <-sigs:
					_ = cmd.Process.Signal(s)
				case <-done:
					return
				}
			}
		}()
		err = cmd.Wait()
		close(done)
		code = exitCodeOf(err)
	}

	cmdText := strings.Join(argv, " ")
	ev := compressstats.Event{Kind: "decision", Host: "run", Tool: "run",
		Session: compressstats.SessionID(os.Getenv("CLAUDE_CODE_SESSION_ID")),
		Command: compressstats.CommandHead(cmdText), BytesIn: int(cw.n), Exit: code, Outcome: "passthrough"}
	if !on {
		ev.Reason, ev.BytesShown, ev.BytesOut = "disabled", int(cw.n), int(cw.n)
		recordRun(root, rerr, ev)
		return code
	}

	spoolPath := spool.Name()
	_ = spool.Close()
	size := cw.n
	if size > maxRunText { // never read whole into memory; the spool IS the artifact
		fmt.Fprint(stdout, tailOf(spoolPath, runTailBytes))
		fmt.Fprintf(stdout, "\n[ctx-optimize run: %d bytes, too large to compress; full output kept in %s]\n", size, spoolPath)
		ev.Reason, ev.BytesShown, ev.BytesOut = "over-limit", runTailBytes, runTailBytes
		recordRun(root, rerr, ev)
		return code
	}
	data, err := os.ReadFile(spoolPath)
	if err != nil { // cannot read it back: the output is on disk, say where
		fmt.Fprintf(stdout, "[ctx-optimize run: output kept in %s]\n", spoolPath)
		return code
	}
	text := string(data)
	opts, keep := compressOptions(parseFlags(nil), root)
	d := compress.Decide(root, compress.Input{Command: cmdText, Text: text, ExitCode: &code}, opts, keep)
	shown := text
	if d.Changed {
		shown = d.Out
		ev.Outcome, ev.Artifact = "compressed", filepath.Base(d.Artifact)
	}
	if shown != "" {
		io.WriteString(stdout, shown)
		if !strings.HasSuffix(shown, "\n") {
			io.WriteString(stdout, "\n")
		}
	}
	// The exact original is now the artifact (or was printed whole): the spool has done its job.
	if d.Changed || d.Reason != "save-failed" {
		_ = os.Remove(spoolPath)
	}
	// BytesShown = BytesOut on purpose: what the host would have shown the model without run is unknown (Claude
	// spills a long result to ~2 KB, Devin to a ~43 KB view, a redirected command shows nothing), so a run row never
	// claims a saving. BytesIn keeps the full size; usage shows it on the "run:" line.
	ev.Reason, ev.BytesShown, ev.BytesOut = d.Reason, len(shown), len(shown)
	if text != "" {
		ev.Lines = strings.Count(text, "\n") + 1
	}
	recordRun(root, rerr, ev)
	return code
}

// exitCodeOf maps a Wait error to a shell-style status: the child's own code,
// 128+N for a signal, 127 when it could not be waited on.
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		if c := ee.ExitCode(); c >= 0 {
			return c
		}
	}
	return 127
}

func tailOf(path string, n int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := st.Size() - n
	if off < 0 {
		off = 0
	}
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return ""
	}
	s := string(buf)
	if off > 0 { // start at a line boundary
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return s
}

// recordRun appends the numbers-only row when the audit switch is on. Never
// content, never fails the command.
func recordRun(root string, rerr error, ev compressstats.Event) {
	if rerr != nil || root == "" || !auditOn(root) {
		return
	}
	_, keep := compressOptions(parseFlags(nil), root)
	compressstats.Record(root, keep, ev)
}
