package policy

import (
	"path"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Command is one simple command found in a shell string, after unwrapping
// transparent wrappers (env, timeout, xargs, ...) and nested shells (bash -c).
type Command struct {
	Text    string // source text, for display
	Program string // base name of argv[0], without .exe
	Args    []Arg  // argv[1:]
	Paths   []string
	// RedirectOnly marks a pseudo-command that carries only a statement's
	// redirection targets (for example the "/dev/sda" in "ls > /dev/sda").
	RedirectOnly bool
	// Opaque explains why the command cannot be analyzed statically. Opaque
	// commands always escalate.
	Opaque string
}

// Arg is one argument. Value is meaningful only when Literal is true.
type Arg struct {
	Value   string
	Literal bool
}

const maxShellDepth = 4

// AnalyzeShell splits a shell string into every simple command it would run,
// including commands inside pipelines, lists, subshells, functions, command
// substitutions, eval and nested "sh -c" strings.
func AnalyzeShell(src string) []Command {
	return analyze(src, 0)
}

func analyze(src string, depth int) []Command {
	if depth > maxShellDepth {
		return []Command{opaque(src, "shell nesting is too deep to analyze")}
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return []Command{opaque(src, "cannot parse shell: "+err.Error())}
	}
	var out []Command
	syntax.Walk(file, func(n syntax.Node) bool {
		st, ok := n.(*syntax.Stmt)
		if !ok {
			return true
		}
		if targets := redirectTargets(st); len(targets) > 0 {
			out = append(out, Command{Text: printNode(st), RedirectOnly: true, Paths: targets})
		}
		if call, ok := st.Cmd.(*syntax.CallExpr); ok && len(call.Args) > 0 {
			args := make([]Arg, len(call.Args))
			for i, w := range call.Args {
				args[i] = wordArg(w)
			}
			out = append(out, expand(printNode(call), args, depth)...)
		}
		return true
	})
	return out
}

// Wrappers whose real work is the command they run.
var transparentWrappers = map[string]map[string]bool{
	"env":     flagSet("-u", "--unset", "-C", "--chdir"),
	"nohup":   flagSet(),
	"time":    flagSet("-f", "-o"),
	"nice":    flagSet("-n"),
	"timeout": flagSet("-s", "--signal", "-k", "--kill-after"),
	"command": flagSet(),
	"exec":    flagSet("-a"),
	"xargs":   flagSet("-n", "-I", "-L", "-P", "-d", "-s", "-E", "-a"),
	"stdbuf":  flagSet("-i", "-o", "-e"),
}

// Wrappers that matter on their own (privilege) and also run a command.
var privilegeWrappers = map[string]map[string]bool{
	"sudo": flagSet("-u", "-g", "-p", "-C", "-D", "-U", "-r", "-t", "-T", "-h"),
	"doas": flagSet("-u", "-C"),
}

var posixShells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}

func expand(text string, args []Arg, depth int) []Command {
	if !args[0].Literal {
		return []Command{opaque(text, "the command name is computed at run time")}
	}
	prog := programName(args[0].Value)
	cmd := newCommand(text, prog, args[1:])

	if flags, ok := transparentWrappers[prog]; ok {
		return unwrap(cmd, args[1:], flags, prog, depth, false)
	}
	if flags, ok := privilegeWrappers[prog]; ok {
		return unwrap(cmd, args[1:], flags, prog, depth, true)
	}
	switch {
	case posixShells[prog]:
		return expandShell(cmd, args[1:], depth)
	case prog == "eval":
		src, ok := joinLiteral(args[1:])
		if !ok {
			return []Command{opaque(text, "eval of a value computed at run time")}
		}
		return analyze(src, depth+1)
	case prog == "pwsh" || prog == "powershell":
		for _, a := range args[1:] {
			if v := strings.ToLower(a.Value); v == "-c" || v == "-command" || v == "-encodedcommand" || v == "-e" {
				return []Command{opaque(text, "PowerShell command strings are not analyzed yet")}
			}
		}
	}
	return []Command{cmd}
}

func unwrap(cmd Command, rest []Arg, valueFlags map[string]bool, prog string, depth int, keepWrapper bool) []Command {
	inner, ok := skipWrapperArgs(prog, rest, valueFlags)
	if !ok {
		return []Command{opaque(cmd.Text, prog+" options cannot be analyzed statically")}
	}
	if len(inner) == 0 {
		return []Command{cmd} // bare wrapper, e.g. "env" printing the environment
	}
	out := expand(joinText(inner), inner, depth)
	if keepWrapper {
		wrapper := cmd
		wrapper.Args, wrapper.Paths = nil, nil
		out = append([]Command{wrapper}, out...)
	}
	return out
}

