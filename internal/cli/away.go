package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/notify"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

// callDaemon sends one control request to the running daemon.
func callDaemon(req ipc.Request) (ipc.Response, error) {
	dir, err := paths.Dir()
	if err != nil {
		return ipc.Response{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := ipc.Call(ctx, paths.Socket(dir), req)
	if err != nil && resp.Error == "" {
		return resp, fmt.Errorf("cannot reach the Owlid daemon (is `owlid daemon` running?): %w", err)
	}
	return resp, err
}

func runMode(mode config.Mode) func([]string, io.Writer, io.Writer) int {
	return func(args []string, stdout, stderr io.Writer) int {
		if len(args) != 0 {
			fmt.Fprintf(stderr, "usage: owlid %s\n", mode)
			return ExitUsage
		}
		resp, err := callDaemon(ipc.Request{Type: ipc.TypeSetMode, Mode: mode})
		if err != nil {
			fmt.Fprintf(stderr, "owlid %s: %v\n", mode, err)
			return ExitError
		}
		printStatus(stdout, resp.Status)
		return ExitOK
	}
}

func runStatus(args []string, stdout, stderr io.Writer) int {
	resp, err := callDaemon(ipc.Request{Type: ipc.TypeStatus})
	if err != nil {
		fmt.Fprintf(stderr, "owlid status: %v\n", err)
		return ExitError
	}
	printStatus(stdout, resp.Status)
	return ExitOK
}

func printStatus(w io.Writer, s *ipc.Status) {
	if s == nil {
		return
	}
	notifier := s.Notifier
	if notifier == "" {
		notifier = "none (run `owlid notify setup`)"
	}
	fmt.Fprintf(w, "daemon:    running (owlid %s)\nmode:      %s\nnotifier:  %s\napprovals: %d open\n",
		s.Version, s.Mode, notifier, s.Open)
}

func runApprovals(args []string, stdout, stderr io.Writer) int {
	resp, err := callDaemon(ipc.Request{Type: ipc.TypeApprovals})
	if err != nil {
		fmt.Fprintf(stderr, "owlid approvals: %v\n", err)
		return ExitError
	}
	if len(resp.Approvals) == 0 {
		fmt.Fprintln(stdout, "no open approvals")
		return ExitOK
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tAGE\tSTATE\tTOOL\tTARGET\tRULE")
	for _, r := range resp.Approvals {
		state := "waiting"
		if r.Parked {
			state = "parked"
		}
		target := r.ToolCall.Normalized.Command
		if target == "" && len(r.ToolCall.Normalized.Paths) > 0 {
			target = r.ToolCall.Normalized.Paths[0]
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, time.Since(r.Created).Round(time.Second),
			state, r.ToolCall.Tool, truncate(target, 50), r.Hit.RuleID)
	}
	_ = tw.Flush()
	return ExitOK
}

func runResolve(approve bool) func([]string, io.Writer, io.Writer) int {
	verb := map[bool]string{true: "approve", false: "deny"}[approve]
	return func(args []string, stdout, stderr io.Writer) int {
		if len(args) != 1 {
			fmt.Fprintf(stderr, "usage: owlid %s <request-id>\n", verb)
			return ExitUsage
		}
		if _, err := callDaemon(ipc.Request{Type: ipc.TypeResolve, ID: args[0], Approve: approve}); err != nil {
			fmt.Fprintf(stderr, "owlid %s: %v\n", verb, err)
			return ExitError
		}
		fmt.Fprintf(stdout, "%sd %s\n", verb, args[0])
		return ExitOK
	}
}

const notifyUsage = `usage:
  owlid notify setup [--server https://ntfy.sh] [--token T]   create private topics and a signing secret
  owlid notify test                                           send a test notification
`

func runNotify(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, notifyUsage)
		return ExitUsage
	}
	dir, err := paths.Ensure()
	if err != nil {
		fmt.Fprintf(stderr, "owlid notify: %v\n", err)
		return ExitError
	}
	cfg, err := config.Load(dir)
	if err != nil {
		fmt.Fprintf(stderr, "owlid notify: %v\n", err)
		return ExitError
	}
	switch args[0] {
	case "setup":
		fs := flag.NewFlagSet("notify setup", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		server := fs.String("server", "https://ntfy.sh", "")
		token := fs.String("token", "", "")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			fmt.Fprint(stderr, notifyUsage)
			return ExitUsage
		}
		cfg.Ntfy = config.NewNtfy(*server, *token)
		if err := config.Save(dir, cfg); err != nil {
			fmt.Fprintf(stderr, "owlid notify: %v\n", err)
			return ExitError
		}
		fmt.Fprintf(stdout, `ntfy configured.

1. Install the ntfy app (Android, iOS) or open %[1]s in a browser.
2. Subscribe to this topic (keep it private; anyone with the name can read it):
     %[2]s   on server %[1]s
3. Restart the daemon, then run: owlid notify test
4. When you step away: owlid away    (back at the desk: owlid desk)
`, cfg.Ntfy.Server, cfg.Ntfy.Topic)
		return ExitOK
	case "test":
		if cfg.Ntfy == nil {
			fmt.Fprintln(stderr, "owlid notify: not configured; run `owlid notify setup` first")
			return ExitError
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := notify.NewNtfy(*cfg.Ntfy, hostname()).Test(ctx); err != nil {
			fmt.Fprintf(stderr, "owlid notify test: %v\n", err)
			return ExitError
		}
		fmt.Fprintf(stdout, "sent a test notification to topic %s\n", cfg.Ntfy.Topic)
		return ExitOK
	default:
		fmt.Fprint(stderr, notifyUsage)
		return ExitUsage
	}
}
