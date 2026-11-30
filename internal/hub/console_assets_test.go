package hub

import (
	"io/fs"
	"regexp"
	"testing"
)

// Every asset the console's index.html references must be embedded. A build
// once shipped without its stylesheet (the file was still being synced by
// OneDrive when the binary was built).
func TestConsoleAssetsEmbedded(t *testing.T) {
	index, err := fs.ReadFile(consoleFS, "console/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	refs := regexp.MustCompile(`/console/(assets/[^"]+\.(?:js|css))`).FindAllStringSubmatch(string(index), -1)
	if len(refs) < 2 {
		t.Fatalf("index.html references %d assets", len(refs))
	}
	for _, m := range refs {
		if _, err := fs.Stat(consoleFS, "console/dist/"+m[1]); err != nil {
			t.Errorf("index.html references %s, which is not embedded", m[1])
		}
	}
}
