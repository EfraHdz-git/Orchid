package policy

import (
	"slices"
	"strings"
	"testing"
)

// lastCommand analyzes src and returns the last non-redirect command.
func lastCommand(t *testing.T, src string) Command {
	t.Helper()
	cmds := AnalyzeShell(src)
	for i := len(cmds) - 1; i >= 0; i-- {
		if !cmds[i].RedirectOnly {
			return cmds[i]
		}
	}
	t.Fatalf("%q: no command in %+v", src, cmds)
	return Command{}
}

func TestWordResolution(t *testing.T) {
	cases := []struct {
		src  string
		want []Arg // argv[1:]
	}{
		{`x a{b,c}d`, []Arg{{Value: "abd", Literal: true, Pattern: "abd", NotFlag: true}, {Value: "acd", Literal: true, Pattern: "acd", NotFlag: true}}},
		{`x $'a\tb'`, []Arg{{Value: "a\tb", Literal: true, Pattern: "a\tb", NotFlag: true}}},
		{`x ""`, []Arg{{Literal: true}}},
		{`E=; x $E`, nil}, // an empty unquoted expansion is no argument at all
		{`V="-a  -b"; x $V`, []Arg{{Value: "-a", Literal: true, Pattern: "-a"}, {Value: "-b", Literal: true, Pattern: "-b"}}},
		{`V="-a  -b"; x "$V"`, []Arg{{Value: "-a  -b", Literal: true, Pattern: "-a  -b"}}},
		{`x *.go`, []Arg{{Value: "*.go", Literal: true, Glob: true, Pattern: "*.go", NotFlag: true}}},
		{`x '*.go'`, []Arg{{Value: "*.go", Literal: true, Pattern: "*.go", NotFlag: true}}},
		{`x \*.go`, []Arg{{Value: "*.go", Literal: true, Pattern: "*.go", NotFlag: true}}},
		{`x [ab]`, []Arg{{Value: "[ab]", Literal: true, Glob: true, Pattern: "[ab]", NotFlag: true}}},
		{`x [`, []Arg{{Value: "[", Literal: true, Pattern: "[", NotFlag: true}}},
		{`x $Y`, []Arg{{Pattern: "*", Unknown: true}}},
		{`x "$TMPDIR/a"`, []Arg{{Pattern: "*/a", Unknown: true, NotFlag: true}}},
		{`x $TMPDIR`, []Arg{{Pattern: "*", Unknown: true}}},
		{`x "$USERPROFILE"`, []Arg{{Value: "~", Literal: true, Pattern: "~", NotFlag: true}}},
		{`USERPROFILE=$(p); x "$USERPROFILE"`, []Arg{{Pattern: "*", Unknown: true, NotFlag: true}}},
		{`x "$HOME/a"`, []Arg{{Value: "~/a", Literal: true, Pattern: "~/a", NotFlag: true}}},
		{`x "$PWD/a"`, []Arg{{Value: "./a", Literal: true, Pattern: "./a", NotFlag: true}}},
		{`HOME=/h; x "$HOME/a"`, []Arg{{Value: "/h/a", Literal: true, Pattern: "/h/a", NotFlag: true}}},
		{`x "a$Y"`, []Arg{{Pattern: "a*", Unknown: true, NotFlag: true}}},
		{`x --o=$Y`, []Arg{{Pattern: "--o=*", Unknown: true}}},
		{`x ${Y:-a}`, []Arg{{Pattern: "*", Unknown: true}}},
	}
	for _, c := range cases {
		got := lastCommand(t, c.src)
		if c.want == nil && len(got.Args) == 0 {
			continue
		}
		if !slices.Equal(got.Args, c.want) {
			t.Errorf("%q:\n got  %+v\n want %+v", c.src, got.Args, c.want)
		}
	}
}

func TestConstantPropagationLimits(t *testing.T) {
	// Each script assigns F=.env at top level, then does something that
	// makes the value untrustworthy; cat must not see a literal ".env".
	for _, src := range []string{
		`F=.env; read F; cat $F`,
		`F=.env; F+=x; cat $F`,
		`F=.env; (F=ok); cat $F`,
		`F=.env; true && F=ok; cat $F`,
		`F=.env; declare -n F=G; cat $F`,
		`F=.env; eval "F=ok"; cat $F`,
		`F=.env; : $((1+1)); cat $F`,
		`F=.env; unset F; cat $F`,
		`F=$(echo .env); cat $F`,
	} {
		c := lastCommand(t, src)
		if c.Program != "cat" || len(c.Args) != 1 || c.Args[0].Literal {
			t.Errorf("%q: cat args %+v, want one run-time argument", src, c.Args)
		}
	}
	// A prefix assignment does not set the shell variable (and makes it untracked).
	if c := lastCommand(t, `F=a; F=b x $F`); c.Args[0].Value == "b" {
		t.Errorf("prefix assignment leaked: %+v", c.Args)
	}
}

