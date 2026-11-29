// Package argx reads tool arguments defensively for adapters whose agents
// change argument names between releases (Antigravity renamed its file
// tools once already; Cursor's preToolUse inputs are loosely documented).
package argx

import (
	"strings"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// Strings returns the non-empty string values of args whose key matches any
// of keys, ignoring case, in the order of keys.
func Strings(args map[string]any, keys ...string) []string {
	var out []string
	for _, want := range keys {
		for k, v := range args {
			if s, ok := v.(string); ok && s != "" && strings.EqualFold(k, want) {
				out = append(out, s)
			}
		}
	}
	return out
}

// First returns the first match of Strings, or "".
func First(args map[string]any, keys ...string) string {
	if s := Strings(args, keys...); len(s) > 0 {
		return s[0]
	}
	return ""
}

// PathKeys are argument names that carry file paths, documented or observed
// across agents.
var PathKeys = []string{
	"path", "file_path", "filePath", "absolutePath", "targetFile", "target_file", "target", "file",
	"directoryPath", "directory", "target_directory", "searchDirectory", "searchPath",
	"source", "destination", "sourcePath", "destinationPath", "from", "to", "newPath", "oldPath",
}

// CommandKeys are argument names that carry a shell command line.
var CommandKeys = []string{"commandLine", "command", "cmd"}

// Unresolved downgrades a call whose target could not be read (a file tool
// with no path, a shell call with no command) to KindOther, so the policy's
// default (escalate) decides instead of a broad allow such as files.write.
// It reports whether it did.
func Unresolved(tc *event.ToolCall) bool {
	n := tc.Normalized
	switch {
	case (tc.Kind == event.KindFileRead || tc.Kind == event.KindFileWrite) && len(n.Paths) == 0,
		tc.Kind == event.KindShell && strings.TrimSpace(n.Command) == "":
		tc.Kind = event.KindOther
		return true
	}
	return false
}
