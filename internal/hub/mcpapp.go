package hub

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/EfraHdz-git/owlid/internal/approval"
	"github.com/EfraHdz-git/owlid/internal/notify"
)

// MCP Apps (io.modelcontextprotocol/ui): an approval card rendered inside
// chat clients that support it (Claude, ChatGPT, VS Code, Cursor, ...).

const (
	cardURI  = "ui://owlid/approval-card.html"
	cardMIME = "text/html;profile=mcp-app"
)

//go:embed mcpapp/card.html
var cardHTML string

// ViaMCPApp marks decisions made by a click in the approval card.
const ViaMCPApp = "mcp-app"

// cardMeta links a tool to the card (the MCP Apps key plus ChatGPT's alias).
func cardMeta() mcp.Meta {
	return mcp.Meta{"ui": map[string]any{"resourceUri": cardURI, "visibility": []string{"model", "app"}}, "openai/outputTemplate": cardURI}
}

// cardItem is one request as the card renders it.
type cardItem struct {
	ID      string `json:"id"`
	Tier    string `json:"tier"`
	Message string `json:"message"`
	Action  string `json:"action"`
	Owner   string `json:"owner"`
	Device  string `json:"device"`
	Rule    string `json:"rule"`
	Age     string `json:"age"`
	URL     string `json:"url"`
	Passkey bool   `json:"passkey"` // high/critical: approval only on the passkey page
}

func (s *Server) cardItems(ctx context.Context, rs []*Request) map[string]any {
	items := []cardItem{}
	for _, r := range rs {
		var ar approval.Request
		_ = json.Unmarshal(r.Data, &ar)
		action := ar.ToolCall.Normalized.Command
		if action == "" {
			action = strings.Join(ar.ToolCall.Normalized.Paths, " ")
		}
		owner := r.OwnerID
		if o, err := s.store.User(ctx, r.OwnerID); err == nil {
			owner = o.Display
		}
		items = append(items, cardItem{ID: r.ID, Tier: r.Tier, Message: ar.Hit.Message, Action: notify.Redact(action), Owner: owner,
			Device: s.deviceName(ctx, r), Rule: ar.Hit.RuleID, Age: humanAge(time.Since(r.Created)),
			URL: s.cfg.URL + "/r/" + r.ID, Passkey: !buttonTier(r.Tier)})
	}
	return map[string]any{"requests": items}
}

// humanAge renders an age as people say it: "just now", "5 min", "1 h 26 min", "2 d".
func humanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		if m := int(d.Minutes()) % 60; m > 0 {
			return fmt.Sprintf("%d h %d min ago", int(d.Hours()), m)
		}
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d d ago", int(d.Hours()/24))
}

// cardStatus is a request's state as the card shows it.
type cardStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	By     string `json:"by,omitempty"`
	Via    string `json:"via,omitempty"`
}

// addCard registers the card resource and the app-only decision tool.
func (s *Server) addCard(srv *mcp.Server) {
	srv.AddResource(&mcp.Resource{URI: cardURI, Name: "approval-card", Title: "Owlid approval card", MIMEType: cardMIME},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
				URI: cardURI, MIMEType: cardMIME, Text: cardHTML,
				// No network access: every call goes through the host (tools/call).
				Meta: mcp.Meta{"ui": map[string]any{"prefersBorder": true, "csp": map[string]any{"connectDomains": []string{}, "resourceDomains": []string{}}}},
			}}}, nil
		})
	type decideIn struct {
		ID     string `json:"id"`
		Action string `json:"action" jsonschema:"approve or deny"`
		Code   string `json:"code,omitempty"`
	}
	type statusIn struct {
		IDs []string `json:"ids"`
	}
	// App-only, read-only: the card polls it so a request decided anywhere
	// (card, passkey page, WhatsApp, terminal) stops showing its buttons.
	mcp.AddTool(srv, &mcp.Tool{Name: "card_status", Description: "Used by the Owlid approval card.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		Meta: mcp.Meta{"ui": map[string]any{"resourceUri": cardURI, "visibility": []string{"app"}}}},
		func(ctx context.Context, req *mcp.CallToolRequest, in statusIn) (*mcp.CallToolResult, any, error) {
			var out []cardStatus
			res, _, err := s.mcpRun(ctx, req, func(u *User) (string, error) {
				for _, id := range in.IDs[:min(len(in.IDs), 50)] {
					r, err := s.store.Request(ctx, id)
					if err != nil || (r.OwnerID != u.ID && MayDecide(u, r) != nil) {
						continue // never reveal others' requests
					}
					out = append(out, cardStatus{ID: r.ID, Status: r.Status, By: r.DecidedBy, Via: r.Via})
				}
				return fmt.Sprintf("%d request(s) checked.", len(out)), nil
			})
			if res != nil && !res.IsError {
				res.StructuredContent = map[string]any{"statuses": out}
			}
			return res, nil, err
		})
	// App-only: hosts must hide it from the model. It applies the same rules
	// as the model tools (WhatsApp code or passkey to approve), so a client
	// that ignores visibility still cannot approve without the person.
	mcp.AddTool(srv, &mcp.Tool{Name: "card_decide", Description: "Used by the Owlid approval card.",
		Meta: mcp.Meta{"ui": map[string]any{"resourceUri": cardURI, "visibility": []string{"app"}}}},
		func(ctx context.Context, req *mcp.CallToolRequest, in decideIn) (*mcp.CallToolResult, any, error) {
			return s.mcpRun(ctx, req, func(u *User) (string, error) {
				return s.mcpDecideVia(ctx, u, in.ID, in.Action == "approve", in.Code, "card", ViaMCPApp)
			})
		})
}
