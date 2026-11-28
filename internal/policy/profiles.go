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

// activeProfile is the profile configured in config.yaml, or "".
func activeProfile() string {
	dir, err := paths.Dir()
	if err != nil {
		return ""
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return ""
	}
	return cfg.Profile
}
