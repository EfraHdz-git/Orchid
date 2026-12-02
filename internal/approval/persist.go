package approval

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Persistence: parked requests and one-time grants outlive the daemon
// (a laptop restarts overnight, the approver answers in the morning, and
// the retry still passes). Waiting requests are not saved: they belong to a
// live hook call that ends with the process.

type savedParked struct {
	Req Request `json:"request"`
	Key string  `json:"key"`
}

type savedGrant struct {
	Key     string    `json:"key"`
	Expires time.Time `json:"expires"`
	By      string    `json:"by"`
	// Answers of a question answered while parked.
	Answers map[string]string `json:"answers,omitempty"`
}

type savedState struct {
	Parked []savedParked `json:"parked"`
	Grants []savedGrant  `json:"grants"`
}

// Persist loads parked requests and grants from path (if it exists) and
// saves them there on every change. The file holds shareable tool calls
// only (class A data removed) and is private to the user.
func (m *Manager) Persist(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st savedState
	if err := json.Unmarshal(data, &st); err != nil {
		return err
	}
	for _, p := range st.Parked {
		p.Req.Parked = true
		m.open[p.Req.ID] = &entry{req: p.Req, key: p.Key}
	}
	for _, g := range st.Grants {
		m.grants[g.Key] = grant{expires: g.Expires, by: g.By, answers: g.Answers}
	}
	m.purgeLocked()
	return nil
}

// saveLocked writes the state atomically; errors are ignored (the state
// is a convenience, and every decision is in the audit log anyway).
func (m *Manager) saveLocked() {
	if m.path == "" {
		return
	}
	st := savedState{Parked: []savedParked{}, Grants: []savedGrant{}}
	for _, e := range m.open {
		if !e.waiting {
			st.Parked = append(st.Parked, savedParked{Req: e.req, Key: e.key})
		}
	}
	for k, g := range m.grants {
		st.Grants = append(st.Grants, savedGrant{Key: k, Expires: g.expires, By: g.by, Answers: g.answers})
	}
	data, _ := json.Marshal(st)
	tmp, err := os.CreateTemp(filepath.Dir(m.path), ".approvals-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	_ = os.Chmod(tmp.Name(), 0o600)
	if os.Rename(tmp.Name(), m.path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
