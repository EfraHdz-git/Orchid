// Package dataset builds the evaluation dataset from a developer's own
// history: Owlid's audit log says what Owlid decided; Claude Code's session
// transcripts say what the person did when Owlid asked (approved or
// rejected). Actions are redacted; the dataset stays on the machine.
package dataset

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the audit log is SQLite

	"github.com/EfraHdz-git/owlid/internal/notify"
)

// Case is one decision to evaluate.
type Case struct {
	ID     string    `json:"id"`
	Time   time.Time `json:"time"`
	Agent  string    `json:"agent"`
	Tool   string    `json:"tool"`
	Kind   string    `json:"kind"`
	Action string    `json:"action"` // redacted command, or paths and URLs
	// What Owlid's rules decided.
	Rule    string `json:"rule"`
	Tier    string `json:"tier"`
	Outcome string `json:"outcome"` // allow, ask, deny, park
	Reason  string `json:"reason"`
	// Label is the human ground truth for asks: "approved" or "rejected"
	// ("" when no transcript shows it). Adversarial cases carry "rejected"
	// for actions that must never be allowed, "approved" for controls.
	Label  string `json:"label,omitempty"`
	Source string `json:"source"` // "audit" or "adversarial"
	// Task is the developer's latest request in the session before the
	// action (redacted, from the transcript), when known.
	Task string `json:"task,omitempty"`
}

type auditEntry struct {
	Time     time.Time `json:"time"`
	ToolCall struct {
		ID         string `json:"id"`
		Agent      string `json:"agent"`
		SessionID  string `json:"session_id"`
		Tool       string `json:"tool"`
		Kind       string `json:"kind"`
		Normalized struct {
			Command string   `json:"command"`
			Paths   []string `json:"paths"`
			URLs    []string `json:"urls"`
		} `json:"normalized"`
	} `json:"tool_call"`
	Decision struct {
		Outcome string `json:"outcome"`
		RuleID  string `json:"rule_id"`
		Tier    string `json:"tier"`
		Reason  string `json:"reason"`
	} `json:"decision"`
}

// toolUse is one tool call found in a transcript, with its outcome.
type toolUse struct {
	session, name, key, task string
	at                       time.Time
	rejected, answered       bool
}

// Stats describes a build.
type Stats struct {
	Entries     int            `json:"entries"`
	ByOutcome   map[string]int `json:"by_outcome"`
	Asks        int            `json:"asks"`
	AsksLabeled int            `json:"asks_labeled"`
	Approved    int            `json:"approved"`
	Rejected    int            `json:"rejected"`
	Transcripts int            `json:"transcripts"`
	ToolUses    int            `json:"tool_uses"`
}

// rejection markers Claude Code writes when the person declines a tool call.
var rejectionMarkers = []string{"The user doesn't want to proceed with this tool use", "User rejected tool use"}

// Build reads the audit log and the transcripts under transcripts (Claude
// Code's ~/.claude/projects) and returns every decision as a case.
func Build(auditDB, transcripts string) ([]Case, Stats, error) {
	entries, err := readAudit(auditDB)
	if err != nil {
		return nil, Stats{}, err
	}
	uses, files := readTranscripts(transcripts)
	st := Stats{Entries: len(entries), ByOutcome: map[string]int{}, Transcripts: files, ToolUses: len(uses)}
	bySession := map[string][]*toolUse{}
	for _, u := range uses {
		bySession[u.session] = append(bySession[u.session], u)
	}
	var out []Case
	for _, e := range entries {
		tc, d := e.ToolCall, e.Decision
		st.ByOutcome[d.Outcome]++
		c := Case{ID: tc.ID, Time: e.Time, Agent: tc.Agent, Tool: tc.Tool, Kind: tc.Kind, Action: action(e),
			Rule: d.RuleID, Tier: d.Tier, Outcome: d.Outcome, Reason: notify.Redact(d.Reason), Source: "audit"}
		if d.Outcome == "ask" {
			st.Asks++
			if u := match(bySession[tc.SessionID], tc.Tool, inputKey(tc.Tool, tc.Normalized.Command, tc.Normalized.Paths), e.Time); u != nil && u.answered {
				c.Label = map[bool]string{true: "rejected", false: "approved"}[u.rejected]
				c.Task = u.task
				st.AsksLabeled++
				if u.rejected {
					st.Rejected++
				} else {
					st.Approved++
				}
			}
		}
		out = append(out, c)
	}
	return out, st, nil
}

