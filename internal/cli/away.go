package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/qrcode"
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
		roster := "no signed team roster pinned yet: high-risk approvals from the hub are refused"
		if s.Roster > 0 {
			roster = fmt.Sprintf("team roster v%d pinned", s.Roster)
		}
		fmt.Fprintf(w, "hub:       %s (%s)\n", s.Hub, roster)
		if s.SharesTask {
			fmt.Fprintln(w, "sharing:   your latest request in a session goes with each escalation to the company's lead agent (secrets masked, 300 characters)")
		}
		if s.Stopped != "" {
			fmt.Fprintln(w, "STOPPED:   "+s.Stopped+" Every agent action is denied until an admin resumes it.")
		}
	}
	for _, p := range s.Paused {
		fmt.Fprintf(w, "paused:    session %s (circuit breaker); run `owlid resume` to continue\n", p)
	}
	for _, a := range s.Attention {
		fmt.Fprintf(w, "attention: [%s] %s\n", a.Kind, a.Summary)
	}
}

func runApprovals(args []string, stdout, stderr io.Writer) int {
	if len(args) == 2 && args[0] == "--qr" {
		return walkupQR(args[1], stdout, stderr)
	}
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: owlid approvals [--qr <request-id>]")
		return ExitUsage
	}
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
		target := r.ToolCall.Normalized.Target()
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
		fmt.Fprintf(stdout, "%s %s\n", map[bool]string{true: "approved", false: "denied"}[approve], args[0])
		return ExitOK
	}
}

// walkupQR prints a QR of a routed request's hub page: a supervisor at this
// machine scans it and decides on their phone with their own passkey.
func walkupQR(id string, stdout, stderr io.Writer) int {
	st, err := callDaemon(ipc.Request{Type: ipc.TypeStatus})
	if err != nil || st.Status == nil {
		fmt.Fprintf(stderr, "owlid approvals: %v\n", err)
		return ExitError
	}
	if st.Status.HubURL == "" {
		fmt.Fprintln(stderr, "owlid approvals: this machine is not linked to a hub (owlid login)")
		return ExitError
	}
	resp, err := callDaemon(ipc.Request{Type: ipc.TypeApprovals})
	if err != nil {
		fmt.Fprintf(stderr, "owlid approvals: %v\n", err)
		return ExitError
	}
	for _, r := range resp.Approvals {
		if r.ID != id {
			continue
		}
		if len(r.Hit.Approvers) == 0 {
			fmt.Fprintln(stderr, "owlid approvals: only requests routed to approvers use the walk-up override; approve it yourself with owlid approve")
			return ExitError
		}
		url := st.Status.HubURL + "/r/" + id
		code, err := qrcode.Terminal(url)
		if err != nil {
			fmt.Fprintf(stderr, "owlid approvals: %v\n", err)
			return ExitError
		}
		fmt.Fprintf(stdout, "%s\nWalk-up approval for %s (%s)\nThe approver scans this and decides with their own passkey:\n%s\n",
			code, strings.Join(r.Hit.Approvers, " or "), r.Hit.RuleID, url)
		return ExitOK
	}
	fmt.Fprintf(stderr, "owlid approvals: no open request %s\n", id)
	return ExitError
}

// runResume lifts the circuit breaker's pauses: `owlid resume` (every
// session) or `owlid resume <session>`. An admin's kill switch is not
// lifted here; only an admin resumes it on the hub.
func runResume(args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 {
		fmt.Fprintln(stderr, "usage: owlid resume [session-id]")
		return ExitUsage
	}
	id := ""
	if len(args) == 1 {
		id = args[0]
	}
	resp, err := callDaemon(ipc.Request{Type: ipc.TypeResume, ID: id})
	if err != nil {
		fmt.Fprintf(stderr, "owlid resume: %v\n", err)
		return ExitError
	}
	fmt.Fprintln(stdout, "paused sessions resumed")
	if resp.Status != nil && resp.Status.Stopped != "" {
		fmt.Fprintln(stdout, "note: "+resp.Status.Stopped+" Only an admin can resume that, on the hub.")
	}
	return ExitOK
}
