package tray

// singleInstance: on Linux the desktop keeps tray icons apart; a second
// tray is harmless.
func singleInstance(string) (func(), error) { return func() {}, nil }
