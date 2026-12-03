package policy

import (
	"embed"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

//go:embed profiles/*.yaml
var profileFS embed.FS

// profilePrefix marks a pseudo-path in a layer list that names a built-in
// profile rather than a file.
const profilePrefix = "profile:"

// teamPrefix marks a company profile file (published on the hub, signed by
// an admin, verified by the device); it loads as a locked layer.
const teamPrefix = "team:"

// TeamProfilePath, when set, returns the file holding the company's own
// profile for a role, or "" to use the built-in one. Set by the CLI.
var TeamProfilePath func(name string) string

// LayerFile is the file behind a layer path ("" for built-in profiles).
func LayerFile(path string) string {
	if strings.HasPrefix(path, profilePrefix) {
		return ""
	}
	return strings.TrimPrefix(path, teamPrefix)
}

// Profiles lists the built-in profile names.
func Profiles() []string {
	entries, _ := profileFS.ReadDir("profiles")
	var out []string
	for _, e := range entries {
		out = append(out, strings.TrimSuffix(e.Name(), ".yaml"))
	}
	slices.Sort(out)
	return out
}

// ProfileSource returns the YAML of a built-in profile.
func ProfileSource(name string) ([]byte, error) {
	if !slices.Contains(Profiles(), name) {
		return nil, fmt.Errorf("unknown profile %q (available: %s)", name, strings.Join(Profiles(), ", "))
	}
	return profileFS.ReadFile(path.Join("profiles", name+".yaml"))
}

// Profile returns a built-in profile as a locked layer.
func Profile(name string) (*File, error) {
	data, err := ProfileSource(name)
	if err != nil {
		return nil, err
	}
	f, err := Parse(data, profilePrefix+name)
	if err != nil {
		return nil, err
	}
	f.Locked = true
	return f, nil
}

// strictness orders profiles from strictest to most permissive. A team
// role names the profile of the same name.
var strictness = []string{"junior", "senior", "staff", "admin"}

// RoleFloor, when set, returns the device owner's role in the team roster
// this machine pinned from its hub (admin-signed), or "". The active
// profile is never more permissive than that role: a junior cannot make
// their agents run as an admin's with "owlid profile use admin". Set by the
// CLI at start-up (the policy package does not depend on the hub).
var RoleFloor func() string

// Floor reports the team role that bounds the profile, or "".
func Floor() string {
	if RoleFloor == nil {
		return ""
	}
	if r := RoleFloor(); slices.Contains(strictness, r) {
		return r
	}
	return ""
}

// Effective returns the profile in force: the configured one, unless the
// team role is stricter (or none is configured), then the role's profile.
func Effective(configured string) string {
	floor := Floor()
	if floor == "" {
		return configured
	}
	if i := slices.Index(strictness, configured); i < 0 || slices.Index(strictness, floor) < i {
		return floor
	}
	return configured
}

// activeProfile is the profile in force for this user, or "".
func activeProfile() string {
	dir, err := paths.Dir()
	if err != nil {
		return Effective("")
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return Effective("")
	}
	return Effective(cfg.Profile)
}

// ActiveProfile is the profile in force for this user ("" for none).
func ActiveProfile() string { return activeProfile() }
