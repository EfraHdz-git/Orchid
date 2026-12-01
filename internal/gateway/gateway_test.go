package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/EfraHdz-git/owlid/internal/event"
)

// upstreamServer is a fake MCP server with a read tool and a write tool.
func upstreamServer(t *testing.T, calls *[]string, mu *sync.Mutex) mcp.Transport {
	s := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	schema := map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}
	for _, name := range []string{"read_file", "write_file"} {
		s.AddTool(&mcp.Tool{Name: name, Description: name + " on disk", InputSchema: schema},
			func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				mu.Lock()
				*calls = append(*calls, name+" "+string(req.Params.Arguments))
				mu.Unlock()
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done: " + name}}}, nil
			})
	}
	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = s.Run(context.Background(), st) }()
	return ct
}

func TestGatewayDecidesEveryCall(t *testing.T) {
	var mu sync.Mutex
	var upstreamCalls []string
	var seen []*event.ToolCall
	decide := func(_ context.Context, tc *event.ToolCall) *event.Decision {
		mu.Lock()
		seen = append(seen, tc)
		mu.Unlock()
		if strings.HasSuffix(tc.Tool, "__write_file") {
			return &event.Decision{Outcome: event.OutcomePark, Reason: "Owlid: needs approval from @senior."}
		}
		return &event.Decision{Outcome: event.OutcomeAllow}
	}
	ctx := context.Background()
	g := New(Options{Agent: event.AgentClaudeCode, Cwd: "/repo", Decide: decide})
	if err := g.Add(ctx, "files", upstreamServer(t, &upstreamCalls, &mu)); err != nil {
		t.Fatal(err)
	}
	gs, gc := mcp.NewInMemoryTransports()
	go func() { _ = g.Serve(ctx, gs) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "1"}, nil).Connect(ctx, gc, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	var names []string
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
		if tool.Description == "" || tool.InputSchema == nil {
			t.Fatalf("tool %s lost its description or schema", tool.Name)
		}
	}
	if strings.Join(names, ",") != "files__read_file,files__write_file" {
		t.Fatalf("tools: %v", names)
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "files__read_file", Arguments: map[string]any{"path": "/repo/a.go"}})
	if err != nil || res.IsError || res.Content[0].(*mcp.TextContent).Text != "done: read_file" {
		t.Fatalf("allowed call: %+v %v", res, err)
	}
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "files__write_file", Arguments: map[string]any{"path": "/repo/.env"}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "needs approval") {
		t.Fatalf("refused call must be an error result with the reason: %+v %v", res, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(upstreamCalls) != 1 || !strings.HasPrefix(upstreamCalls[0], "read_file ") {
		t.Fatalf("only the allowed call reaches the server: %v", upstreamCalls)
	}
	tc := seen[1]
	switch {
	case tc.Tool != "mcp__files__write_file", tc.Kind != event.KindMCP, !tc.Gateway, tc.NativePrompt():
		t.Fatalf("tool call: %+v", tc)
	case len(tc.Normalized.Paths) != 1 || tc.Normalized.Paths[0] != "/repo/.env":
		t.Fatalf("paths from arguments: %v", tc.Normalized.Paths)
	case tc.Normalized.Command != `files.write_file path="/repo/.env"`:
		t.Fatalf("summary: %q", tc.Normalized.Command)
	case tc.SessionID != g.Session() || tc.Agent != event.AgentClaudeCode || tc.Cwd != "/repo":
		t.Fatalf("session/agent/cwd: %+v", tc)
	}
	var in map[string]string
	_ = json.Unmarshal(tc.Input, &in)
	if in["path"] != "/repo/.env" {
		t.Fatalf("input kept for the audit: %s", tc.Input)
	}
}

func TestOfflineAllowAndUnavailableServer(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	ctx := context.Background()
	g := New(Options{Decide: func(context.Context, *event.ToolCall) *event.Decision { return nil }}) // nil: daemon offline, no critical rule
	if err := g.Add(ctx, "files", upstreamServer(t, &calls, &mu)); err != nil {
		t.Fatal(err)
	}
	errs := g.ConnectAll(ctx, &Config{Servers: map[string]Server{"broken": {Command: filepath.Join(t.TempDir(), "missing-binary")}}})
	if errs["broken"] == nil {
		t.Fatal("a server that cannot start must be reported")
	}
	if tools := g.Tools(); len(tools["files"]) != 2 || len(tools["broken"]) != 0 {
		t.Fatalf("the working server keeps its tools: %v", tools)
	}
}

func TestConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.yaml")
	if c, err := LoadConfig(path); err != nil || len(c.Names()) != 0 {
		t.Fatalf("missing file is empty: %v %v", c, err)
	}
	for body, bad := range map[string]bool{
		"servers:\n  gh:\n    url: https://api.example.com/mcp\n":             false,
		"servers:\n  local:\n    url: http://localhost:3000/mcp\n":            false,
		"servers:\n  fs:\n    command: npx\n    args: [x]\n":                  false,
		"servers:\n  gh:\n    url: http://api.example.com/mcp\n":              true, // plain http off localhost
		"servers:\n  both:\n    command: x\n    url: https://a.example/mcp\n": true,
		"servers:\n  Bad_Name:\n    command: x\n":                             true,
		"servers:\n  a__b:\n    command: x\n":                                 true,
	} {
		_ = os.WriteFile(path, []byte(body), 0o600)
		if _, err := LoadConfig(path); (err != nil) != bad {
			t.Fatalf("%q: err=%v, want error=%v", body, err, bad)
		}
	}
	t.Setenv("OWLID_TEST_TOKEN", "s3cret")
	tr, err := Server{URL: "https://a.example/mcp", Headers: map[string]string{"Authorization": "Bearer ${OWLID_TEST_TOKEN}"}}.Transport()
	if err != nil {
		t.Fatal(err)
	}
	if h := tr.(*mcp.StreamableClientTransport).HTTPClient.Transport.(headerTransport).headers["Authorization"]; h != "Bearer s3cret" {
		t.Fatalf("header expansion: %q", h)
	}
	if _, err := (Server{Command: "x", Args: []string{"${OWLID_NOT_SET_ANYWHERE}"}}).Transport(); err == nil || !strings.Contains(err.Error(), "OWLID_NOT_SET_ANYWHERE") {
		t.Fatalf("a missing variable must be reported: %v", err)
	}
}

// Real servers send schemas without "type" (seen live with the official
// filesystem server); those are objects. Anything else is skipped.
func TestObjectSchema(t *testing.T) {
	if m, err := objectSchema(map[string]any{"properties": map[string]any{"path": map[string]any{"type": "string"}}}); err != nil || m["type"] != "object" {
		t.Fatalf("missing type: %v %v", m, err)
	}
	if m, err := objectSchema(nil); err != nil || m["type"] != "object" {
		t.Fatalf("no schema: %v %v", m, err)
	}
	if _, err := objectSchema(map[string]any{"type": "string"}); err == nil {
		t.Fatal("a non-object schema must be refused")
	}
	if _, err := objectSchema(json.RawMessage(`[1]`)); err == nil {
		t.Fatal("a non-object JSON value must be refused")
	}
}
