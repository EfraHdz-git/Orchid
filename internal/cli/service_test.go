package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanServicePerOS(t *testing.T) {
	exe, home, log := "/opt/owlid/owlid", "/home/dev", "/home/dev/.owlid/daemon.log"

	win := planService("windows", `C:\tools\owlid.exe`, `C:\Users\dev`, `C:\Users\dev\.owlid\daemon.log`)
	add := strings.Join(win.install[0], " ")
	if !strings.Contains(add, winRunKey) || !strings.Contains(add, `C:\tools\owlid.exe`) || !strings.Contains(add, "'--log'") ||
		!strings.Contains(add, "-WindowStyle Hidden") || len(win.files) != 0 || win.startNow == nil {
		t.Fatalf("windows plan: %+v", win)
	}
	if tray := strings.Join(win.install[1], " "); !strings.Contains(tray, "/v OwlidTray") || !strings.Contains(tray, "'tray'") ||
		len(win.remove) != 2 || win.startTray == nil {
		t.Fatalf("windows tray autostart: %+v", win)
	}

	mac := planService("darwin", exe, home, log)
	plist := mac.files[filepath.Join(home, "Library", "LaunchAgents", "dev.owlid.daemon.plist")]
	if !strings.Contains(plist, "<string>"+exe+"</string><string>daemon</string>") || !strings.Contains(plist, "RunAtLoad") ||
		mac.install[0][0] != "launchctl" {
		t.Fatalf("darwin plan: %+v", mac)
	}

	lin := planService("linux", exe, home, log)
	unit := lin.files[filepath.Join(home, ".config", "systemd", "user", "owlid.service")]
	if !strings.Contains(unit, "ExecStart="+exe+" daemon --log "+log) || strings.Join(lin.install[1], " ") != "systemctl --user enable --now owlid.service" {
		t.Fatalf("linux plan: %+v", lin)
	}
	if d := lin.files[filepath.Join(home, ".config", "autostart", "owlid-tray.desktop")]; !strings.Contains(d, "Exec="+exe+" tray") {
		t.Fatalf("linux tray autostart: %q", d)
	}
}

func stubCommands(t *testing.T, fail map[string]bool) *[]string {
	t.Helper()
	var ran []string
	orig := runCommand
	runCommand = func(name string, args ...string) error {
		ran = append(ran, name+" "+strings.Join(args, " "))
		if fail[name] {
			return errors.New("failed")
		}
		return nil
	}
	t.Cleanup(func() { runCommand = orig })
	return &ran
}

func TestServiceInstallStatusUninstall(t *testing.T) {
	shortHome(t)
	ran := stubCommands(t, nil)
	exe := fakeExe(t)
	if code, out, errOut := run("service", "install", "--exe", exe); code != ExitOK || !strings.Contains(out, "autostart installed") {
		t.Fatalf("install: %d %q %q", code, out, errOut)
	}
	if len(*ran) == 0 {
		t.Fatal("install ran no commands")
	}
	if code, out, _ := run("service", "status"); code != ExitOK || !strings.Contains(out, "autostart: installed") {
		t.Fatalf("status: %q", out)
	}
	if code, out, _ := run("service", "uninstall"); code != ExitOK || !strings.Contains(out, "removed") {
		t.Fatalf("uninstall: %q", out)
	}
}

func TestServiceDryRunAndGuards(t *testing.T) {
	shortHome(t)
	ran := stubCommands(t, nil)
	exe := fakeExe(t)
	if code, out, _ := run("service", "install", "--exe", exe, "--dry-run"); code != ExitOK || !strings.Contains(out, "run: ") {
		t.Fatalf("dry run: %q", out)
	}
	if len(*ran) != 0 {
		t.Fatalf("dry run executed commands: %v", *ran)
	}
	goRun := filepath.Join(os.TempDir(), "go-build1", "b001", "exe", "owlid")
	if code, _, _ := run("service", "install", "--exe", goRun); code != ExitError {
		t.Fatal("go run binary accepted")
	}
	stubCommands(t, map[string]bool{"reg": true, "launchctl": true, "systemctl": true})
	if code, _, _ := run("service", "install", "--exe", exe); code != ExitError {
		t.Fatal("failed registration reported success")
	}
	if code, out, _ := run("service", "status"); code != ExitOK || !strings.Contains(out, "not installed") {
		t.Fatalf("status after failure: %q", out)
	}
	for _, args := range [][]string{{"service"}, {"service", "bogus"}, {"service", "install", "extra"}} {
		if code, _, _ := run(args...); code != ExitUsage {
			t.Errorf("%v: code=%d", args, code)
		}
	}
}

func TestDaemonLogFlag(t *testing.T) {
	if code, _, errOut := run("daemon", "--bogus"); code != ExitUsage || !strings.Contains(errOut, "--log") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}
