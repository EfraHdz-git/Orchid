package daemon

import (
	"context"
	"os"
	"runtime"
	"time"

	"github.com/EfraHdz-git/owlid/internal/policy"
	"github.com/EfraHdz-git/owlid/internal/posture"
	"github.com/EfraHdz-git/owlid/internal/version"
)

// postureEvery is how often the machine's posture is reported.
const postureEvery = 5 * time.Minute

// agentHome is where this machine's agents keep their configuration
// (OWLID_AGENT_HOME points a demo or test daemon at its own folders).
func agentHome() string {
	if home := os.Getenv("OWLID_AGENT_HOME"); home != "" {
		return home
	}
	home, _ := os.UserHomeDir()
	return home
}

// WatchPosture reports which agents are installed and supervised, and any
// session that used tools without Owlid seeing it, to the hub (phase 7).
func (d *Daemon) WatchPosture(ctx context.Context) {
	r, ok := d.hub.(interface {
		ReportPosture(context.Context, posture.Report) error
	})
	if !ok {
		return
	}
	for {
		rep := d.posture(time.Now())
		for _, s := range rep.Unsupervised {
			d.log.Warn("unsupervised agent session: tools used with no Owlid decision", "agent", s.Agent, "session", s.ID, "last_tool", s.LastTool)
		}
		send, cancel := context.WithTimeout(ctx, 15*time.Second)
		if err := r.ReportPosture(send, rep); err != nil {
			d.log.Error("posture not reported", "err", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(postureEvery):
		}
	}
}

// posture builds the report. A session is unsupervised when its file shows
// a tool used between 15 and 2 minutes ago and the audit log has no
// decision for that session since shortly before.
func (d *Daemon) posture(now time.Time) posture.Report {
	home := agentHome()
	rep := posture.Report{Agents: posture.Agents(home, runtime.GOOS), Managed: posture.Managed(runtime.GOOS),
		Gateway: posture.Gateway(home), Profile: policy.ActiveProfile(), Version: version.Get().Version,
		MCPServers: posture.MCPServers(home)}
	since := now.Add(-15 * time.Minute)
	sessions := posture.ClaudeSessions(home, since)
	if len(sessions) == 0 {
		return rep
	}
	seen := map[string]bool{}
	if entries, err := d.audit.Since(context.Background(), since.Add(-5*time.Minute)); err == nil {
		for _, e := range entries {
			seen[e.ToolCall.SessionID] = true
		}
	}
	for _, s := range sessions {
		if !seen[s.ID] && s.LastTool.Before(now.Add(-2*time.Minute)) {
			rep.Unsupervised = append(rep.Unsupervised, s)
		}
	}
	return rep
}
