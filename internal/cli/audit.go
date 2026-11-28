package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

const auditUsage = `usage:
  owlid audit verify          check the hash chain and signatures of the local log
  owlid audit tail [-n 20]    show the most recent decisions
`

func runAudit(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, auditUsage)
		return ExitUsage
	}
	dir, err := paths.Dir()
	if err != nil {
		fmt.Fprintf(stderr, "owlid audit: %v\n", err)
		return ExitError
	}
	if _, err := os.Stat(paths.AuditDB(dir)); err != nil {
		// Read-only commands must not create state: report an empty log.
		if args[0] == "verify" {
			fmt.Fprintln(stdout, "ok: 0 entries (no audit log yet; the daemon creates it)")
			return ExitOK
		}
		if args[0] == "tail" {
			printRows(stdout, nil) // header only: consistent output for scripts
			return ExitOK
		}
	}
	store, err := audit.Open(paths.AuditDB(dir), nil)
	if err != nil {
		fmt.Fprintf(stderr, "owlid audit: %v\n", err)
		return ExitError
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	switch args[0] {
	case "verify":
		n, err := store.Verify(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "TAMPERED after %d valid entries: %v\n", n, err)
			return ExitError
		}
		fmt.Fprintf(stdout, "ok: %d entries, chain and signatures valid\n", n)
		return ExitOK
	case "tail":
		fs := flag.NewFlagSet("audit tail", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		n := fs.Int("n", 20, "")
		if err := fs.Parse(args[1:]); err != nil || *n < 1 {
			fmt.Fprint(stderr, auditUsage)
			return ExitUsage
		}
		rows, err := store.Rows(ctx, *n)
		if err != nil {
			fmt.Fprintf(stderr, "owlid audit: %v\n", err)
			return ExitError
		}
		printRows(stdout, rows)
		return ExitOK
	default:
		fmt.Fprint(stderr, auditUsage)
		return ExitUsage
	}
}

func printRows(w io.Writer, rows []audit.Row) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SEQ\tTIME\tOUTCOME\tTOOL\tTARGET\tRULE")
	for _, r := range rows {
		var e audit.Entry
		if err := json.Unmarshal([]byte(r.Body), &e); err != nil {
			fmt.Fprintf(tw, "%d\t?\t?\t?\tunreadable entry\t\n", r.Seq)
			continue
		}
		target := e.ToolCall.Normalized.Command
		if target == "" {
			target = strings.Join(append(e.ToolCall.Normalized.Paths, e.ToolCall.Normalized.URLs...), " ")
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", r.Seq, e.Time.Local().Format("01-02 15:04:05"),
			e.Decision.Outcome, e.ToolCall.Tool, truncate(target, 60), e.Decision.RuleID)
	}
	_ = tw.Flush()
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}
