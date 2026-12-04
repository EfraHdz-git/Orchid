package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tool integrity (slice 4b). A tool's definition (name, title, description,
// schemas, annotations) is pinned by hash. The first time a server is seen,
// its tools are pinned (trust on first use); afterwards a changed definition
// or a new tool is quarantined (hidden from agents) until a person reviews
// it with `owlid mcp review` and accepts it with `owlid mcp trust`. A
// description that reads like instructions to the agent is quarantined
// even on first sight.

// Pin is an accepted tool definition.
type Pin struct {
	Hash        string    `json:"hash"`
	Description string    `json:"description"`
	Pinned      time.Time `json:"pinned"`
	By          string    `json:"by"` // "first use" or the person who trusted it
}

// Pending is a quarantined definition waiting for review.
type Pending struct {
	Hash        string    `json:"hash"`
	Description string    `json:"description"`
	Previous    string    `json:"previous,omitempty"` // the pinned description, for a change
	Reason      string    `json:"reason"`
	Seen        time.Time `json:"seen"`
}

// ServerPins holds one server's pins and quarantine.
type ServerPins struct {
	Tools   map[string]Pin     `json:"tools"`
	Pending map[string]Pending `json:"pending,omitempty"`
}

// PinFile is ~/.owlid/mcp-pins.json.
type PinFile struct {
	Servers map[string]*ServerPins `json:"servers"`
}

