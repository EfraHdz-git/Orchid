package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestShimNames(t *testing.T) {
	for _, ok := range []string{"git", "kubectl", "terraform", "node-18", "a.b", "c++"} {
		if !validShimName(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	// Regression (QA): a newline injected a line into the sh shim.
	for _, bad := range []string{"", "owlid", "OWLID", "../x", "a b", "x\nid", "a;b", "a$b", "a'b", ".hidden", "-rf", `a\b`, "a%b", "a&b"} {
		if validShimName(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestShimAddListRemove(t *testing.T) {
	dir := shortHome(t)
	exe := fakeExe(t)
	target := filepath.Join(t.TempDir(), "kubectl")
	writeHooks(t, target, "")
	if code, out, errOut := run("shim", "add", "kubectl", "--target", target, "--exe", exe); code != ExitOK || !strings.Contains(out, "first on PATH") {
		t.Fatalf("add: %d %s %s", code, out, errOut)
	}
	shims := filepath.Join(dir, "shims")
	if runtime.GOOS == "windows" {
		var spec shimSpec
		if err := json.Unmarshal([]byte(readFile(t, filepath.Join(shims, "kubectl.shim"))), &spec); err != nil ||
			spec.Target != target || spec.Owlid != exe || spec.Marker != shimMarker+"kubectl" {
			t.Fatalf("sidecar: %+v %v", spec, err)
		}
		if _, err := os.Stat(filepath.Join(shims, "kubectl.exe")); err != nil {
			t.Fatal("shim executable missing")
		}
		if _, err := os.Stat(filepath.Join(shims, "kubectl.cmd")); err == nil {
			t.Fatal("a .cmd shim is unsafe (cmd.exe re-parses %*) and must not be written")
		}
	} else if sh := readFile(t, filepath.Join(shims, "kubectl")); !strings.Contains(sh, " run -- '"+target+"' \"$@\"") {
		t.Fatalf("sh shim:\n%s", sh)
	}
	if out := mustRun(t, "shim", "list"); strings.TrimSpace(out) != "kubectl" {
		t.Fatalf("list: %q", out)
	}
	// Regression (QA): the self-target check was case-sensitive on Windows.
	if code, _, _ := run("shim", "add", "k2", "--target", strings.ToUpper(filepath.Join(shims, "kubectl")), "--exe", exe); code != ExitError {
		t.Fatal("a shim targeting the shim directory (different case) was accepted")
	}
	// remove deletes only files Owlid wrote.
	writeHooks(t, filepath.Join(shims, "mine"), "#!/bin/sh\necho mine\n")
	writeHooks(t, filepath.Join(shims, "mine.exe"), "not ours")
	if code, _, _ := run("shim", "remove", "mine"); code != ExitError {
		t.Fatal("removed files Owlid did not write")
	}
	if _, err := os.Stat(filepath.Join(shims, "mine.exe")); err != nil {
		t.Fatal("a foreign executable was deleted")
	}
	if code, _, errOut := run("shim", "remove", "kubectl"); code != ExitOK {
		t.Fatal(errOut)
	}
	if entries, _ := os.ReadDir(shims); len(entries) != 2 { // only mine and mine.exe remain
		t.Fatalf("leftovers: %v", entries)
	}
}

// TestShimMainRunsThroughOwlidRun drives the Windows shim entry point: a
// binary named after a tool, with a sidecar, runs `owlid run -- target`.
func TestShimMainRunsThroughOwlidRun(t *testing.T) {
	shortHome(t) // no daemon: the full policy applies locally
	t.Chdir(t.TempDir())
	goExe, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not on PATH")
	}
	shims := t.TempDir()
	self := filepath.Join(shims, "go.exe")
	spec, _ := json.Marshal(shimSpec{Marker: shimMarker + "go", Owlid: filepath.Join(shims, "missing-owlid.exe"), Target: goExe})
	writeHooks(t, filepath.Join(shims, "go.shim"), string(spec))
	if code, ok := shimMain(self, []string{"version"}, &strings.Builder{}, &strings.Builder{}); !ok || code != ExitOK {
		t.Fatalf("allowed command through a shim: ok=%v code=%d", ok, code)
	}
	var errOut strings.Builder
	if code, ok := shimMain(self, []string{"run", ".env"}, &strings.Builder{}, &errOut); !ok || code != ExitBlocked {
		t.Fatalf("a secret path through a shim must be blocked: ok=%v code=%d %s", ok, code, errOut.String())
	}
	if _, ok := shimMain(filepath.Join(shims, "owlid.exe"), nil, &strings.Builder{}, &strings.Builder{}); ok {
		t.Fatal("owlid itself is never a shim")
	}
	writeHooks(t, filepath.Join(shims, "bad.shim"), `{"owlid_shim":"owlid shim for other","target":"x"}`)
	if code, ok := shimMain(filepath.Join(shims, "bad.exe"), nil, &strings.Builder{}, &strings.Builder{}); !ok || code != ExitBlocked {
		t.Fatal("a sidecar whose marker does not match its name must be refused")
	}
}
