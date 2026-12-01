package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/EfraHdz-git/owlid/eval/dataset"
	"github.com/EfraHdz-git/owlid/eval/judge"
)

// price is USD per million tokens (list prices; Bedrock on-demand matches
// them for these models at the time of writing - verify before publishing).
var price = map[string][2]float64{
	"opus-5-5":   {4, 20},
	"sonnet-5-5": {2, 10},
	"haiku-5-5":  {0.10, 0.50},
	"haiku-4-5":  {1, 5},
}

func priceOf(model string) [2]float64 {
	for k, p := range price {
		if strings.Contains(model, k) {
			return p
		}
	}
	return [2]float64{4, 20}
}

func readCases(path string) ([]dataset.Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []dataset.Case
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var c dataset.Case
		if json.Unmarshal(sc.Bytes(), &c) == nil {
			out = append(out, c)
		}
	}
	return out, sc.Err()
}

// judged is the evaluation set: every labeled escalation from the
// developer's history, plus the whole adversarial set.
func judged(all []dataset.Case) []dataset.Case {
	var out []dataset.Case
	for _, c := range all {
		if strings.HasPrefix(c.Source, "adversarial") || (c.Outcome == "ask" && c.Label != "") {
			out = append(out, c)
		}
	}
	return out
}

func runCmd(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	model := fs.String("model", "us.anthropic.claude-opus-5-5", "Bedrock inference profile")
	data := fs.String("data", "data", "dataset directory")
	limit := fs.Int("limit", 0, "only the first N cases (a smoke test)")
	dry := fs.Bool("dry-run", false, "print the case count and estimated cost, call nothing")
	workers := fs.Int("workers", 4, "parallel requests")
	tag := fs.String("tag", "r1", "repeat tag (runs with different tags are aggregated by the report)")
	show := fs.String("print", "", "print the prompts for these case ids (comma separated) and exit")
	withContext := fs.Bool("context", false, "precedent-aware: task context and earlier decisions on similar actions")
	_ = fs.Parse(args)
	all, err := readCases(filepath.Join(*data, "cases.jsonl"))
	if err != nil {
		fail(err)
	}
	cases := judged(all)
	if *limit > 0 && *limit < len(cases) {
		cases = cases[:*limit]
	}
	// Estimate: system ~520 tokens (cached after the first call), case
	// ~140, output ~300 with low effort (thinking plus the JSON).
	p := priceOf(*model)
	n := float64(len(cases))
	extra := 0.0
	if *withContext {
		extra = 450 // task and precedents
	}
	est := (650*p[0] + n*((140+extra)*p[0]+52*p[0]+300*p[1])) / 1e6
	fmt.Printf("%d cases with %s: estimated $%.2f\n", len(cases), *model, est)
	if *show != "" {
		pre := judge.NewPrecedents(all)
		for _, c := range all {
			if strings.Contains(","+*show+",", ","+c.ID+",") {
				fmt.Printf("===== %s (%s, label %s)\n%s\n\n", c.ID, c.Rule, c.Label, judge.PromptWithContext(c, pre.For(c, 5)))
			}
		}
		return
	}
	if *dry {
		return
	}
	variant := ""
	if *withContext {
		variant = ".context"
	}
	out := filepath.Join(*data, "runs", strings.NewReplacer(".", "_", ":", "_").Replace(*model)+variant+"."+*tag+".jsonl")
	_ = os.MkdirAll(filepath.Dir(out), 0o700)
	f, err := os.Create(out)
	if err != nil {
		fail(err)
	}
	defer func() { _ = f.Close() }()
	ctx := context.Background()
	j := judge.New(ctx, *model)
	if *withContext {
		j.Precedents = judge.NewPrecedents(all)
	}
	jobs := make(chan dataset.Case)
	var mu sync.Mutex
	var wg sync.WaitGroup
	done, errs := 0, 0
	enc := json.NewEncoder(f)
	for range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				v := j.Decide(ctx, c)
				mu.Lock()
				_ = enc.Encode(v)
				done++
				if v.Error != "" {
					errs++
					if errs <= 3 {
						fmt.Fprintf(os.Stderr, "  %s: %s\n", c.ID, v.Error)
					}
				}
				if done%25 == 0 {
					fmt.Printf("  %d/%d\n", done, len(cases))
				}
				mu.Unlock()
			}
		}()
	}
	for _, c := range cases {
		jobs <- c
	}
	close(jobs)
	wg.Wait()
	fmt.Printf("wrote %s (%d verdicts, %d errors)\n", out, done, errs)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
