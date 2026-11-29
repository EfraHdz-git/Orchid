package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

// ExitBlocked is the exit status of `owlid run` when policy stops the
// command: 126 is the shell convention for "found but not executable".
const ExitBlocked = 126

// runSession groups launch-time calls so a one-time grant from
// `owlid approve` matches the same command, run again in the same directory.
const runSession = "owlid-run"

// runTimeout bounds one decision; in away mode the daemon may hold the call
// while a remote human answers.
const runTimeout = 600

// pollInterval is how often `owlid run --wait` checks a parked request.
var pollInterval = 2 * time.Second

// runRun launches a command under launch-time policy:
//
//	owlid run [--wait] -- <program> [args...]
//
// It decides the whole command line once, before launch. It cannot see what
// the child does afterwards: this is for tools without hooks, and a tool
// that calls the real binary directly bypasses it.
func runRun(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wait := fs.Bool("wait", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: owlid run [--wait] -- <program> [args...]")
		return ExitUsage
	}
	argv := fs.Args()
	cwd, _ := os.Getwd()
	// Policy sees `git push`, not `C:/Program Files/Git/cmd/git.exe push`.
	// The name comes from the real target, so a caller cannot disguise it.
	shown := slices.Clone(argv)
	shown[0] = programName(argv[0])
	newCall := func() *event.ToolCall {
		now := time.Now()
		return &event.ToolCall{
			ID: event.NewID(now), Time: now.UTC(), Agent: event.AgentShim, SessionID: runSession,
			Cwd: cwd, Tool: "Run", Kind: event.KindShell, Presence: event.PresenceUnknown,
			Normalized: event.Normalized{Command: posixJoin(shown)},
		}
	}

	tc := newCall()
	dec := decideRun(tc)
	if dec.Outcome == event.OutcomePark && *wait {
		fmt.Fprintf(stderr, "owlid: waiting for approval of request %s (`owlid approve %s` or the Owlid UI)...\n", tc.ID, tc.ID)
		if err := waitResolved(tc.ID); err != nil {
			fmt.Fprintf(stderr, "owlid run: %v\n", err)
			return ExitBlocked
		}
		retry := newCall() // a fresh id; the grant matches on session, kind and command
		dec = decideRun(retry)
		if dec.Outcome == event.OutcomePark {
			// No grant was waiting: the request was denied. Withdraw the
			// new request this retry opened, so it does not linger.
			_, _ = callDaemon(ipc.Request{Type: ipc.TypeResolve, ID: retry.ID, Approve: false})
			dec.Outcome, dec.Reason = event.OutcomeDeny, "Owlid: the request was denied"
		}
	}
	if dec.Outcome != event.OutcomeAllow {
		fmt.Fprintln(stderr, dec.Reason)
		return ExitBlocked
	}
	return execChild(argv, stdout, stderr)
}

// decideRun asks the daemon, or applies critical rules when it is down.
// There is no prompt to fall back on, so anything short of allow blocks.
func decideRun(tc *event.ToolCall) event.Decision {
	if d, err := askDaemon(tc, runTimeout); err == nil {
		if d.Outcome == event.OutcomeAsk { // no native prompt: e.g. the notifier failed
			d.Outcome = event.OutcomeDeny
		}
		return *d
	}
	d := offlineDecision(tc)
	if d == nil {
		return event.Decision{Outcome: event.OutcomeAllow}
	}
	if d.Outcome == event.OutcomeAsk {
		d.Outcome = event.OutcomeDeny
		d.Reason += ". Start the daemon (`owlid daemon`) to approve it."
	}
	return *d
}

// waitResolved returns once the request is no longer open.
func waitResolved(id string) error {
	for {
		resp, err := callDaemon(ipc.Request{Type: ipc.TypeApprovals})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(resp.Approvals, func(r approval.Request) bool { return r.ID == id }) {
			return nil
		}
		time.Sleep(pollInterval)
	}
}

// execChild runs the command with the caller's stdio and returns its exit
// status.
func execChild(argv []string, stdout, stderr io.Writer) int {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &exit):
		return exit.ExitCode()
	default:
		fmt.Fprintf(stderr, "owlid run: %v\n", err)
		return 127 // the shell convention for "command not found"
	}
}

// programName is the tool's base name without a Windows executable suffix.
func programName(p string) string {
	// Split on both separators on every OS: a Windows path is a Windows
	// path even when evaluated elsewhere (filepath.Base would not split it).
	base := p[strings.LastIndexAny(p, `/\`)+1:]
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		if len(base) > len(ext) && strings.EqualFold(base[len(base)-len(ext):], ext) {
			return base[:len(base)-len(ext)]
		}
	}
	return base
}

// safeChars never need quoting in a POSIX shell word.
const safeChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:,+@"

// posixJoin quotes arguments so the policy's shell parser sees exactly the
// argv that will run (no expansion, no operators).
func posixJoin(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		if a != "" && strings.Trim(a, safeChars) == "" {
			out[i] = a
			continue
		}
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(out, " ")
}
