package cli

import (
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

// runShim manages PATH shims: small scripts named after a tool (git, kubectl,
// terraform) that send every launch through `owlid run`. Put the shim
// directory first on PATH for the sessions you want supervised.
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
		return shimAdd(dir, args[1], *target, *exe, stdout, stderr)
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
	return name != "" && name != "owlid" && !strings.ContainsAny(name, `/\:*?"<>|' %$`+"`") && !strings.HasPrefix(name, ".")
}

func shimAdd(dir, name, target, exe string, stdout, stderr io.Writer) int {
	if !validShimName(name) {
		fmt.Fprintf(stderr, "owlid shim: %q is not a valid tool name\n", name)
		return ExitUsage
	}
	if exe == "" {
		exe, _ = os.Executable()
	}
	if strings.Contains(filepath.ToSlash(exe), "/go-build") {
		fmt.Fprintln(stderr, "owlid shim: this binary is a temporary `go run` build; install owlid first or pass --exe")
		return ExitError
	}
	if target == "" {
		var err error
		if target, err = lookPathOutside(name, dir); err != nil {
			fmt.Fprintf(stderr, "owlid shim: cannot find %s on PATH (outside the shim directory); pass --target\n", name)
			return ExitError
		}
	}
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	if filepath.Dir(target) == dir {
		fmt.Fprintln(stderr, "owlid shim: the target is itself a shim")
		return ExitError
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintf(stderr, "owlid shim: %v\n", err)
		return ExitError
	}
	for file, body := range shimScripts(name, target, exe, runtime.GOOS) {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o700); err != nil {
			fmt.Fprintf(stderr, "owlid shim: %v\n", err)
			return ExitError
		}
	}
	fmt.Fprintf(stdout, "shim %s -> %s\n", name, target)
	if !onPathFirst(dir, name) {
		fmt.Fprintf(stdout, "next: put %s first on PATH for the sessions to supervise\n", dir)
	}
	return ExitOK
}

// shimScripts returns the files for one shim: a POSIX script everywhere
// (Git Bash on Windows finds extensionless scripts), plus a .cmd on Windows
// for PowerShell and cmd.
func shimScripts(name, target, exe, goos string) map[string]string {
	sq := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	files := map[string]string{
		name: fmt.Sprintf("#!/bin/sh\n# %s%s\nexec %s run -- %s \"$@\"\n",
			shimMarker, name, sq(filepath.ToSlash(exe)), sq(filepath.ToSlash(target))),
	}
	if goos == "windows" {
		files[name+".cmd"] = fmt.Sprintf("@echo off\r\nrem %s%s\r\n\"%s\" run -- \"%s\" %%*\r\nexit /b %%ERRORLEVEL%%\r\n",
			shimMarker, name, filepath.FromSlash(exe), filepath.FromSlash(target))
	}
	return files
}

// lookPathOutside finds name on PATH, skipping the shim directory.
func lookPathOutside(name, shimDir string) (string, error) {
	var keep []string
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if abs, err := filepath.Abs(p); err == nil && !strings.EqualFold(abs, shimDir) {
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
	return err == nil && strings.EqualFold(filepath.Dir(p), dir)
}

func shimRemove(dir, name string, stdout, stderr io.Writer) int {
	removed := false
	for _, f := range []string{name, name + ".cmd"} {
		p := filepath.Join(dir, f)
		if data, err := os.ReadFile(p); err != nil || !strings.Contains(string(data), shimMarker+name) {
			continue // never delete a file Owlid did not write
		}
		if err := os.Remove(p); err != nil {
			fmt.Fprintf(stderr, "owlid shim: %v\n", err)
			return ExitError
		}
		removed = true
	}
	if !removed {
		fmt.Fprintf(stderr, "owlid shim: no shim named %s\n", name)
		return ExitError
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
		n := strings.TrimSuffix(e.Name(), ".cmd")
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