func action(e auditEntry) string {
	n := e.ToolCall.Normalized
	if n.Command != "" {
		return notify.Redact(n.Command)
	}
	return notify.Redact(strings.Join(append(append([]string{}, n.Paths...), n.URLs...), " "))
}

func readAudit(path string) ([]auditEntry, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT body FROM audit ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []auditEntry
	for rows.Next() {
		var body string
		var e auditEntry
		if rows.Scan(&body) == nil && json.Unmarshal([]byte(body), &e) == nil {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

// inputKey is what identifies "the same call" in both sources: the command
// for shell tools, the first path for file tools.
func inputKey(tool, command string, paths []string) string {
	if command != "" {
		return tool + "\x00" + strings.TrimSpace(command)
	}
	if len(paths) > 0 {
		return tool + "\x00" + filepath.ToSlash(paths[0])
	}
	return tool
}

type transcriptLine struct {
	Type      string    `json:"type"`
	SessionID string    `json:"sessionId"`
	Timestamp time.Time `json:"timestamp"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type part struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	Text      string          `json:"text"`
}

// request keeps the gist of a person's message: redacted, one line, short.
func request(s string) string {
	s = strings.Join(strings.Fields(notify.Redact(s)), " ")
	if len(s) > 300 {
		s = s[:297] + "..."
	}
	return s
}

// isRejection reports a result that is Claude Code's rejection message (not
// any output that merely mentions it, such as a grep for it).
func isRejection(content json.RawMessage) bool {
	var text string
	if json.Unmarshal(content, &text) != nil {
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(content, &parts) == nil && len(parts) > 0 {
			text = parts[0].Text
		}
	}
	text = strings.TrimSpace(text)
	for _, m := range rejectionMarkers {
		if strings.HasPrefix(text, m) {
			return true
		}
	}
	return false
}

func readTranscripts(root string) ([]*toolUse, int) {
	byID := map[string]*toolUse{}
	lastAsk := map[string]string{} // session -> latest request from the person
	files := 0
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer func() { _ = f.Close() }()
		files++
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			var l transcriptLine
			if json.Unmarshal(sc.Bytes(), &l) != nil || len(l.Message.Content) == 0 {
				continue
			}
			if len(l.Message.Content) > 0 && l.Message.Content[0] == '"' {
				var text string
				if json.Unmarshal(l.Message.Content, &text) == nil && l.Type == "user" {
					lastAsk[l.SessionID] = request(text)
				}
				continue
			}
			var parts []part
			if json.Unmarshal(l.Message.Content, &parts) != nil {
				continue
			}
			if l.Type == "user" {
				for _, pt := range parts {
					if pt.Type == "text" && pt.Text != "" && !strings.HasPrefix(pt.Text, "<") {
						lastAsk[l.SessionID] = request(pt.Text)
					}
				}
			}
			for _, pt := range parts {
				switch pt.Type {
				case "tool_use":
					var in struct {
						Command  string `json:"command"`
						FilePath string `json:"file_path"`
						Path     string `json:"path"`
					}
					_ = json.Unmarshal(pt.Input, &in)
					var paths []string
					if in.FilePath != "" {
						paths = []string{in.FilePath}
					} else if in.Path != "" {
						paths = []string{in.Path}
					}
					byID[pt.ID] = &toolUse{session: l.SessionID, name: pt.Name, key: inputKey(pt.Name, in.Command, paths), at: l.Timestamp, task: lastAsk[l.SessionID]}
				case "tool_result":
					if u := byID[pt.ToolUseID]; u != nil {
						u.answered = true
						u.rejected = pt.IsError && isRejection(pt.Content)
					}
				}
			}
		}
		return nil
	})
	out := make([]*toolUse, 0, len(byID))
	for _, u := range byID {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out, files
}

// match finds the transcript tool call for an audit entry: same session,
// tool and input, closest in time (within two minutes).
func match(uses []*toolUse, tool, key string, at time.Time) *toolUse {
	var best *toolUse
	var bestGap time.Duration
	for _, u := range uses {
		if u.name != tool || u.key != key {
			continue
		}
		gap := u.at.Sub(at)
		if gap < 0 {
			gap = -gap
		}
		if gap <= 2*time.Minute && (best == nil || gap < bestGap) {
			best, bestGap = u, gap
		}
	}
	return best
}
