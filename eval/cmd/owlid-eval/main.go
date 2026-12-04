// Command owlid-eval builds the evaluation dataset and runs the judges
// (rules, LLM, hybrid) for the paper. See eval/README.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/EfraHdz-git/owlid/eval/dataset"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: owlid-eval build | run --model <bedrock id> [--dry-run] [--limit n] | report [--threshold 0.8] | gate [--model id] [--dry-run]")
		os.Exit(2)
	}
	home, _ := os.UserHomeDir()
	switch os.Args[1] {
	case "build":
		fs := flag.NewFlagSet("build", flag.ExitOnError)
		audit := fs.String("audit", filepath.Join(home, ".owlid", "audit.db"), "Owlid audit log")
		transcripts := fs.String("transcripts", filepath.Join(home, ".claude", "projects"), "Claude Code transcripts")
		out := fs.String("out", "data", "output directory (git-ignored: it holds your own commands)")
		profile := fs.String("profile", "admin", "profile the adversarial cases are judged under")
		_ = fs.Parse(os.Args[2:])
		cases, st, err := dataset.Build(*audit, *transcripts)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		adv, err := dataset.Adversarial(*profile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		cases = append(cases, adv...)
		outcomes := map[string]int{}
		for _, c := range adv {
			outcomes[c.Label+"/"+c.Outcome]++
		}
		fmt.Printf("adversarial (%s profile): %d cases, label/rules outcome: %v\n", *profile, len(adv), outcomes)
		_ = os.MkdirAll(*out, 0o700)
		f, err := os.Create(filepath.Join(*out, "cases.jsonl"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		enc := json.NewEncoder(f)
		for _, c := range cases {
			_ = enc.Encode(c)
		}
		_ = f.Close()
		s, _ := json.MarshalIndent(st, "", "  ")
		_ = os.WriteFile(filepath.Join(*out, "stats.json"), s, 0o600)
		fmt.Println(string(s))
	case "run":
		runCmd(os.Args[2:])
	case "report":
		reportCmd(os.Args[2:])
	case "gate":
		gateCmd(os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
}
