package daemon

import (
	"context"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/hub"
	"github.com/EfraHdz-git/owlid/internal/monitor"
	"github.com/EfraHdz-git/owlid/internal/redact"
	"github.com/EfraHdz-git/owlid/internal/stats"
)

// securitySignals runs the security detectors on a decision and reports
// what they find, plus suspicious high-risk actions as indicators, to the
// hub (which correlates them across machines). Never blocks the agent.
func (d *Daemon) securitySignals(tc *event.ToolCall, dec event.Decision) {
	fs := d.monitor.Observe(tc, dec)
	for _, f := range fs {
		d.log.Warn("security finding", "kind", f.Kind, "severity", f.Severity, "session", f.SessionID, "summary", f.Summary)
	}
	var inds []hub.Indicator
	if monitor.IndicatorOf(dec) {
		action := redact.String(tc.Normalized.Target())
		if len(action) > 300 {
			action = action[:297] + "..."
		}
		inds = append(inds, hub.Indicator{Fingerprint: monitor.Fingerprint(tc.Tool, action), Tool: tc.Tool, Action: action,
			Rule: dec.RuleID, Tier: string(dec.Tier), Time: tc.Time, Repo: stats.RepoName(*tc)})
	}
	d.reportSignals(fs, inds)
}

// reportSignals sends findings and indicators to the hub in the background.
func (d *Daemon) reportSignals(fs []monitor.Finding, inds []hub.Indicator) {
	if len(fs)+len(inds) == 0 || d.hub == nil {
		return
	}
	r, ok := d.hub.(interface {
		ReportSignals(context.Context, hub.Signals) error
	})
	if !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := r.ReportSignals(ctx, hub.Signals{Findings: fs, Indicators: inds}); err != nil {
			d.log.Error("security signals not reported", "err", err)
		}
	}()
}
