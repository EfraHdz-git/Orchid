package ui

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/EfraHdz-git/owlid/internal/audit"
	"github.com/EfraHdz-git/owlid/internal/config"
	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/policy"
	"github.com/EfraHdz-git/owlid/internal/qrcode"
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

type statusView struct {
	Daemon    any      `json:"daemon"`
	Profile   string   `json:"profile"`
	Notifiers []string `json:"notifiers"`
	User      string   `json:"user"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	v := statusView{Daemon: s.backend.Status(), User: s.backend.User()}
	if cfg, err := config.Load(s.stateDir); err == nil {
		v.Profile, v.Notifiers = cfg.Profile, cfg.Notifiers()
	}
	writeJSON(w, v)
}

// walkup returns the QR for an open request routed to approvers, so a
// supervisor standing at this machine can scan it and decide on the hub
// with their own passkey (the walk-up override).
func (s *Server) walkup(w http.ResponseWriter, r *http.Request) {
	st := s.backend.Status()
	if st == nil || st.HubURL == "" {
		fail(w, http.StatusConflict, "this machine is not linked to a hub (owlid login)")
		return
	}
	for _, q := range s.backend.OpenApprovals() {
		if q.ID != r.PathValue("id") {
			continue
		}
		if len(q.Hit.Approvers) == 0 {
			fail(w, http.StatusConflict, "only requests routed to approvers use the walk-up override")
			return
		}
		url := st.HubURL + "/r/" + q.ID
		rows, err := qrcode.Rows(url)
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, map[string]any{"url": url, "rows": rows})
		return
	}
	fail(w, http.StatusNotFound, "no open request with that id")
}

func (s *Server) dismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || body.ID == "" {
		fail(w, http.StatusBadRequest, "body must be {\"id\": \"...\"}")
		return
	}
	if !s.backend.DismissSignal(body.ID) {
		fail(w, http.StatusNotFound, "no such signal (waiting requests clear when they are answered)")
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) approvals(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.backend.OpenApprovals())
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if action != "approve" && action != "deny" {
		fail(w, http.StatusNotFound, "action must be approve or deny")
		return
	}
	err := s.backend.Resolve(r.PathValue("id"), action == "approve", "local-ui:"+s.backend.User(), event.SurfaceLocalUI)
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	s.log.Info("approval resolved in the local UI", "id", r.PathValue("id"), "action", action)
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) mode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode config.Mode `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if err := s.backend.SetMode(body.Mode); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, s.backend.Status())
}

// row is one audit entry flattened for the UI.
type row struct {
	Seq       int64          `json:"seq"`
	Time      time.Time      `json:"time"`
	Agent     event.Agent    `json:"agent"`
	Session   string         `json:"session"`
	Cwd       string         `json:"cwd"`
	Tool      string         `json:"tool"`
	Kind      event.Kind     `json:"kind"`
	Target    string         `json:"target"`
	Presence  event.Presence `json:"presence"`
	Decision  event.Decision `json:"decision"`
	Machine   string         `json:"machine"`
	Shell     string         `json:"shell,omitempty"`
	Approvers []string       `json:"approvers,omitempty"`
}

func (s *Server) loadRows(r *http.Request, limit int) ([]row, error) {
	rows, err := s.store.Rows(r.Context(), limit)
	if err != nil {
		return nil, err
	}
	out := make([]row, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- { // newest first
		var e audit.Entry
		if json.Unmarshal([]byte(rows[i].Body), &e) != nil {
			continue
		}
		tc := e.ToolCall
		target := tc.Normalized.Command
		if target == "" && len(tc.Normalized.Paths) > 0 {
			target = tc.Normalized.Paths[0]
		}
		if target == "" && len(tc.Normalized.URLs) > 0 {
			target = tc.Normalized.URLs[0]
		}
		out = append(out, row{Seq: rows[i].Seq, Time: e.Time, Agent: tc.Agent, Session: tc.SessionID, Cwd: tc.Cwd,
			Tool: tc.Tool, Kind: tc.Kind, Target: target, Presence: tc.Presence, Decision: e.Decision,
			Machine: tc.MachineID, Shell: tc.Normalized.Shell, Approvers: e.Decision.Approvers})
	}
	return out, nil
}

func (s *Server) auditRows(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	rows, err := s.loadRows(r, limit)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, rows)
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.Verify(r.Context())
	v := map[string]any{"entries": n, "valid": err == nil}
	if err != nil {
		v["error"] = err.Error()
	}
	writeJSON(w, v)
}

type sessionView struct {
	ID     string         `json:"id"`
	Agent  event.Agent    `json:"agent"`
	Cwd    string         `json:"cwd"`
	First  time.Time      `json:"first"`
	Last   time.Time      `json:"last"`
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request) {
	rows, err := s.loadRows(r, 5000)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	by := map[string]*sessionView{}
	for _, x := range rows {
		key := string(x.Agent) + "/" + x.Session
		v := by[key]
		if v == nil {
			v = &sessionView{ID: x.Session, Agent: x.Agent, Cwd: x.Cwd, First: x.Time, Last: x.Time, Counts: map[string]int{}}
			by[key] = v
		}
		if x.Time.Before(v.First) {
			v.First = x.Time
		}
		if x.Time.After(v.Last) {
			v.Last = x.Time
		}
		v.Counts[string(x.Decision.Outcome)]++
		v.Total++
	}
	out := make([]*sessionView, 0, len(by))
	for _, v := range by {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	writeJSON(w, out)
}

func (s *Server) policyTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command string `json:"command"`
		Shell   string `json:"shell"`
		Cwd     string `json:"cwd"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || body.Command == "" {
		fail(w, http.StatusBadRequest, "command is required")
		return
	}
	tc := &event.ToolCall{Tool: "Bash", Kind: event.KindShell, Cwd: body.Cwd,
		Normalized: event.Normalized{Command: body.Command}}
	if body.Shell == policy.ShellPowerShell {
		tc.Tool, tc.Normalized.Shell = "PowerShell", policy.ShellPowerShell
	}
	p, problems := policy.LoadBestEffort(policy.LayerPaths(body.Cwd)...)
	v := policy.NewEvaluator(p).Evaluate(tc)
	resp := map[string]any{"verdict": v}
	if len(problems) > 0 {
		resp["warning"] = "some policy layers did not load; built-in and valid layers were used"
	}
	writeJSON(w, resp)
}
