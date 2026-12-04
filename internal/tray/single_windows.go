package tray

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"golang.org/x/sys/windows"
)

// singleInstance holds a named mutex per Owlid home while the tray runs.
func singleInstance(home string) (func(), error) {
	h8 := sha256.Sum256([]byte(home))
	name, _ := windows.UTF16PtrFromString(`Local\OwlidTray-` + hex.EncodeToString(h8[:4]))
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, ErrRunning
	}
	if err != nil {
		return func() {}, nil // could not check: run anyway
	}
	return func() { _ = windows.CloseHandle(h) }, nil
}
