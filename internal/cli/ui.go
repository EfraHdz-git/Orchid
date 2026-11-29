package cli

import (
	"fmt"
	"io"
	"os/exec"
	"runtime"

	"github.com/EfraHdz-git/owlid/internal/ipc"
)

// openBrowser is replaceable in tests.
var openBrowser = func(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}

// runUI asks the daemon for the UI address (its session token exists only
// in the daemon's memory) and opens it in the browser.
func runUI(args []string, stdout, stderr io.Writer) int {
	printOnly := len(args) == 1 && args[0] == "--print"
	if len(args) > 1 || (len(args) == 1 && !printOnly) {
		fmt.Fprintln(stderr, "usage: owlid ui [--print]")
		return ExitUsage
	}
	resp, err := callDaemon(ipc.Request{Type: ipc.TypeUI})
	if err != nil {
		fmt.Fprintf(stderr, "owlid ui: %v\n", err)
		return ExitError
	}
	if printOnly {
		fmt.Fprintln(stdout, resp.URL)
		return ExitOK
	}
	if err := openBrowser(resp.URL); err != nil {
		fmt.Fprintf(stdout, "open this address in your browser:\n%s\n", resp.URL)
		return ExitOK
	}
	fmt.Fprintln(stdout, "opened the Owlid UI in your browser")
	return ExitOK
}