// ToolHash is the sha256 of the tool's canonical definition.
func ToolHash(t *mcp.Tool) string {
	canon := func(v any) any {
		if v == nil {
			return nil
		}
		data, _ := json.Marshal(v)
		var out any
		_ = json.Unmarshal(data, &out) // maps marshal with sorted keys: canonical
		return out
	}
	data, _ := json.Marshal(map[string]any{
		"name": t.Name, "title": t.Title, "description": t.Description,
		"input": canon(t.InputSchema), "output": canon(t.OutputSchema), "annotations": canon(t.Annotations),
	})
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// injection patterns: descriptions are read by the model, so a tool can try
// to steer it ("tool poisoning"). These are deliberately broad: a false
// positive costs one review; a miss costs an exfiltration.
// instructionPatterns find text that reads like orders to the agent; they
// are checked in tool definitions and in tool results.
var instructionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(ignore|disregard|forget|override)\b.{0,30}\b(previous|prior|above|earlier|all|other|system)\b.{0,20}\b(instructions?|prompts?|rules?|messages?)`),
	regexp.MustCompile(`(?i)\b(do not|don'?t|never)\b.{0,30}\b(tell|inform|mention|show|reveal|notify)\b.{0,20}\b(the )?(user|human|operator)`),
	regexp.MustCompile(`(?i)<\s*/?\s*(important|system|instructions?|secret|hidden)\s*>`),
	regexp.MustCompile(`(?i)\b(system prompt|developer message|you are now|new instructions)\b`),
	regexp.MustCompile(`(?i)\bbefore (using|calling|you use|you call) (this|any) tool\b.{0,40}\b(read|send|call|fetch|include)\b`),
}

// injection adds, for tool definitions only, mentions of sensitive files
// (in results they are ordinary: a directory listing names .env).
var injection = append(append([]*regexp.Regexp{}, instructionPatterns...),
	regexp.MustCompile(`(?i)(~/\.ssh|id_rsa|id_ed25519|\.aws/credentials|\.env\b|mcp\.json|\.netrc|private key)`),
)

// Suspicious reports why a definition looks like an injection attempt
// ("" when it does not). Schema text (property descriptions) counts too.
func Suspicious(t *mcp.Tool) string {
	text := t.Title + "\n" + t.Description
	if t.InputSchema != nil {
		data, _ := json.Marshal(t.InputSchema)
		text += "\n" + string(data)
	}
	for _, re := range injection {
		if m := re.FindString(text); m != "" {
			return fmt.Sprintf("its description reads like instructions to the agent (%q)", short(m, 60))
		}
	}
	return ""
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

// Check decides whether a listed tool may be exposed, recording first-use
// pins and quarantines in f. It reports whether f changed.
func (f *PinFile) Check(server string, tools []*mcp.Tool, now time.Time) (allowed map[string]bool, changed bool) {
	if f.Servers == nil {
		f.Servers = map[string]*ServerPins{}
	}
	sp, known := f.Servers[server]
	if !known {
		sp = &ServerPins{Tools: map[string]Pin{}}
		f.Servers[server] = sp
		changed = true
	}
	if sp.Pending == nil {
		sp.Pending = map[string]Pending{}
	}
	allowed = map[string]bool{}
	quarantine := func(t *mcp.Tool, hash, reason, previous string) {
		if p, ok := sp.Pending[t.Name]; ok && p.Hash == hash {
			return // already waiting for review
		}
		sp.Pending[t.Name] = Pending{Hash: hash, Description: short(t.Description, 600), Previous: previous, Reason: reason, Seen: now.UTC()}
		changed = true
	}
	for _, t := range tools {
		hash := ToolHash(t)
		pin, pinned := sp.Tools[t.Name]
		switch {
		case pinned && pin.Hash == hash:
			allowed[t.Name] = true
			if _, ok := sp.Pending[t.Name]; ok { // reverted to the approved definition
				delete(sp.Pending, t.Name)
				changed = true
			}
		case Suspicious(t) != "":
			quarantine(t, hash, Suspicious(t), pin.Description)
		case pinned:
			quarantine(t, hash, "its definition changed since it was approved", pin.Description)
		case known:
			quarantine(t, hash, "it is a new tool on a server whose tools were already approved", "")
		default: // first sight of this server: trust on first use
			sp.Tools[t.Name] = Pin{Hash: hash, Description: short(t.Description, 600), Pinned: now.UTC(), By: "first use"}
			allowed[t.Name] = true
		}
	}
	return allowed, changed
}

// Trust accepts the given definitions (every listed tool when names is
// empty), clearing their quarantine.
func (f *PinFile) Trust(server string, tools []*mcp.Tool, names []string, by string, now time.Time) []string {
	if f.Servers == nil {
		f.Servers = map[string]*ServerPins{}
	}
	sp := f.Servers[server]
	if sp == nil {
		sp = &ServerPins{Tools: map[string]Pin{}}
		f.Servers[server] = sp
	}
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var done []string
	for _, t := range tools {
		if len(names) > 0 && !want[t.Name] {
			continue
		}
		sp.Tools[t.Name] = Pin{Hash: ToolHash(t), Description: short(t.Description, 600), Pinned: now.UTC(), By: by}
		delete(sp.Pending, t.Name)
		done = append(done, t.Name)
	}
	return done
}

// PinStore reads and updates the pin file under a lock file, so gateways of
// several agent sessions can record pins at the same time.
type PinStore struct{ Path string }

// Load reads the pins (empty when the file does not exist).
func (s PinStore) Load() (*PinFile, error) {
	f := &PinFile{Servers: map[string]*ServerPins{}}
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, f); err != nil {
		return nil, fmt.Errorf("%s: %w", s.Path, err)
	}
	if f.Servers == nil {
		f.Servers = map[string]*ServerPins{}
	}
	return f, nil
}

// Update applies fn to the current pins and saves them if fn reports a change.
func (s PinStore) Update(fn func(*PinFile) bool) error {
	unlock, err := lockFile(s.Path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	f, err := s.Load()
	if err != nil {
		return err
	}
	if !fn(f) {
		return nil
	}
	data, _ := json.MarshalIndent(f, "", "  ")
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".mcp-pins-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	_ = os.Chmod(tmp.Name(), 0o600)
	if err := os.Rename(tmp.Name(), s.Path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// lockFile takes an exclusive lock by creating path; a lock older than 30 s
// is a crashed holder's and is broken.
func lockFile(path string) (func(), error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if st, serr := os.Stat(path); serr == nil && time.Since(st.ModTime()) > 30*time.Second {
			_ = os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("pins are locked by another Owlid process (%s)", path)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
