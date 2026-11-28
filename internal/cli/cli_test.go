package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}} {
		code, out, _ := run(args...)
		if code != ExitOK || !strings.Contains(out, "Usage: owlid") {
			t.Errorf("args %v: code=%d out=%q", args, code, out)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	code, _, errOut := run("bogus")
	if code != ExitUsage || !strings.Contains(errOut, `unknown command "bogus"`) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestPlannedCommandReportsPhase(t *testing.T) {
	code, _, errOut := run("shim", "add", "aider")
	if code != ExitError || !strings.Contains(errOut, "phase 2") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestVersion(t *testing.T) {
	code, out, _ := run("version")
	if code != ExitOK || !strings.HasPrefix(out, "owlid ") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestVersionJSON(t *testing.T) {
	code, out, _ := run("version", "--json")
	if code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	for _, k := range []string{"version", "go", "os", "arch"} {
		if got[k] == "" {
			t.Errorf("missing %q in %v", k, got)
		}
	}
}

func TestVersionBadArgs(t *testing.T) {
	if code, _, _ := run("version", "--yaml"); code != ExitUsage {
		t.Fatalf("code=%d, want %d", code, ExitUsage)
	}
}
