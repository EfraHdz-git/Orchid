package gateway

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sync lists an upstream's tools, applies tool integrity, and makes the
// gateway expose exactly the accepted ones: new and changed tools are
// added, quarantined and vanished ones removed.
func (g *Gateway) sync(ctx context.Context, up *upstream) error {
	var listed []*mcp.Tool
	for tool, err := range up.session.Tools(ctx, nil) {
		if err != nil {
			return fmt.Errorf("list tools: %w", err)
		}
		listed = append(listed, tool)
	}
	allowed := map[string]bool{}
	for _, t := range listed {
		allowed[t.Name] = true
	}
	held := map[string]string{}
	if g.opts.Pins != nil {
		var err error
		allowed, held, err = g.checkPins(up.name, listed)
		if err != nil {
			return err
		}
	}
	var exposed []*mcp.Tool
	for _, t := range listed {
		if allowed[t.Name] && g.expose(up, t) {
			exposed = append(exposed, t)
		}
	}
	up.mu.Lock()
	gone := []string{}
	keep := map[string]bool{}
	for _, t := range exposed {
		keep[t.Name] = true
	}
	for _, t := range up.tools {
		if !keep[t.Name] {
			gone = append(gone, up.name+Sep+t.Name)
		}
	}
	up.tools, up.held = exposed, held
	up.mu.Unlock()
	if len(gone) > 0 {
		g.server.RemoveTools(gone...)
	}
	for name, reason := range held {
		g.opts.Log.Warn("mcp tool quarantined until reviewed (owlid mcp review)", "server", up.name, "tool", name, "reason", reason)
	}
	return nil
}

// checkPins records first-use pins and quarantines, and returns the tools
// that may be exposed plus the held ones with their reasons.
func (g *Gateway) checkPins(server string, tools []*mcp.Tool) (allowed map[string]bool, held map[string]string, err error) {
	err = g.opts.Pins.Update(func(f *PinFile) bool {
		var changed bool
		allowed, changed = f.Check(server, tools, time.Now())
		held = map[string]string{}
		if sp := f.Servers[server]; sp != nil {
			for _, t := range tools {
				if p, ok := sp.Pending[t.Name]; ok && !allowed[t.Name] {
					held[t.Name] = p.Reason
				}
			}
		}
		return changed
	})
	return allowed, held, err
}
