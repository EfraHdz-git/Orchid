package cli

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

const profileUsage = `usage:
  owlid profile [list]          list built-in profiles and show the active one
  owlid profile show [name]     print a profile (default: the active one)
  owlid profile use <name>      activate a profile (takes effect immediately)
  owlid profile clear           remove the active profile

A profile is a locked policy layer: your user and repo policies can tighten
it but never relax it.
`

func runProfile(args []string, stdout, stderr io.Writer) int {
	dir, err := paths.Dir()
	if err != nil {
		fmt.Fprintf(stderr, "owlid profile: %v\n", err)
		return ExitError
	}
	cfg, err := config.Load(dir)
	if err != nil {
		fmt.Fprintf(stderr, "owlid profile: %v\n", err)
		return ExitError
	}
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch {
	case sub == "list" && len(args) <= 1:
		active := policy.Effective(cfg.Profile)
		for _, name := range policy.Profiles() {
			marker := "  "
			if name == active {
				marker = "* "
			}
			fmt.Fprintln(stdout, marker+name)
		}
		switch {
		case active == "":
			fmt.Fprintln(stdout, "(no active profile: built-in defaults plus your own layers)")
		case active != cfg.Profile:
			fmt.Fprintf(stdout, "(%s is set by your team role; you may choose a stricter profile, not a more permissive one)\n", active)
		}
		return ExitOK

	case sub == "show" && len(args) <= 2:
		name := policy.Effective(cfg.Profile)
		if len(args) == 2 {
			name = args[1]
		}
		if name == "" {
			fmt.Fprintln(stderr, "owlid profile: no active profile; name one: owlid profile show <name>")
			return ExitError
		}
		src, err := policy.ProfileSource(name)
		if err != nil {
			fmt.Fprintf(stderr, "owlid profile: %v\n", err)
			return ExitError
		}
		_, _ = stdout.Write(src)
		return ExitOK

	case (sub == "use" && len(args) == 2) || (sub == "clear" && len(args) == 1):
		name := ""
		if sub == "use" {
			name = args[1]
			if !slices.Contains(policy.Profiles(), name) {
				fmt.Fprintf(stderr, "owlid profile: unknown profile %q\n", name)
				return ExitError
			}
			if floor := policy.Floor(); policy.Effective(name) != name {
				fmt.Fprintf(stderr, "owlid profile: your team role is %s; on this machine you may choose %s or a stricter profile\n", floor, floor)
				return ExitError
			}
			// The profile must merge with the user and repo layers on top.
			layers := []*policy.File{policy.Builtin()}
			if f, err := policy.Profile(name); err == nil {
				layers = append(layers, f)
			}
			cwd, _ := os.Getwd()
			for _, p := range policy.LayerPaths(cwd) {
				if strings.HasPrefix(p, "profile:") || strings.HasPrefix(p, "team:") {
					continue // the currently active profile is being replaced
				}
				if f, err := policy.LoadFile(p); err == nil {
					layers = append(layers, f)
				}
			}
			if _, err := policy.Merge(layers...); err != nil {
				fmt.Fprintf(stderr, "owlid profile: your policy conflicts with profile %s: %v\n", name, err)
				return ExitError
			}
		}
		if _, err := paths.Ensure(); err != nil {
			fmt.Fprintf(stderr, "owlid profile: %v\n", err)
			return ExitError
		}
		cfg.Profile = name
		if err := config.Save(dir, cfg); err != nil {
			fmt.Fprintf(stderr, "owlid profile: %v\n", err)
			return ExitError
		}
		if name == "" {
			fmt.Fprintln(stdout, "profile cleared")
		} else {
			fmt.Fprintf(stdout, "profile %s active (the daemon applies it to the next tool call)\n", name)
		}
		return ExitOK

	default:
		fmt.Fprint(stderr, profileUsage)
		return ExitUsage
	}
}
