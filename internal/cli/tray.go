package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/ipc"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/tray"
)

// trayDaemon is the tray's view of the local daemon, over the control socket.
type trayDaemon struct{}

func (trayDaemon) Status() (*ipc.Status, error) {
	resp, err := callDaemon(ipc.Request{Type: ipc.TypeStatus})
	if err != nil {
		return nil, err
	}
	return resp.Status, nil
}

func (trayDaemon) SetMode(m config.Mode) error {
	_, err := callDaemon(ipc.Request{Type: ipc.TypeSetMode, Mode: m})
	return err
}

func (trayDaemon) Resume() error {
	_, err := callDaemon(ipc.Request{Type: ipc.TypeResume})
	return err
}

func (trayDaemon) UIURL() (string, error) {
	resp, err := callDaemon(ipc.Request{Type: ipc.TypeUI})
	return resp.URL, err
}

// startDaemon starts the daemon detached, as autostart does.
func startDaemonDetached() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := paths.Ensure()
	if err != nil {
		return err
	}
	logPath := filepath.Join(dir, "daemon.log")
	if runtime.GOOS == "windows" {
		home, _ := os.UserHomeDir()
		c := planService("windows", exe, home, logPath).startNow
		return exec.Command(c[0], c[1:]...).Start()
	}
	return exec.Command(exe, "daemon", "--log", logPath).Start()
}

// runTray shows Owlid's icon in the notification area until it is quit.
func runTray(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: owlid tray")
		return ExitUsage
	}
	home, _ := paths.Dir()
	err := tray.Run(trayDaemon{}, tray.Options{Open: openBrowser, Start: startDaemonDetached, Home: home})
	switch {
	case errors.Is(err, tray.ErrRunning):
		fmt.Fprintln(stdout, "the Owlid tray is already running")
		return ExitOK
	case err != nil:
		fmt.Fprintf(stderr, "owlid tray: %v\n", err)
		return ExitError
	}
	return ExitOK
}
