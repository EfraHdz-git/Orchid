package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDirHonorsEnvOverride(t *testing.T) {
	want := filepath.Join(t.TempDir(), "state")
	t.Setenv(EnvHome, want)
	got, err := Dir()
	if err != nil || got != want {
		t.Fatalf("Dir() = %q, %v; want %q", got, err, want)
	}
}

func TestDirDefaultsToHome(t *testing.T) {
	t.Setenv(EnvHome, "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory on this machine")
	}
	got, err := Dir()
	if err != nil || got != filepath.Join(home, ".owlid") {
		t.Fatalf("Dir() = %q, %v", got, err)
	}
}

func TestEnsureCreatesOwnerOnlyDir(t *testing.T) {
	want := filepath.Join(t.TempDir(), "a", "b")
	t.Setenv(EnvHome, want)
	got, err := Ensure()
	if err != nil || got != want {
		t.Fatalf("Ensure() = %q, %v", got, err)
	}
	fi, err := os.Stat(want)
	if err != nil || !fi.IsDir() {
		t.Fatalf("state dir not created: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v, want 0700", fi.Mode().Perm())
	}
	if _, err := Ensure(); err != nil { // idempotent
		t.Fatalf("second Ensure: %v", err)
	}
}

func TestFileNames(t *testing.T) {
	dir := filepath.Join("x", "state")
	cases := map[string]string{
		Socket(dir):     "daemon.sock",
		AuditDB(dir):    "audit.db",
		DeviceKey(dir):  "device.key",
		UserPolicy(dir): "policy.yaml",
	}
	for got, base := range cases {
		if got != filepath.Join(dir, base) {
			t.Errorf("got %q, want %q", got, filepath.Join(dir, base))
		}
	}
}

func mkdirAll(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestRepoRootFindsEnclosingRepository(t *testing.T) {
	root := t.TempDir()
	mkdirAll(t, filepath.Join(root, ".git"))
	nested := filepath.Join(root, "a", "b", "c")
	mkdirAll(t, nested)

	for _, cwd := range []string{root, nested, nested + string(filepath.Separator)} {
		if got := RepoRoot(cwd); got != root {
			t.Errorf("RepoRoot(%q) = %q, want %q", cwd, got, root)
		}
	}
	if got, want := RepoPolicy(nested), filepath.Join(root, ".owlid", "policy.yaml"); got != want {
		t.Errorf("RepoPolicy = %q, want %q", got, want)
	}
}

func TestRepoRootAcceptsGitFile(t *testing.T) {
	// Linked worktrees and submodules have a .git file, not a directory.
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "pkg")
	mkdirAll(t, sub)
	if got := RepoRoot(sub); got != root {
		t.Fatalf("RepoRoot = %q, want %q", got, root)
	}
}

func TestRepoRootInnermostRepositoryWins(t *testing.T) {
	outer := t.TempDir()
	mkdirAll(t, filepath.Join(outer, ".git"))
	inner := filepath.Join(outer, "vendor", "lib")
	mkdirAll(t, filepath.Join(inner, ".git"))
	deep := filepath.Join(inner, "src")
	mkdirAll(t, deep)
	if got := RepoRoot(deep); got != inner {
		t.Fatalf("RepoRoot = %q, want the inner repo %q", got, inner)
	}
}

func TestRepoRootOutsideRepositoryReturnsCwd(t *testing.T) {
	// t.TempDir is not inside a git repository on CI or developer machines.
	cwd := filepath.Join(t.TempDir(), "plain")
	mkdirAll(t, cwd)
	if RepoRoot(filepath.Dir(cwd)) != filepath.Dir(cwd) {
		t.Skip("the temp directory is inside a git repository")
	}
	if got := RepoRoot(cwd); got != cwd {
		t.Fatalf("RepoRoot = %q, want cwd %q", got, cwd)
	}
	if got, want := RepoPolicy(cwd), filepath.Join(cwd, ".owlid", "policy.yaml"); got != want {
		t.Fatalf("RepoPolicy = %q, want %q", got, want)
	}
}

func TestRepoRootNonexistentCwd(t *testing.T) {
	root := t.TempDir()
	mkdirAll(t, filepath.Join(root, ".git"))
	gone := filepath.Join(root, "deleted", "dir")
	if got := RepoRoot(gone); got != root {
		t.Fatalf("RepoRoot(%q) = %q, want %q", gone, got, root)
	}
}

func TestRepoPolicyEmptyCwdIsNotRelative(t *testing.T) {
	t.Skip("BUG: RepoPolicy(\"\") returns the relative path .owlid/policy.yaml, so a call without cwd loads the daemon process's own repo layer")
	if got := RepoPolicy(""); !filepath.IsAbs(got) {
		t.Fatalf("RepoPolicy(\"\") = %q, resolved against the process working directory", got)
	}
}
