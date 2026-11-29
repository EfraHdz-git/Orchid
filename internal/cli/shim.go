package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/paths"
)

const shimMarker = "owlid shim for "

// shimSpec is the sidecar <name>.shim next to a Windows shim executable.
type shimSpec struct {
	Marker string `json:"owlid_shim"` // shimMarker + name
	Owlid  string `json:"owlid"`      // the real owlid binary (kept current on upgrade)
	Target string `json:"target"`     // the tool the shim stands in for
}

// runShim manages PATH shims: stand-ins named after a tool (git, kubectl,
// terraform) that send every launch through `owlid run`. Put the shim
// directory first on PATH for the sessions you want supervised.
//
// On Unix a shim is a POSIX script ending in `exec owlid run -- target "$@"`.
// On Windows it is a copy of owlid.exe named <tool>.exe plus a <tool>.shim
// sidecar: arguments reach Owlid through normal argv parsing. A .cmd shim
// would be unsafe, because cmd.exe re-parses %* (`a^&calc` would run calc
// inside the shim, before Owlid sees anything).
func runShim(args []string, stdout, stderr io.Writer) int {
	usage := func() int {
		fmt.Fprintln(stderr, "usage:\n  owlid shim add <name> [--target path] [--exe owlid-path]\n  owlid shim remove <name>\n  owlid shim list\n  owlid shim dir")
		return ExitUsage
	}
	if len(args) == 0 {
		return usage()
	}
	dir, err := shimDir()
	if err != nil {
		fmt.Fprintf(stderr, "owlid shim: %v\n", err)
		return ExitError
	}
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("shim add", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		target := fs.String("target", "", "")
		exe := fs.String("exe", "", "")
		if len(args) < 2 || fs.Parse(args[2:]) != nil || fs.NArg() != 0 {
			return usage()
		}
		return shimAdd(dir, args[1], *target, *exe, runtime.GOOS, stdout, stderr)
	case "remove":
		if len(args) != 2 {
			return usage()
		}
		return shimRemove(dir, args[1], stdout, stderr)
	case "list":
		return shimList(dir, stdout)
	case "dir":
		fmt.Fprintln(stdout, dir)
		return ExitOK
	}
	return usage()
}

func shimDir() (string, error) {
	d, err := paths.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "shims"), nil
}

func validShimName(name string) bool {
	if name == "" || strings.EqualFold(name, "owlid") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		ok := r == '-' || r == '_' || r == '.' || r == '+' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return false // no separators, spaces, quotes, control characters or shell syntax
		}
	}
	return true
}

func shimAdd(dir, name, target, exe, goos string, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "owlid shim: "+format+"\n", a...)
		return ExitError
	}
	if !validShimName(name) {
		fmt.Fprintf(stderr, "owlid shim: %q is not a valid tool name (letters, digits, - _ . + only)\n", name)
		return ExitUsage
	}
	if exe == "" {
		exe, _ = os.Executable()
	}
	if strings.Contains(filepath.ToSlash(exe), "/go-build") {
		return fail("this binary is a temporary `go run` build; install owlid first or pass --exe")
	}
	if target == "" {
		var err error
		if target, err = lookPathOutside(name, dir); err != nil {
			return fail("cannot find %s on PATH (outside the shim directory); pass --target", name)
		}
	}
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	if strings.EqualFold(filepath.Clean(filepath.Dir(target)), filepath.Clean(dir)) {
		return fail("the target is itself a shim")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail("%v", err)
	}
	if goos == "windows" {
		if err := copyFile(exe, filepath.Join(dir, name+".exe")); err != nil {
			return fail("%v", err)
		}
		spec, _ := json.MarshalIndent(shimSpec{Marker: shimMarker + name, Owlid: exe, Target: target}, "", "  ")
		if err := os.WriteFile(filepath.Join(dir, name+".shim"), spec, 0o600); err != nil {
			return fail("%v", err)
		}
	} else if err := os.WriteFile(filepath.Join(dir, name), []byte(shimScript(name, target, exe)), 0o700); err != nil {
		return fail("%v", err)
	}
	fmt.Fprintf(stdout, "shim %s -> %s\n", name, target)
	if !onPathFirst(dir, name) {
		fmt.Fprintf(stdout, "next: put %s first on PATH for the sessions to supervise\n", dir)
	}
	return ExitOK
}

