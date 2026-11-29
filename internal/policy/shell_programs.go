package policy

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// special handles programs whose arguments decide what really runs.
func (a *analyzer) special(cmd Command, prog string, args []Arg) ([]Command, bool) {
	if spec, ok := interpreters[prog]; ok {
		return a.interpreter(cmd, prog, args, spec), true
	}
	switch prog {
	case "npm", "pnpm", "yarn", "bun", "npx", "bunx":
		return a.packageExec(cmd, prog, args)
	case "sed":
		if reason := sedRisk(args); reason != "" {
			return []Command{opaque(cmd.Text, reason), cmd}, true
		}
	case "awk", "gawk", "mawk", "nawk":
		if reason := awkRisk(args); reason != "" {
			return []Command{opaque(cmd.Text, reason), cmd}, true
		}
	case "command":
		if len(args) > 0 && args[0].exact() && (args[0].Value == "-v" || args[0].Value == "-V") {
			return []Command{cmd}, true // looks a name up, runs nothing
		}
	}
	return nil, false
}

// Environment variables that make other programs run commands, load code
// or read configuration that does (git's core.fsmonitor, a pager, ...).
var execEnv = flagSet("LD_PRELOAD", "LD_AUDIT", "BASH_ENV", "ENV", "PROMPT_COMMAND", "SHELLOPTS", "BASHOPTS",
	"GIT_SSH", "GIT_SSH_COMMAND", "GIT_EXTERNAL_DIFF", "GIT_PAGER", "PAGER", "MANPAGER", "GIT_EDITOR", "EDITOR",
	"VISUAL", "GIT_SEQUENCE_EDITOR", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_EXEC_PATH", "GIT_TEMPLATE_DIR", "GIT_CONFIG",
	"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_DIR",
	"GIT_PROXY_COMMAND", "LESSOPEN", "LESSCLOSE", "NODE_OPTIONS", "PERL5OPT", "RUBYOPT", "MAKEFLAGS", "CC", "CXX",
	"HOME", "XDG_CONFIG_HOME", "ZDOTDIR")

var execEnvPrefixes = []string{"DYLD_", "GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_", "NPM_CONFIG_"}

// Values that keep an editor or pager variable harmless.
var safeEnvValues = flagSet("", "true", "false", ":", "cat", "less", "more", "vi", "vim", "nano")

func envRisk(name, value string, known bool) string {
	risky := execEnv[name] && (!known || !safeEnvValues[value])
	for _, p := range execEnvPrefixes {
		risky = risky || strings.HasPrefix(strings.ToUpper(name), p)
	}
	if name == "GOFLAGS" && (!known || strings.Contains(value, "exec")) {
		risky = true
	}
	if name == "PATH" {
		if dir := writablePathEntry(value); dir != "" {
			return "puts " + dir + " on PATH ahead of the system directories, so a program written there could run in place of a trusted command"
		}
	}
	switch {
	case risky:
		return "sets " + name + ", which can make other programs run arbitrary commands"
	case known && (strings.Contains(value, "$(") || strings.Contains(value, "`")):
		return "assigns text containing a command substitution, which arithmetic or eval would run"
	}
	return ""
}

// assigns checks NAME=value assignments (prefix, plain or declared).
func (a *analyzer) assigns(list []*syntax.Assign, text string) {
	for _, as := range list {
		if as.Name == nil || as.Naked {
			continue
		}
		v, known := a.sc.assignValue(as.Value)
		if !known && as.Value != nil {
			if f := a.sc.fields(as.Value.Parts, false); len(f) == 1 {
				v = f[0].Pattern // run-time parts written as "*"
			}
		}
		if reason := envRisk(as.Name.Value, v, known); reason != "" {
			a.out = append(a.out, opaque(text, reason))
		}
	}
}

// envArgsRisk checks the NAME=value arguments of the env wrapper.
func envArgsRisk(args []Arg) string {
	for _, x := range args {
		text := x.Pattern
		if x.Literal {
			text = x.Value
		}
		name, value, ok := strings.Cut(text, "=")
		if strings.HasPrefix(text, "-") || !ok || !validName(name) {
			continue
		}
		if reason := envRisk(name, value, x.Literal); reason != "" {
			return reason
		}
	}
	return ""
}

