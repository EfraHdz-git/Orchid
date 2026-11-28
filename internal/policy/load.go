package policy

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

//go:embed default.yaml
var defaultYAML []byte

// Builtin returns the built-in policy layer.
func Builtin() *File {
	f, err := Parse(defaultYAML, "builtin")
	if err != nil {
		panic(fmt.Sprintf("built-in policy is invalid: %v", err)) // guarded by tests
	}
	return f
}

// LayerPaths returns the user and repo policy files that apply to cwd, in
// order of increasing precedence. The files may not exist.
func LayerPaths(cwd string) []string {
	var out []string
	if dir, err := paths.Dir(); err == nil {
		out = append(out, paths.UserPolicy(dir))
	}
	if repo := paths.RepoPolicy(cwd); repo != "" {
		out = append(out, repo)
	}
	return out
}

// CriticalOnly keeps only critical rules and makes "no match" an allow. The
// hook adapter uses it when the daemon is unreachable, so the protections
// that matter most still hold while everything else defers to the agent.
func CriticalOnly(p *Policy) *Policy {
	toAgent := Fallback{Decision: Allow, Tier: event.TierLow}
	out := &Policy{Default: toAgent, Opaque: toAgent}
	for _, r := range p.Rules {
		if r.Tier == event.TierCritical {
			out.Rules = append(out.Rules, r)
		}
	}
	return out
}

// LoadBestEffort merges every layer that loads and validates, skipping
// broken ones, and returns the problems it skipped. It never fails: the
// built-in layer always loads.
func LoadBestEffort(paths ...string) (*Policy, []error) {
	layers := []*File{Builtin()}
	var problems []error
	for _, p := range paths {
		f, err := LoadFile(p)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		candidate := append(slices.Clone(layers), f)
		if _, err := Merge(candidate...); err != nil {
			problems = append(problems, err)
			continue
		}
		layers = candidate
	}
	merged, _ := Merge(layers...) // every prefix merged successfully above
	return merged, problems
}

// LoadFile reads one layer. A missing file returns (nil, nil).
func LoadFile(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(data, path)
}

// Load merges the built-in layer with any of the given files that exist,
// in order of increasing precedence.
func Load(paths ...string) (*Policy, error) {
	layers := []*File{Builtin()}
	for _, p := range paths {
		f, err := LoadFile(p)
		if err != nil {
			return nil, err
		}
		layers = append(layers, f)
	}
	return Merge(layers...)
}
