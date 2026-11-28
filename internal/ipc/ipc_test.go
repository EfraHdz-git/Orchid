package ipc_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/EfraHdz-git/owlid/internal/event"
	"github.com/EfraHdz-git/owlid/internal/ipc"
)

// sockPath returns a socket path short enough for Unix socket limits
// (t.TempDir can be too long on macOS).
func sockPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "owl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

// echo answers ping with a version and decide with an allow for the call id.
func echo(_ context.Context, req ipc.Request) ipc.Response {
	switch req.Type {
	case ipc.TypePing:
		return ipc.Response{Version: "test"}
	case ipc.TypeDecide:
		if req.ToolCall == nil {
			return ipc.Response{Error: "no call"}
		}
		return ipc.Response{Decision: &event.Decision{ToolCallID: req.ToolCall.ID, Outcome: event.OutcomeAllow}}
	default:
		return ipc.Response{Error: "unknown request type " + req.Type}
	}
}

// serve starts a server on a fresh socket and stops it at cleanup.
func serve(t *testing.T, h ipc.Handler) string {
	t.Helper()
	sock := sockPath(t)
	l, err := ipc.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ipc.Serve(ctx, l, h) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve returned %v after cancel", err)
		}
	})
	return sock
}

func call(t *testing.T, sock string, req ipc.Request) (ipc.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return ipc.Call(ctx, sock, req)
}

func ping(t *testing.T, sock string) {
	t.Helper()
	if resp, err := call(t, sock, ipc.Request{Type: ipc.TypePing}); err != nil || resp.Version != "test" {
		t.Fatalf("ping: %+v %v", resp, err)
	}
}

func TestRoundTrip(t *testing.T) {
	sock := serve(t, echo)
	ping(t, sock)
	resp, err := call(t, sock, ipc.Request{Type: ipc.TypeDecide, ToolCall: &event.ToolCall{ID: "abc", Tool: "Bash"}})
	if err != nil || resp.Decision == nil || resp.Decision.ToolCallID != "abc" {
		t.Fatalf("decide: %+v %v", resp, err)
	}
}

func TestHandlerErrorBecomesCallError(t *testing.T) {
	sock := serve(t, echo)
	resp, err := call(t, sock, ipc.Request{Type: "teleport"})
	if err == nil || !strings.Contains(err.Error(), "unknown request type") || resp.Error == "" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

// raw sends bytes over a fresh connection and returns the decoded response.
func raw(t *testing.T, sock string, payload []byte) ipc.Response {
	t.Helper()
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	var resp ipc.Response
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&resp); err != nil {
		t.Fatalf("no response to %q: %v", payload, err)
	}
	return resp
}

func TestGarbageRequestIsRejected(t *testing.T) {
	sock := serve(t, func(context.Context, ipc.Request) ipc.Response {
		t.Error("handler must not run for an undecodable request")
		return ipc.Response{}
	})
	for _, p := range []string{"not json\n", `{"type": 7}` + "\n", "[1,2,3]\n"} {
		if resp := raw(t, sock, []byte(p)); !strings.HasPrefix(resp.Error, "bad request") {
			t.Errorf("%q: %+v", p, resp)
		}
	}
}

func TestOversizedRequestIsRejectedAndServerSurvives(t *testing.T) {
	sock := serve(t, echo)
	big := &event.ToolCall{ID: "big", Normalized: event.Normalized{Command: strings.Repeat("a", 5<<20)}}
	resp, err := call(t, sock, ipc.Request{Type: ipc.TypeDecide, ToolCall: big})
	if err == nil {
		t.Fatalf("a request over the 4 MiB limit succeeded: %+v", resp)
	}
	if resp.Decision != nil {
		t.Fatalf("oversized request was decided: %+v", resp)
	}
	ping(t, sock)
}

func TestJustUnderLimitIsAccepted(t *testing.T) {
	sock := serve(t, echo)
	tc := &event.ToolCall{ID: "ok", Normalized: event.Normalized{Command: strings.Repeat("a", 3<<20)}}
	if resp, err := call(t, sock, ipc.Request{Type: ipc.TypeDecide, ToolCall: tc}); err != nil || resp.Decision == nil {
		t.Fatalf("3 MiB request: %+v %v", resp, err)
	}
}

func TestIdleClientDoesNotBlockOthers(t *testing.T) {
	sock := serve(t, echo)
	idle, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idle.Close() }()
	half, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = half.Close() }()
	if _, err := half.Write([]byte(`{"type":"pi`)); err != nil { // incomplete request
		t.Fatal(err)
	}
	for range 3 {
		ping(t, sock)
	}
}

func TestClientHangupMidRequest(t *testing.T) {
	sock := serve(t, echo)
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte(`{"type":"decide","tool_call":{"id":`))
	_ = conn.Close()
	ping(t, sock)
}

func TestCallHonorsDeadline(t *testing.T) {
	release := make(chan struct{})
	sock := serve(t, func(ctx context.Context, _ ipc.Request) ipc.Response {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ipc.Response{Version: "late"}
	})
	defer close(release) // runs before the server cleanup, so the handler returns
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := ipc.Call(ctx, sock, ipc.Request{Type: ipc.TypePing}); err == nil {
		t.Fatal("call to a stuck handler returned no error")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("call ignored its deadline: took %v", took)
	}
}

func TestCallMissingSocket(t *testing.T) {
	if _, err := call(t, sockPath(t), ipc.Request{Type: ipc.TypePing}); err == nil {
		t.Fatal("call to a missing socket succeeded")
	}
}

func TestListenRefusesSecondDaemon(t *testing.T) {
	sock := serve(t, echo)
	if _, err := ipc.Listen(sock); !errors.Is(err, ipc.ErrRunning) {
		t.Fatalf("err=%v, want ErrRunning", err)
	}
	ping(t, sock) // the running daemon is untouched
}

func TestListenReplacesStaleSocket(t *testing.T) {
	sock := sockPath(t)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false) // simulate a crash
	_ = l.Close()
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("stale socket file missing: %v", err)
	}
	l2, err := ipc.Listen(sock)
	if err != nil {
		t.Fatalf("Listen over a stale socket: %v", err)
	}
	_ = l2.Close()
}

func TestListenSocketIsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	sock := serve(t, echo)
	fi, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("socket mode %v is accessible to other users", fi.Mode().Perm())
	}
}

func TestServeStopsOnCancel(t *testing.T) {
	sock := sockPath(t)
	l, err := ipc.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ipc.Serve(ctx, l, echo) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop after cancel")
	}
}

func TestServeReturnsErrorWhenListenerClosed(t *testing.T) {
	l, err := ipc.Listen(sockPath(t))
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	if err := ipc.Serve(context.Background(), l, echo); err == nil {
		t.Fatal("Serve on a closed listener returned nil")
	}
}