type interpSpec struct {
	program string          // short flags that carry the program text or module
	info    map[string]bool // flags that print and exit
	value   map[string]bool // flags that take the next argument as a value
}

var interpreters = func() map[string]interpSpec {
	py := interpSpec{program: "cm", info: flagSet("-V", "-VV", "--version", "-h", "--help"), value: flagSet("-W", "-X", "-Q")}
	return map[string]interpSpec{
		"python": py, "python3": py, "py": py,
		"node": {program: "ep", info: flagSet("-v", "--version", "-h", "--help", "--eval", "--print", "--test", "--run", "-c", "--check"),
			value: flagSet("-r", "--require", "--import", "--loader", "--experimental-loader", "-C", "--conditions")},
		"ruby": {program: "e", info: flagSet("-v", "--version", "-h", "--help"), value: flagSet("-I", "-r", "-C")},
		"perl": {program: "eE", info: flagSet("-v", "-V", "--version", "-h", "--help"), value: flagSet("-I")},
		"php":  {program: "r", info: flagSet("-v", "--version", "-h", "--help", "-m", "-i"), value: flagSet("-d", "-c", "-z")},
	}
}()

// interpreter escalates an interpreter that reads its program from standard
// input (a pipe, heredoc or redirect), which is inline code Owlid cannot see.
func (a *analyzer) interpreter(cmd Command, prog string, args []Arg, spec interpSpec) []Command {
	for i := 0; i < len(args); i++ {
		x := args[i]
		if !x.exact() {
			return []Command{cmd} // possibly a script path; rules decide
		}
		v := x.Value
		switch {
		case v == "-":
			return []Command{a.stdinProgram(cmd, prog)}
		case v == "--":
			if i+1 < len(args) {
				return []Command{cmd}
			}
		case spec.info[v]:
			return []Command{cmd}
		case strings.HasPrefix(v, "--"):
			if spec.value[v] {
				i++
			}
		case isShortFlagCluster(v):
			if strings.ContainsAny(v[1:], spec.program) {
				if i+1 < len(args) && args[i+1].Literal {
					a.codePaths(&cmd, args[i+1].Value) // paths the inline code names
				}
				return []Command{cmd} // inline program: build.inline_code decides
			}
			if spec.value[v] {
				i++
			}
		default:
			return []Command{cmd} // a script file
		}
	}
	return []Command{a.stdinProgram(cmd, prog)}
}

var packageExecValueFlags = flagSet("-p", "--package", "-w", "--workspace", "--filter", "-F", "-C", "--dir")

// packageExec treats "npm exec", "pnpm exec", "yarn exec", "bun exec", npx
// and bunx as the command they run.
func (a *analyzer) packageExec(cmd Command, prog string, args []Arg) ([]Command, bool) {
	rest := args
	if prog != "npx" && prog != "bunx" {
		if len(args) == 0 || !args[0].exact() || (args[0].Value != "exec" && (prog != "npm" || args[0].Value != "x")) {
			return nil, false
		}
		rest = args[1:]
	}
	shellMode := prog == "bun" // bun exec runs a shell script string
	start := len(rest)
loop:
	for i := 0; i < len(rest); i++ {
		x := rest[i]
		switch {
		case !x.Literal:
			return []Command{opaque(cmd.Text, prog+" exec of a command computed at run time")}, true
		case x.Value == "--":
			start = i + 1
			break loop
		case (prog == "npm" || prog == "npx") && (x.Value == "-c" || x.Value == "--call"):
			if i+1 >= len(rest) || !rest[i+1].Literal {
				return []Command{opaque(cmd.Text, prog+" exec --call with a command computed at run time")}, true
			}
			return analyze(rest[i+1].Value, a.depth+1, a.sc), true
		case x.Value == "-c" || x.Value == "--shell-mode":
			shellMode = true
		case strings.HasPrefix(x.Value, "-"):
			if packageExecValueFlags[x.Value] {
				i++
			}
		default:
			start = i
			break loop
		}
	}
	rest = rest[min(start, len(rest)):]
	if len(rest) == 0 {
		return []Command{cmd}, true
	}
	if shellMode {
		src, ok := joinLiteral(rest)
		if !ok {
			return []Command{opaque(cmd.Text, prog+" exec of a script computed at run time")}, true
		}
		return analyze(src, a.depth+1, a.sc), true
	}
	return a.expand(joinText(rest), rest), true
}
