package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

const policyUsage = `usage:
  owlid policy test [flags] <shell command>   decide a shell command
  owlid policy test [flags] --read <path>     decide a file read
  owlid policy test [flags] --write <path>    decide a file write
  owlid policy check [file ...]               validate policy files (default: user and repo layers)

flags for test:
  --cwd <dir>       working directory to evaluate in (default: current)
  --policy <file>   extra policy layer, applied last (repeatable)
  --json            machine-readable output
`

func runPolicy(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, policyUsage)
		return ExitUsage
	}
	switch args[0] {
	case "test":
		return runPolicyTest(args[1:], stdout, stderr)
	case "check":
		return runPolicyCheck(args[1:], stdout, stderr)
	default:
		fmt.Fprint(stderr, policyUsage)
		return ExitUsage
	}
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func runPolicyTest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("policy test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cwd, _ := os.Getwd()
	var extra stringList
	fs.StringVar(&cwd, "cwd", cwd, "")
	fs.Var(&extra, "policy", "")
	read := fs.String("read", "", "")
	write := fs.String("write", "", "")
	asJSON := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stderr, "owlid policy test: %v\n\n%s", err, policyUsage)
		return ExitUsage
	}

	tc := &event.ToolCall{Cwd: cwd}
	switch {
	case *read != "":
		tc.Tool, tc.Kind, tc.Normalized.Paths = "Read", event.KindFileRead, []string{*read}
	case *write != "":
		tc.Tool, tc.Kind, tc.Normalized.Paths = "Write", event.KindFileWrite, []string{*write}
	case fs.NArg() > 0:
		tc.Tool, tc.Kind, tc.Normalized.Command = "Bash", event.KindShell, strings.Join(fs.Args(), " ")
	default:
		fmt.Fprint(stderr, policyUsage)
		return ExitUsage
	}

	p, err := loadPolicy(cwd, extra)
	if err != nil {
		fmt.Fprintf(stderr, "owlid policy test: %v\n", err)
		return ExitError
	}
	v := policy.NewEvaluator(p).Evaluate(tc)
	if *asJSON {
		if err := json.NewEncoder(stdout).Encode(v); err != nil {
			fmt.Fprintf(stderr, "owlid policy test: %v\n", err)
			return ExitError
		}
		return ExitOK
	}
	printVerdict(stdout, v)
	return ExitOK
}

func runPolicyCheck(files []string, stdout, stderr io.Writer) int {
	if len(files) == 0 {
		cwd, _ := os.Getwd()
		user, err := policy.UserPath()
		if err == nil {
			files = append(files, user)
		}
		files = append(files, policy.RepoPath(cwd))
	}
	layers := []*policy.File{policy.Builtin()}
	failed := false
	for _, path := range files {
		f, err := policy.LoadFile(path)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "invalid  %s\n%v\n", path, err)
			failed = true
		case f == nil:
			fmt.Fprintf(stdout, "absent   %s\n", path)
		default:
			fmt.Fprintf(stdout, "ok       %s (%d rules)\n", path, len(f.Rules))
			layers = append(layers, f)
		}
	}
	if _, err := policy.Merge(layers...); err != nil {
		fmt.Fprintf(stderr, "merge failed: %v\n", err)
		failed = true
	}
	if failed {
		return ExitError
	}
	return ExitOK
}

// loadPolicy merges built-in, user, repo and any extra layers.
func loadPolicy(cwd string, extra []string) (*policy.Policy, error) {
	var paths []string
	if user, err := policy.UserPath(); err == nil {
		paths = append(paths, user)
	}
	paths = append(paths, policy.RepoPath(cwd))
	return policy.Load(append(paths, extra...)...)
}

func printVerdict(w io.Writer, v policy.Verdict) {
	fmt.Fprintf(w, "decision: %s (tier %s, %s)\n", v.Decision, v.Tier, ruleLabel(v.Hit))
	if v.Message != "" {
		fmt.Fprintf(w, "reason:   %s\n", v.Message)
	}
	if len(v.Commands) < 2 {
		return
	}
	fmt.Fprintln(w, "commands:")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range v.Commands {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", c.Decision, c.Command, ruleLabel(c.Hit))
	}
	_ = tw.Flush() // write errors on our own stdout are not actionable
}

func ruleLabel(h policy.Hit) string {
	if h.RuleID == "" {
		return "policy default"
	}
	return "rule " + h.RuleID
}
