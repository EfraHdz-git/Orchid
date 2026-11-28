// Package paths locates Owlid's per-user state directory and the files in it.
package paths

import (
	"os"
	"path/filepath"
)

// EnvHome overrides the state directory (useful for tests and multiple profiles).
const EnvHome = "OWLID_HOME"

// Dir returns the state directory: $OWLID_HOME or ~/.owlid.
func Dir() (string, error) {
	if v := os.Getenv(EnvHome); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".owlid"), nil
}

// Ensure returns the state directory, creating it with owner-only access.
func Ensure() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

// Socket is the daemon's local socket.
func Socket(dir string) string { return filepath.Join(dir, "daemon.sock") }

// AuditDB is the local audit database.
func AuditDB(dir string) string { return filepath.Join(dir, "audit.db") }

// DeviceKey holds this device's Ed25519 signing key.
func DeviceKey(dir string) string { return filepath.Join(dir, "device.key") }

// UserPolicy is the user-level policy layer.
func UserPolicy(dir string) string { return filepath.Join(dir, "policy.yaml") }

// RepoPolicy returns the repo-level policy file for a working directory: the
// .owlid/policy.yaml at the root of the enclosing git repository, or in cwd
// itself when cwd is not inside a repository. It returns "" when cwd is
// empty: there is no repo layer for a call without a working directory.
func RepoPolicy(cwd string) string {
	if cwd == "" {
		return ""
	}
	return filepath.Join(RepoRoot(cwd), ".owlid", "policy.yaml")
}

// RepoRoot walks up from cwd to the nearest directory containing .git.
// It returns cwd when there is none.
func RepoRoot(cwd string) string {
	for dir := filepath.Clean(cwd); ; {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd
		}
		dir = parent
	}
}
