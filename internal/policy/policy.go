// Package policy loads Owlid policies and evaluates tool calls against them.
//
// Policies are YAML files layered in order (built-in, user, repo). Every
// matching rule is collected and the most severe decision wins, so a later
// layer can add restrictions freely but can only relax a rule by disabling it
// explicitly, and critical rules can never be disabled or replaced.
// See docs/ARCHITECTURE.md section 7.
package policy

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/bmatcuk/doublestar/v4"
	"go.yaml.in/yaml/v3"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// SchemaVersion is the only policy file version this build understands.
const SchemaVersion = 1

// Decision is a rule's verdict. The daemon turns Escalate into a concrete
// outcome (native prompt, remote human, park) based on mode and presence.
type Decision string

const (
	Allow    Decision = "allow"
	Escalate Decision = "escalate"
	Deny     Decision = "deny"
)

// severity orders decisions; unknown values rank highest (fail safe).
func (d Decision) severity() int {
	switch d {
	case Allow:
		return 0
	case Escalate:
		return 1
	default:
		return 2
	}
}

func (d Decision) valid() bool { return d == Allow || d == Escalate || d == Deny }

// File is one policy layer as written on disk.
type File struct {
	Version int       `yaml:"version"`
	Default *Fallback `yaml:"default,omitempty"`
	// Opaque is the verdict for shell commands that cannot be analyzed
	// statically (computed command names, eval of variables, curl | sh).
	// It defaults to escalate (high); it can never be relaxed below what a
	// critical rule decides for the same call, since rules are still applied.
	Opaque  *Fallback `yaml:"opaque,omitempty"`
	Disable []string  `yaml:"disable,omitempty"`
	Rules   []Rule    `yaml:"rules"`

	// Source names the layer in error messages (for example a file path).
	Source string `yaml:"-"`
}

// Fallback is the verdict for actions no rule matches.
type Fallback struct {
	Decision Decision   `yaml:"decision"`
	Tier     event.Tier `yaml:"tier"`
	Message  string     `yaml:"message,omitempty"`
}

// Rule is a single policy rule. All fields set in Match must match (AND);
// each list matches when any element matches (OR).
type Rule struct {
	ID       string     `yaml:"id"`
	Tier     event.Tier `yaml:"tier"`
	Decision Decision   `yaml:"decision"`
	Message  string     `yaml:"message,omitempty"`
	Match    Matcher    `yaml:"match"`
}

// Matcher selects the tool calls (or shell commands) a rule applies to.
type Matcher struct {
	Kind    []event.Kind `yaml:"kind,omitempty"`
	Tool    []string     `yaml:"tool,omitempty"`
	Path    []string     `yaml:"path,omitempty"`
	PathNot []string     `yaml:"path_not,omitempty"`
	// OutsideCwd matches file reads/writes whose path is outside the working
	// directory. It never matches shell commands.
	OutsideCwd bool          `yaml:"outside_cwd,omitempty"`
	Command    *CommandMatch `yaml:"command,omitempty"`
}

// CommandMatch matches one simple shell command.
type CommandMatch struct {
	Program    []string `yaml:"program"`              // globs on the program base name
	Subcommand []string `yaml:"subcommand,omitempty"` // first non-flag argument
	FlagsAny   []string `yaml:"flags_any,omitempty"`  // short (r) or long (recursive) flag names
	ArgsAny    []string `yaml:"args_any,omitempty"`   // globs on individual arguments
}

// Policy is the merged, validated result of all layers.
type Policy struct {
	Default Fallback
	Opaque  Fallback
	Rules   []Rule
}

// Parse decodes and validates one policy layer. Unknown fields are errors.
func Parse(data []byte, source string) (*File, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	f.Source = source
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate reports every problem in the layer at once.
func (f *File) Validate() error {
	var errs []error
	bad := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: "+format, append([]any{f.Source}, args...)...))
	}
	if f.Version != SchemaVersion {
		bad("version must be %d, got %d", SchemaVersion, f.Version)
	}
	if d := f.Default; d != nil && (!d.Decision.valid() || !d.Tier.Valid()) {
		bad("default needs a valid decision and tier")
	}
	if o := f.Opaque; o != nil && (!o.Decision.valid() || !o.Tier.Valid()) {
		bad("opaque needs a valid decision and tier")
	}
	seen := map[string]bool{}
	for i, r := range f.Rules {
		where := fmt.Sprintf("rule %d (%s)", i, r.ID)
		switch {
		case r.ID == "":
			bad("rule %d has no id", i)
		case seen[r.ID]:
			bad("%s: duplicate id", where)
		}
		seen[r.ID] = true
		if !r.Decision.valid() {
			bad("%s: decision must be allow, escalate or deny", where)
		}
		if !r.Tier.Valid() {
			bad("%s: tier must be low, medium, high or critical", where)
		}
		if err := r.Match.validate(); err != nil {
			bad("%s: %v", where, err)
		}
	}
	return errors.Join(errs...)
}

func (m Matcher) validate() error {
	if len(m.Kind) == 0 && len(m.Tool) == 0 && len(m.Path) == 0 && !m.OutsideCwd && m.Command == nil {
		return errors.New("match must set at least one of kind, tool, path, outside_cwd, command")
	}
	if len(m.PathNot) > 0 && len(m.Path) == 0 {
		return errors.New("path_not requires path")
	}
	for _, k := range m.Kind {
		if !k.Valid() {
			return fmt.Errorf("unknown kind %q", k)
		}
	}
	if m.Command != nil {
		if len(m.Command.Program) == 0 {
			return errors.New("command.program is required")
		}
		if len(m.Kind) > 0 && !slices.Contains(m.Kind, event.KindShell) {
			return errors.New("command matcher requires kind shell")
		}
	}
	for _, p := range slices.Concat(m.Path, m.PathNot) {
		if !doublestar.ValidatePattern(p) {
			return fmt.Errorf("invalid path pattern %q", p)
		}
	}
	return nil
}

// Merge combines layers in order of increasing precedence into one Policy.
// A later layer may disable or replace earlier rules by id, except rules with
// tier critical, which are permanent once declared.
func Merge(layers ...*File) (*Policy, error) {
	p := &Policy{
		Default: Fallback{Decision: Escalate, Tier: event.TierMedium, Message: "No rule covers this action."},
		Opaque:  Fallback{Decision: Escalate, Tier: event.TierHigh},
	}
	index := map[string]int{}
	removed := map[int]bool{}
	for _, f := range layers {
		if f == nil {
			continue
		}
		if f.Default != nil {
			p.Default = *f.Default
		}
		if f.Opaque != nil {
			p.Opaque = *f.Opaque
		}
		for _, id := range f.Disable {
			i, ok := index[id]
			if !ok || removed[i] {
				continue
			}
			if p.Rules[i].Tier == event.TierCritical {
				return nil, fmt.Errorf("%s: cannot disable critical rule %q", f.Source, id)
			}
			removed[i] = true
		}
		for _, r := range f.Rules {
			if i, ok := index[r.ID]; ok && !removed[i] {
				if p.Rules[i].Tier == event.TierCritical {
					return nil, fmt.Errorf("%s: cannot replace critical rule %q", f.Source, r.ID)
				}
				p.Rules[i] = r
				continue
			}
			index[r.ID] = len(p.Rules)
			p.Rules = append(p.Rules, r)
		}
	}
	out := p.Rules[:0]
	for i, r := range p.Rules {
		if !removed[i] {
			out = append(out, r)
		}
	}
	p.Rules = out
	return p, nil
}
