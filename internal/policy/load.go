package policy

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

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

// LayerPaths returns the layers that apply to cwd after the built-in pack, in
// order of increasing precedence: the active profile (as "profile:<name>"),
// then the user and repo policy files, which may not exist.
func LayerPaths(cwd string) []string {
	var out []string
	if name := activeProfile(); name != "" {
		if TeamProfilePath != nil {
			if p := TeamProfilePath(name); p != "" {
				out = append(out, teamPrefix+p) // the company's own profile for this role
				name = ""
			}
		}
		if name != "" {
			out = append(out, profilePrefix+name)
		}
	}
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

// LoadFile reads one layer. A missing file returns (nil, nil); a
// "profile:<name>" path returns that built-in profile as a locked layer.
func LoadFile(path string) (*File, error) {
	if name, ok := strings.CutPrefix(path, profilePrefix); ok {
		return Profile(name)
	}
	if file, ok := strings.CutPrefix(path, teamPrefix); ok {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		f, err := Parse(data, "team profile")
		if err != nil {
			return nil, err
		}
		f.Locked = true
		return f, nil
	}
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