func skipWrapperArgs(prog string, args []Arg, valueFlags map[string]bool) ([]Arg, bool) {
	positional := 0
	if prog == "timeout" {
		positional = 1 // the duration
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !a.Literal {
			if positional > 0 {
				positional--
				continue
			}
			return args[i:], true
		}
		switch {
		case a.Value == "--":
			return args[i+1:], true
		case prog == "env" && (a.Value == "-S" || strings.HasPrefix(a.Value, "--split-string")):
			return nil, false
		case strings.HasPrefix(a.Value, "-") && a.Value != "-":
			if valueFlags[a.Value] {
				i++
			}
		case prog == "env" && strings.Contains(a.Value, "="):
			// NAME=value assignment
		case positional > 0:
			positional--
		default:
			return args[i:], true
		}
	}
	return nil, true
}

func expandShell(cmd Command, args []Arg, depth int) []Command {
	for i, a := range args {
		if !a.Literal || !isShortFlagCluster(a.Value) || !strings.Contains(a.Value, "c") {
			continue
		}
		if i+1 >= len(args) {
			return []Command{opaque(cmd.Text, "shell -c without a command")}
		}
		script := args[i+1]
		if !script.Literal {
			return []Command{opaque(cmd.Text, "shell -c with a command computed at run time")}
		}
		return analyze(script.Value, depth+1)
	}
	for _, a := range args {
		if !a.Literal || !strings.HasPrefix(a.Value, "-") {
			return []Command{cmd} // runs a script file; rules decide on the shell program
		}
	}
	return []Command{opaque(cmd.Text, "shell reads its script from standard input")}
}

func newCommand(text, prog string, args []Arg) Command {
	c := Command{Text: text, Program: prog, Args: args}
	for _, a := range args {
		if !a.Literal || a.Value == "" {
			continue
		}
		v := a.Value
		if strings.HasPrefix(v, "-") {
			_, val, ok := strings.Cut(v, "=")
			if !ok || val == "" {
				continue
			}
			v = val
		}
		c.Paths = append(c.Paths, v)
	}
	return c
}

func opaque(text, reason string) Command {
	return Command{Text: text, Opaque: reason}
}

func programName(v string) string {
	base := path.Base(strings.ReplaceAll(v, `\`, "/"))
	if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".exe") {
		base = base[:len(base)-4]
	}
	return base
}

func isShortFlagCluster(v string) bool {
	return len(v) > 1 && v[0] == '-' && v[1] != '-'
}

// wordArg resolves a word to its literal value when it contains no
// expansions. Backslash escapes are removed so "--for\ce" is seen as "--force".
func wordArg(w *syntax.Word) Arg {
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(unescape(p.Value))
		case *syntax.SglQuoted:
			if p.Dollar {
				return Arg{}
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				lit, ok := q.(*syntax.Lit)
				if !ok {
					return Arg{}
				}
				b.WriteString(unescape(lit.Value))
			}
		default:
			return Arg{}
		}
	}
	return Arg{Value: b.String(), Literal: true}
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func redirectTargets(st *syntax.Stmt) []string {
	var out []string
	for _, r := range st.Redirs {
		switch r.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrIn, syntax.RdrInOut, syntax.RdrClob,
			syntax.AppClob, syntax.RdrAll, syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob:
			if r.Word == nil {
				continue
			}
			if a := wordArg(r.Word); a.Literal && a.Value != "" {
				out = append(out, a.Value)
			}
		}
	}
	return out
}

func joinLiteral(args []Arg) (string, bool) {
	parts := make([]string, len(args))
	for i, a := range args {
		if !a.Literal {
			return "", false
		}
		parts[i] = a.Value
	}
	return strings.Join(parts, " "), true
}

func joinText(args []Arg) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = a.Value
		if !a.Literal {
			parts[i] = "$?"
		}
	}
	return strings.Join(parts, " ")
}

func printNode(n syntax.Node) string {
	var b strings.Builder
	if err := syntax.NewPrinter(syntax.SingleLine(true)).Print(&b, n); err != nil {
		return ""
	}
	return strings.TrimSpace(b.String())
}

func flagSet(flags ...string) map[string]bool {
	m := make(map[string]bool, len(flags))
	for _, f := range flags {
		m[f] = true
	}
	return m
}