func TestCdTracking(t *testing.T) {
	cases := map[string]string{
		"cd sub && cat f":          "sub/f",
		"cd /etc; cat f":           "/etc/f",
		"cd ~/x && cd y && cat f":  "~/x/y/f",
		"cd; cat f":                "~/f",
		"(cd /etc); cat f":         "f",
		"echo $(cd /etc); cat f":   "f",
		"cd /etc; cd -; cat f":     "f",
		`cd "$D"; cat f`:           "f",
		"cd -P /etc && cat /abs/f": "/abs/f",
	}
	for src, want := range cases {
		if got := lastCommand(t, src).Paths; !slices.Equal(got, []string{want}) {
			t.Errorf("%q: paths %v, want [%s]", src, got, want)
		}
	}
}

func TestXargsInput(t *testing.T) {
	cases := map[string][]string{
		"echo a -r | xargs rm":      {"a", "-r"},
		"echo -n a | xargs cat":     {"a"},
		`printf 'a\nb' | xargs cat`: {"a", "b"},
	}
	for src, want := range cases {
		var got []string
		for _, a := range lastCommand(t, src).Args {
			got = append(got, a.Value)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: args %q, want %q", src, got, want)
		}
	}
	for _, src := range []string{"cat list | xargs rm", "xargs rm < list", "echo $X | xargs rm"} {
		args := lastCommand(t, src).Args
		if len(args) != 1 || args[0].Literal || args[0].NotFlag {
			t.Errorf("%q: want one run-time argument that may be a flag, got %+v", src, args)
		}
	}
}

func TestOpaqueReasons(t *testing.T) {
	cases := map[string]string{
		"python3":                   "standard input",
		"node - < x.js":             "standard input",
		"ruby -w":                   "standard input",
		"PAGER='sh -c x' git log":   "PAGER",
		"GOFLAGS=-toolexec=x go vt": "GOFLAGS",
		"declare -x DYLD_X=1":       "DYLD_X",
		"npm_config_script_shell=x": "npm_config_script_shell",
		"x {1..5000}":               "brace expansion",
		"$(echo rm) -rf x":          "computed at run time",
		"npm exec $X":               "run time",
		"bun exec $X":               "run time",
		"sed $S f":                  "sed script",
		`awk "$P" f`:                "awk program",
		"sed -f s.sed f":            "sed script",
	}
	for src, want := range cases {
		found := false
		for _, c := range AnalyzeShell(src) {
			found = found || (c.Opaque != "" && strings.Contains(c.Opaque, want))
		}
		if !found {
			t.Errorf("%q: no opaque command mentioning %q in %+v", src, want, AnalyzeShell(src))
		}
	}
	for _, src := range []string{"python3 x.py", "node --test", "perl -ne 'print' f", "php -r 'echo 1;'",
		"EDITOR=vim git commit", "GOFLAGS=-mod=mod go build", "awk -f p.awk f", "sed -e p -e d f", "x {1..50}"} {
		for _, c := range AnalyzeShell(src) {
			if c.Opaque != "" {
				t.Errorf("%q: unexpected opaque %q", src, c.Opaque)
			}
		}
	}
}

func TestSedScriptRisky(t *testing.T) {
	risky := []string{"e", "1e date", "s/a/b/e", "s/a/b/gw out", "w out", "/x/w out", "r f", "R f", "W f",
		"s|a|b|e", `\%x%e`, "y", "s", "1{e x\n}", "K"}
	safe := []string{"p", "1,10p", "s/a/b/g", "s/e/w/", "/e/d", "y/ew/we/", "$!N;P;D", "1i hello e", "a text w",
		"s/a/b/2", "0~3d", "/start/,/end/{s/x/y/;p}", ":a;N;ba", "# e comment\np", "s/a/b/I", "l 5", "q 3", "="}
	for _, s := range risky {
		if !sedScriptRisky(s) {
			t.Errorf("%q: want risky", s)
		}
	}
	for _, s := range safe {
		if sedScriptRisky(s) {
			t.Errorf("%q: want safe", s)
		}
	}
}

func TestAwkProgramRisky(t *testing.T) {
	risky := []string{`BEGIN{system("x")}`, `{print | "sh"}`, `{"date" | getline d}`, `{getline < ".env"}`, `@load "x"`}
	safe := []string{`{print $1}`, `$3 > 5 {print}`, `$1 == "a|b" {print}`, `NR==1 || NR==2`, `{printf "%s\n", $2}`}
	for _, p := range risky {
		if !awkProgramRisky(p) {
			t.Errorf("%q: want risky", p)
		}
	}
	for _, p := range safe {
		if awkProgramRisky(p) {
			t.Errorf("%q: want safe", p)
		}
	}
}
