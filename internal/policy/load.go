package policy

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// UserPath is the user-level policy file (~/.owlid/policy.yaml).
func UserPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".owlid", "policy.yaml"), nil
}

// RepoPath is the repo-level policy file for a working directory.
func RepoPath(dir string) string {
	return filepath.Join(dir, ".owlid", "policy.yaml")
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
