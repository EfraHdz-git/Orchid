//go:build !windows && !linux

package tray

import "errors"

// Run is not available here yet (the macOS menu bar needs a cgo build).
func Run(Daemon, Options) error {
	return errors.New("the tray icon is not available on this system yet; use: owlid status, owlid ui")
}
