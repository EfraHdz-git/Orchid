package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/EfraHdz-git/owlid/internal/approval"
)

// OpenTelemetry export (phase 6): the hub sends requests, decisions and
// security findings as OTLP log records (HTTP, JSON encoding) to the
// company's collector, so they land in the observability or SIEM stack the
// company already runs. The endpoint is set by an admin and may be private
// (collectors usually are); redirects are never followed. Actions are
// redacted as everywhere on the hub.

// OTel is the company's collector settings (settings key "otel").
type OTel struct {
	Enabled  bool              `json:"enabled"`
	Endpoint string            `json:"endpoint"` // e.g. https://otel.internal:4318/v1/logs
	Headers  map[string]string `json:"headers,omitempty"`
}

func (s *Store) OTel(ctx context.Context) OTel {
	var o OTel
	if v := s.setting(ctx, "otel"); v != "" {
		_ = json.Unmarshal([]byte(v), &o)
	}
	return o
}

var otelClient = &http.Client{Timeout: 10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type otelAttr struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

func attrs(m map[string]any) []otelAttr {
	out := make([]otelAttr, 0, len(m))
	for k, v := range m {
		switch x := v.(type) {
		case int:
			out = append(out, otelAttr{k, map[string]any{"intValue": fmt.Sprint(x)}})
		case bool:
			out = append(out, otelAttr{k, map[string]any{"boolValue": x}})
		default:
			if s := fmt.Sprint(x); s != "" {
				out = append(out, otelAttr{k, map[string]any{"stringValue": s}})
			}
		}
	}
	return out
}

var otelSeverity = map[string]int{"low": 9, "medium": 13, "high": 17, "critical": 21} // INFO, WARN, ERROR, FATAL

// otelLog sends one log record in the background (no retries: telemetry).
func (s *Server) otelLog(ctx context.Context, event, severity, body string, fields map[string]any) {
	o := s.store.OTel(ctx)
	if !o.Enabled || o.Endpoint == "" {
		return
	}
	fields["event.name"] = event
	rec := map[string]any{"timeUnixNano": fmt.Sprint(time.Now().UnixNano()), "severityNumber": otelSeverity[severity],
		"severityText": strings.ToUpper(severity), "body": map[string]any{"stringValue": body}, "attributes": attrs(fields)}
	payload, _ := json.Marshal(map[string]any{"resourceLogs": []any{map[string]any{
		"resource":  map[string]any{"attributes": attrs(map[string]any{"service.name": "owlid-hub", "owlid.hub": s.cfg.URL})},
		"scopeLogs": []any{map[string]any{"scope": map[string]any{"name": "owlid"}, "logRecords": []any{rec}}},
	}}})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.Endpoint, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range o.Headers {
			req.Header.Set(k, v)
		}
		res, err := otelClient.Do(req)
		if err != nil {
			s.log.Warn("otel export failed", "err", err)
			return
		}
		_ = res.Body.Close()
		if res.StatusCode >= 300 {
			s.log.Warn("otel collector refused", "status", res.StatusCode)
		}
	}()
}

// otelRequest records a request being raised or decided.
func (s *Server) otelRequest(ctx context.Context, req *Request, event string) {
	var ar approval.Request
	_ = json.Unmarshal(req.Data, &ar)
	f := map[string]any{"owlid.request.id": req.ID, "owlid.risk": req.Tier, "owlid.rule": ar.Hit.RuleID, "owlid.status": req.Status,
		"owlid.agent": string(ar.ToolCall.Agent), "owlid.tool": ar.ToolCall.Tool, "owlid.device.id": req.DeviceID,
		"owlid.approvers": strings.Join(req.Approvers, ","), "owlid.decided_by": req.DecidedBy, "owlid.via": req.Via}
	body := truncate(rawAction(ar), 500)
	sev := req.Tier
	if event == "owlid.request.decided" {
		sev = "low"
	}
	s.otelLog(ctx, event, sev, body, f)
}

// otelFinding records a security finding.
func (s *Server) otelFinding(ctx context.Context, f StoredFinding) {
	s.otelLog(ctx, "owlid.finding", f.Severity, f.Summary, map[string]any{"owlid.finding.id": f.ID, "owlid.finding.kind": f.Kind,
		"owlid.severity": f.Severity, "owlid.device.id": f.DeviceID})
}

func (s *Server) consoleOTel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	o := s.store.OTel(r.Context())
	for k := range o.Headers {
		o.Headers[k] = "(set)" // header values are secrets (API keys): never shown back
	}
	writeJSON(w, o)
}

func (s *Server) consoleSetOTel(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	old := s.store.OTel(r.Context())
	var in OTel
	if decode(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if in.Enabled {
		u, err := url.Parse(in.Endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			fail(w, http.StatusBadRequest, "the endpoint must be an http(s) URL, like https://otel.internal:4318/v1/logs")
			return
		}
	}
	for k, v := range in.Headers {
		if v == "(set)" { // unchanged secret
			in.Headers[k] = old.Headers[k]
		}
	}
	v, _ := json.Marshal(in)
	if err := s.store.setSetting(r.Context(), "otel", string(v)); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("otel settings", "enabled", in.Enabled, "by", admin.Name)
	writeJSON(w, map[string]bool{"ok": true})
}