// shimScript is the Unix shim. Every interpolated value is single-quoted,
// and the name is restricted by validShimName.
func shimScript(name, target, exe string) string {
	sq := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	return fmt.Sprintf("#!/bin/sh\n# %s%s\nexec %s run -- %s \"$@\"\n", shimMarker, name, sq(exe), sq(target))
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o700); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// shimMain runs when this binary was started as a Windows shim (a copy named
// after a tool, with a sidecar). It reports false when it is not a shim.
func shimMain(self string, args []string, stdout, stderr io.Writer) (int, bool) {
	name := strings.TrimSuffix(filepath.Base(self), filepath.Ext(self))
	if strings.EqualFold(name, "owlid") {
		return 0, false
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(self), name+".shim"))
	if err != nil {
		return 0, false
	}
	var spec shimSpec
	if json.Unmarshal(data, &spec) != nil || spec.Marker != shimMarker+name || spec.Target == "" {
		fmt.Fprintf(stderr, "owlid shim %s: broken sidecar; run `owlid shim add %s` again\n", name, name)
		return ExitBlocked, true
	}
	runArgs := append([]string{"run", "--", spec.Target}, args...)
	// Prefer the installed owlid, so shims follow upgrades; this copy is the
	// fallback. Arguments go through argv (CreateProcess), never a shell.
	if spec.Owlid != "" && !strings.EqualFold(filepath.Clean(spec.Owlid), filepath.Clean(self)) {
		if _, err := os.Stat(spec.Owlid); err == nil {
			cmd := exec.Command(spec.Owlid, runArgs...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
			return exitCode(cmd.Run(), stderr), true
		}
	}
	return Run(runArgs, stdout, stderr), true
}

// lookPathOutside finds name on PATH, skipping the shim directory.
func lookPathOutside(name, shimDir string) (string, error) {
	var keep []string
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if abs, err := filepath.Abs(p); err == nil && !strings.EqualFold(filepath.Clean(abs), filepath.Clean(shimDir)) {
			keep = append(keep, p)
		}
	}
	old := os.Getenv("PATH")
	defer func() { _ = os.Setenv("PATH", old) }()
	_ = os.Setenv("PATH", strings.Join(keep, string(os.PathListSeparator)))
	return exec.LookPath(name)
}

// onPathFirst reports whether the shim directory wins the PATH lookup for name.
func onPathFirst(dir, name string) bool {
	p, err := exec.LookPath(name)
	return err == nil && strings.EqualFold(filepath.Clean(filepath.Dir(p)), filepath.Clean(dir))
}

// shimRemove deletes only files Owlid wrote: a script or sidecar carrying the
// marker, and the executable next to a valid sidecar.
func shimRemove(dir, name string, stdout, stderr io.Writer) int {
	if !validShimName(name) {
		fmt.Fprintf(stderr, "owlid shim: no shim named %s\n", name)
		return ExitError
	}
	owned := func(p string) bool {
		data, err := os.ReadFile(p)
		return err == nil && strings.Contains(string(data), shimMarker+name)
	}
	var files []string
	if sidecar := filepath.Join(dir, name+".shim"); owned(sidecar) {
		files = append(files, filepath.Join(dir, name+".exe"), sidecar)
	}
	for _, f := range []string{name, name + ".cmd"} { // scripts, including pre-0.2 .cmd shims
		if p := filepath.Join(dir, f); owned(p) {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "owlid shim: no shim named %s\n", name)
		return ExitError
	}
	for _, p := range files {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "owlid shim: %v\n", err)
			return ExitError
		}
	}
	fmt.Fprintf(stdout, "removed shim %s\n", name)
	return ExitOK
}

func shimList(dir string, stdout io.Writer) int {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stdout, "owlid shim: %v\n", err)
		return ExitError
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		for _, ext := range []string{".shim", ".exe", ".cmd", ".tmp"} {
			n = strings.TrimSuffix(n, ext)
		}
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		fmt.Fprintln(stdout, "no shims (add one with `owlid shim add <name>`)")
		return ExitOK
	}
	for _, n := range names {
		fmt.Fprintln(stdout, n)
	}
	return ExitOK
}
