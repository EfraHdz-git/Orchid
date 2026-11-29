package cli

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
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
	why := "manual override; `owlid auto` follows your presence"
	if s.Setting == config.ModeAuto || s.Setting == "" {
		switch s.Presence {
		case event.PresenceUnknown:
			why = "auto: presence unknown on this system, so desk"
		default:
			why = fmt.Sprintf("auto: %s, idle %s; away after %s", s.Presence,
				time.Duration(s.IdleSeconds)*time.Second, time.Duration(s.AwayAfterSeconds)*time.Second)
		}
	}
	fmt.Fprintf(w, "daemon:    running (owlid %s)\nmode:      %s (%s)\nnotifier:  %s\napprovals: %d open\n",
		s.Version, s.Mode, why, notifier, s.Open)
	if s.Hub != "" {
		fmt.Fprintf(w, "hub:       %s\n", s.Hub)
	}
	for _, a := range s.Attention {
		fmt.Fprintf(w, "attention: [%s] %s\n", a.Kind, a.Summary)
	}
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
