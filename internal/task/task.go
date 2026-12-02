// Package task finds what the developer last asked their agent for, so the
// lead agent can judge an escalation against the work in progress. It is
// data class A (a prompt): it leaves the machine only when the company turns
// on task context for the lead agent, redacted and cut to MaxLen.
package task

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/redact"
)

// MaxLen is the longest task shared.
const MaxLen = 300

// tail is how much of the end of a transcript is read: the latest request
// is near the end, and transcripts grow to hundreds of megabytes.
const tail = 4 << 20

// Clean redacts credentials, collapses whitespace and cuts to MaxLen.
func Clean(s string) string {
	s = strings.Join(strings.Fields(redact.String(s)), " ")
	if len(s) > MaxLen {
		s = s[:MaxLen-3] + "..."
	}
	return s
}

// Latest returns the developer's latest request in a Claude Code or Codex session
// transcript (JSONL), cleaned, or "" when there is none or the file cannot
// be read. Only lines that are the person's own messages are used.
func Latest(path string) string {
	if !strings.HasSuffix(path, ".jsonl") {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := readTail(f)
	if err != nil {
		return ""
	}
	last := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), tail)
	for sc.Scan() {
		if t := userText(sc.Bytes()); t != "" {
			last = t
		}
	}
	return Clean(last)
}

func readTail(f *os.File) ([]byte, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := max(st.Size()-tail, 0)
	data := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(data, off); err != nil && err != io.EOF {
		return nil, err
	}
	if off > 0 { // drop the partial first line
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return data, nil
}

// userText is the text of a transcript line written by the person: a user
// message whose content is a string, or its text parts. Tool results and
// injected context (text starting with "<") are not the person's words.
func userText(line []byte) string {
	var l struct {
		Type    string `json:"type"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct { // Codex rollout: a response_item holding a message
			Type    string `json:"type"`
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &l) != nil {
		return ""
	}
	if l.Type == "response_item" && l.Payload.Type == "message" && l.Payload.Role == "user" {
		var out []string
		for _, c := range l.Payload.Content {
			if c.Type == "input_text" && c.Text != "" && !strings.HasPrefix(strings.TrimSpace(c.Text), "<") {
				out = append(out, c.Text)
			}
		}
		return strings.Join(out, " ")
	}
	if l.Type != "user" || len(l.Message.Content) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(l.Message.Content, &text) == nil {
		if strings.HasPrefix(strings.TrimSpace(text), "<") {
			return ""
		}
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(l.Message.Content, &parts) != nil {
		return ""
	}
	var out []string
	for _, p := range parts {
		if p.Type == "text" && p.Text != "" && !strings.HasPrefix(strings.TrimSpace(p.Text), "<") {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, " ")
}
