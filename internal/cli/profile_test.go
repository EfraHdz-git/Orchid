package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
)

func TestProfileCommands(t *testing.T) {
	dir := shortHome(t)
	if code, out, _ := run("profile"); code != ExitOK || !strings.Contains(out, "junior") || !strings.Contains(out, "no active profile") {
		t.Fatalf("list: %q", out)
	}
	if code, _, errOut := run("profile", "use", "root"); code != ExitError || !strings.Contains(errOut, "unknown profile") {
		t.Fatalf("unknown: %q", errOut)
	}
	if code, out, _ := run("profile", "use", "junior"); code != ExitOK || !strings.Contains(out, "junior active") {
		t.Fatalf("use: %q", out)
	}
	if cfg, _ := config.Load(dir); cfg.Profile != "junior" {
		t.Fatalf("config profile %q", cfg.Profile)
	}
	if code, out, _ := run("profile", "show"); code != ExitOK || !strings.Contains(out, "@senior") {
		t.Fatalf("show: %q", out)
	}
	if code, out, _ := run("profile", "list"); code != ExitOK || !strings.Contains(out, "* junior") {
		t.Fatalf("list marks active: %q", out)
	}
	if code, out, _ := run("profile", "clear"); code != ExitOK || !strings.Contains(out, "cleared") {
		t.Fatalf("clear: %q", out)
	}
	for _, args := range [][]string{{"profile", "use"}, {"profile", "bogus"}, {"profile", "clear", "x"}} {
		if code, _, _ := run(args...); code != ExitUsage {
			t.Errorf("%v: code=%d", args, code)
		}
	}
}

func TestProfileUseRejectsConflictingUserPolicy(t *testing.T) {
	dir := shortHome(t)
	// A user layer that relaxes a junior rule cannot sit on top of junior.
	if err := os.WriteFile(paths.UserPolicy(dir), []byte("version: 1\ndisable: [packages.install]\nrules: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run("profile", "use", "junior"); code != ExitError || !strings.Contains(errOut, "conflicts") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if code, _, _ := run("profile", "use", "admin"); code != ExitOK {
		t.Fatal("admin should accept that user layer")
	}
}

func TestJuniorProfileThroughTheHook(t *testing.T) {
	dir := shortHome(t)
	startDaemon(t, dir)
	if code, _, _ := run("profile", "use", "junior"); code != ExitOK {
		t.Fatal("profile use failed")
	}
	cwd := t.TempDir()
	cases := []struct {
		cmd, want, reasonHas string
	}{
		{"go test ./...", "allow", "build.go"},
		// Routed to @senior: never the native prompt, since the junior would approve themselves.
		{"npm install left-pad", "deny", "@senior"},
		{"git push --force", "deny", "@staff"},
		{"terraform apply", "deny", "cannot change live infrastructure"},
		{"cat .env", "deny", "secrets.shell_read"},
	}
	for _, c := range cases {
		got, reason := runHookWith(t, hookPayload("Bash", `{"command":"`+c.cmd+`"}`, cwd))
		if got != c.want || !strings.Contains(reason, c.reasonHas) {
			t.Errorf("%q: got %q (%q), want %q with %q", c.cmd, got, reason, c.want, c.reasonHas)
		}
	}
	// The repo cannot relax a locked profile: an invalid merge keeps the profile in force.
	repo := t.TempDir()
	_ = os.MkdirAll(filepath.Join(repo, ".owlid"), 0o700)
	_ = os.WriteFile(filepath.Join(repo, ".owlid", "policy.yaml"), []byte("version: 1\nallow: [packages.install]\nrules: []\n"), 0o600)
	if got, _ := runHookWith(t, hookPayload("Bash", `{"command":"npm install left-pad"}`, repo)); got == "allow" {
		t.Fatal("repo layer relaxed the junior profile")
	}
}

// On a machine linked to a team, the owner's role is the floor: a junior
// cannot switch their agents to a more permissive profile.
func TestProfileTeamFloor(t *testing.T) {
	shortHome(t)
	floor := policy.RoleFloor
	t.Cleanup(func() { policy.RoleFloor = floor })
	policy.RoleFloor = func() string { return "junior" }
	if code, _, errOut := run("profile", "use", "admin"); code != ExitError || !strings.Contains(errOut, "team role is junior") {
		t.Fatalf("downgrade refused: %d %q", code, errOut)
	}
	if code, out, _ := run("profile", "list"); code != ExitOK || !strings.Contains(out, "* junior") || !strings.Contains(out, "set by your team role") {
		t.Fatalf("list shows the role's profile: %q", out)
	}
	if code, _, _ := run("profile", "use", "junior"); code != ExitOK {
		t.Fatal("the role's own profile is allowed")
	}
}
