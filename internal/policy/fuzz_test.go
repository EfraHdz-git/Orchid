package policy

import (
	"testing"
	"time"
	"unicode/utf8"
)

// FuzzAnalyzeShell checks that shell analysis and evaluation never panic,
// always finish, and keep their structural invariants on arbitrary input.
// Run longer with: go test ./internal/policy -run '^$' -fuzz FuzzAnalyzeShell -fuzztime 30s
func FuzzAnalyzeShell(f *testing.F) {
	for _, c := range evasionCorpus {
		f.Add(c.cmd)
	}
	for _, s := range []string{"", "ls", "a=(1 2); ${a[@]}", "cat <<EOF\n$(x)\nEOF", "{a,{b,c}}{1..3}",
		"f() { f; }; f", "eval eval eval eval eval x", `bash -c 'bash -c "bash -c \"sh -c x\""'`,
		"x=$'\\x00'; $x", "cd ../../..; cat ../../.env", "echo ${!x} ${#x} ${x:1:2} ${x/a/b}",
		"case $x in a) rm -rf y;; esac", "[[ $x =~ a|b ]] && sed -n p", "coproc x { y; }", "a | xargs -I{} sh -c '{}'"} {
		f.Add(s)
	}
	ev := &Evaluator{policy: mustMergeBuiltin(f), home: "/home/dev"}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 4096 {
			return // keep each input cheap; depth and size limits are tested elsewhere
		}
		start := time.Now()
		cmds := AnalyzeShell(src)
		for _, c := range cmds {
			switch {
			case c.Opaque != "":
				if c.Program != "" || len(c.Args) != 0 {
					t.Fatalf("%q: opaque command carries a program: %+v", src, c)
				}
			case c.RedirectOnly:
				if len(c.Paths)+len(c.Globs) == 0 && !c.WritesUnknown { // an unknown write target (> $OUT) is meaningful
					t.Fatalf("%q: empty redirect entry", src)
				}
			case c.Program == "" && utf8.ValidString(src):
				t.Fatalf("%q: command without a program: %+v", src, c)
			}
			for _, a := range c.Args {
				if !a.Literal && a.Value != "" {
					t.Fatalf("%q: run-time argument with a value: %+v", src, a)
				}
			}
		}
		v := ev.Evaluate(shellCall(src))
		if !v.Decision.valid() || !v.Tier.Valid() {
			t.Fatalf("%q: invalid verdict %+v", src, v.Hit)
		}
		if len(cmds) > 0 && len(v.Commands) != len(cmds) {
			t.Fatalf("%q: %d commands analyzed, %d evaluated", src, len(cmds), len(v.Commands))
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("%q: took %v", src, d)
		}
	})
}

func mustMergeBuiltin(f *testing.F) *Policy {
	f.Helper()
	p, err := Merge(Builtin())
	if err != nil {
		f.Fatal(err)
	}
	return p
}
