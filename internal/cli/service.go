package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
)

const serviceUsage = `usage:
  owlid service install   [--exe path] [--dry-run]   start the daemon at logon (and now)
  owlid service uninstall [--dry-run]
  owlid service status

Windows: per-user logon entry (no admin rights). macOS: launchd agent.
Linux: systemd user unit.
`

// servicePlan is what installing or removing autostart does on one OS.
type servicePlan struct {
	files     map[string]string // path -> content, written on install
	install   [][]string        // commands run after writing files
	remove    [][]string        // commands run on uninstall, before deleting files
	status    []string          // command whose success means "installed"
	startNow  []string          // command that starts the daemon detached (Windows)
	startTray []string          // command that starts the tray icon now (Windows)
}

const winRunKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func planService(goos, exe, home, logPath string) servicePlan {
	switch goos {
	case "windows":
		// The daemon is a console program; launching it through a hidden
		// PowerShell Start-Process keeps a console window from appearing.
		ps := fmt.Sprintf("Start-Process -WindowStyle Hidden -FilePath '%s' -ArgumentList 'daemon','--log','%s'", exe, logPath)
		// The tray is its own process: closing it never stops supervision.
		tray := fmt.Sprintf("Start-Process -WindowStyle Hidden -FilePath '%s' -ArgumentList 'tray'", exe)
		return servicePlan{
			install: [][]string{
				{"reg", "add", winRunKey, "/v", "Owlid", "/t", "REG_SZ", "/d", `powershell.exe -NoProfile -WindowStyle Hidden -Command "` + ps + `"`, "/f"},
				{"reg", "add", winRunKey, "/v", "OwlidTray", "/t", "REG_SZ", "/d", `powershell.exe -NoProfile -WindowStyle Hidden -Command "` + tray + `"`, "/f"},
			},
			remove:    [][]string{{"reg", "delete", winRunKey, "/v", "Owlid", "/f"}, {"reg", "delete", winRunKey, "/v", "OwlidTray", "/f"}},
			status:    []string{"reg", "query", winRunKey, "/v", "Owlid"},
			startNow:  []string{"powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-Command", ps},
			startTray: []string{"powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-Command", tray},
		}
	case "darwin":
		plist := filepath.Join(home, "Library", "LaunchAgents", "dev.owlid.daemon.plist")
		return servicePlan{
			files: map[string]string{plist: fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.owlid.daemon</string>
  <key>ProgramArguments</key>
  <array><string>%s</string><string>daemon</string><string>--log</string><string>%s</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict>
</plist>
`, exe, logPath)},
			install: [][]string{{"launchctl", "load", "-w", plist}},
			remove:  [][]string{{"launchctl", "unload", "-w", plist}},
			status:  []string{"launchctl", "list", "dev.owlid.daemon"},
		}
	default: // linux and other systemd hosts
		unit := filepath.Join(home, ".config", "systemd", "user", "owlid.service")
		desktop := filepath.Join(home, ".config", "autostart", "owlid-tray.desktop") // the tray, in desktop sessions
		return servicePlan{
			files: map[string]string{desktop: fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Owlid tray\nExec=%s tray\nX-GNOME-Autostart-enabled=true\n", exe),
				unit: fmt.Sprintf(`[Unit]
Description=Owlid supervision daemon for AI coding agents

[Service]
ExecStart=%s daemon --log %s
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
`, exe, logPath)},
			install: [][]string{{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "enable", "--now", "owlid.service"}},
			remove:  [][]string{{"systemctl", "--user", "disable", "--now", "owlid.service"}},
			status:  []string{"systemctl", "--user", "is-enabled", "owlid.service"},
		}
	}
}

// runCommand is replaceable in tests.
var runCommand = func(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

func runService(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, serviceUsage)
		return ExitUsage
	}
	fs := flag.NewFlagSet("service", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	exe, _ := os.Executable()
	fs.StringVar(&exe, "exe", exe, "")
	dryRun := fs.Bool("dry-run", false, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		fmt.Fprint(stderr, serviceUsage)
		return ExitUsage
	}
	dir, err := paths.Dir()
	if err != nil {
		fmt.Fprintf(stderr, "owlid service: %v\n", err)
		return ExitError
	}
	home, _ := os.UserHomeDir()
	plan := planService(runtime.GOOS, exe, home, filepath.Join(dir, "daemon.log"))

	switch args[0] {
	case "install":
		if strings.Contains(filepath.ToSlash(exe), "/go-build") {
			fmt.Fprintln(stderr, "owlid service: this binary is a temporary `go run` build; install owlid first or pass --exe")
			return ExitError
		}
		if *dryRun {
			describePlan(stdout, plan.files, plan.install)
			return ExitOK
		}
		if _, err := paths.Ensure(); err != nil {
			fmt.Fprintf(stderr, "owlid service: %v\n", err)
			return ExitError
		}
		for path, content := range plan.files {
			err := os.MkdirAll(filepath.Dir(path), 0o755)
			if err == nil {
				err = os.WriteFile(path, []byte(content), 0o644)
			}
			if err != nil {
				fmt.Fprintf(stderr, "owlid service: %v\n", err)
				return ExitError
			}
		}
		for _, c := range plan.install {
			if err := runCommand(c[0], c[1:]...); err != nil {
				fmt.Fprintf(stderr, "owlid service: %s: %v\n", strings.Join(c, " "), err)
				return ExitError
			}
		}
		if plan.startNow != nil && !daemonRunning(dir) {
			if err := runCommand(plan.startNow[0], plan.startNow[1:]...); err != nil {
				fmt.Fprintf(stderr, "owlid service: start now: %v\n", err)
			}
		}
		if plan.startTray != nil {
			_ = runCommand(plan.startTray[0], plan.startTray[1:]...) // a second tray exits on its own
		}
		fmt.Fprintln(stdout, "autostart installed; the daemon starts at logon (log: "+filepath.Join(dir, "daemon.log")+")")
		return ExitOK
	case "uninstall":
		if *dryRun {
			describePlan(stdout, nil, plan.remove)
			return ExitOK
		}
		for _, c := range plan.remove {
			_ = runCommand(c[0], c[1:]...) // best effort: may already be gone
		}
		for path := range plan.files {
			_ = os.Remove(path)
		}
		fmt.Fprintln(stdout, "autostart removed (a running daemon keeps running until logout)")
		return ExitOK
	case "status":
		installed := runCommand(plan.status[0], plan.status[1:]...) == nil
		fmt.Fprintf(stdout, "autostart: %s\ndaemon:    %s\n", map[bool]string{true: "installed", false: "not installed"}[installed],
			map[bool]string{true: "running", false: "not running"}[daemonRunning(dir)])
		return ExitOK
	default:
		fmt.Fprint(stderr, serviceUsage)
		return ExitUsage
	}
}

func describePlan(w io.Writer, files map[string]string, cmds [][]string) {
	for path, content := range files {
		fmt.Fprintf(w, "write %s:\n%s\n", path, content)
	}
	for _, c := range cmds {
		fmt.Fprintf(w, "run: %s\n", strings.Join(c, " "))
	}
}

func daemonRunning(dir string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := ipc.Call(ctx, paths.Socket(dir), ipc.Request{Type: ipc.TypePing})
	return err == nil
}
