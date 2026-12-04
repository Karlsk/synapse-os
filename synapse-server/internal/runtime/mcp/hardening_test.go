package mcp

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

func TestMCPHardening(t *testing.T) {
	t.Parallel()

	t.Run("readSSEStream handles multi-line data and EOF flush without dropping", func(t *testing.T) {
		t.Parallel()
		raw := "event: message\ndata: {\"a\":\ndata: 1}\n\nevent: message\ndata: {\"b\":2}"
		ch := make(chan sseEvent, 4)
		readSSEStream(context.Background(), strings.NewReader(raw), ch)
		close(ch)

		var got []sseEvent
		for ev := range ch {
			got = append(got, ev)
		}
		if len(got) != 2 {
			t.Fatalf("got %d events, want 2: %+v", len(got), got)
		}
		if got[0].data != "{\"a\":\n1}" {
			t.Fatalf("multi-line data = %q, want %q", got[0].data, "{\"a\":\n1}")
		}
		if got[1].data != `{"b":2}` {
			t.Fatalf("EOF-flushed data = %q, want {\"b\":2}", got[1].data)
		}

		// Empty-data blank line must reset stale event name.
		rawReset := "event: ping\n\ndata: {\"id\":1}\n\n"
		ch2 := make(chan sseEvent, 4)
		readSSEStream(context.Background(), strings.NewReader(rawReset), ch2)
		close(ch2)
		ev := <-ch2
		if ev.name != "" || ev.data != `{"id":1}` {
			t.Fatalf("stale event name leaked across empty blank line: %+v", ev)
		}
	})

	t.Run("sameSSEOrigin normalizes default ports and rejects userinfo injection", func(t *testing.T) {
		t.Parallel()
		base, _ := url.Parse("https://mcp.example.com/sse")
		samePort, _ := url.Parse("https://mcp.example.com:443/messages")
		diffPort, _ := url.Parse("https://mcp.example.com:8443/messages")
		userInfo, _ := url.Parse("https://evil:pass@mcp.example.com/messages")
		if !sameSSEOrigin(base, samePort) {
			t.Fatalf("expected https :443 to match default https port")
		}
		if sameSSEOrigin(base, diffPort) {
			t.Fatalf("expected :8443 to fail origin match")
		}
		if sameSSEOrigin(base, userInfo) {
			t.Fatalf("expected userinfo injection to fail origin match")
		}
	})

	t.Run("WorkspaceFile does not act as host file existence oracle", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		ws := filepath.Join(parent, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		existingOutside := filepath.Join(parent, "exists.txt")
		if err := os.WriteFile(existingOutside, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		missingOutside := filepath.Join(parent, "does-not-exist.txt")

		g := NewMcpGrants("", 18080, nil, nil)
		ctx, _ := tenant.WithCompany(context.Background(), "acme")
		grant, err := g.OpenTask(ctx, "u1", "t1", ws)
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close(grant)

		_, err1 := g.WorkspaceFile(grant, existingOutside)
		_, err2 := g.WorkspaceFile(grant, missingOutside)
		if err1 == nil || err2 == nil {
			t.Fatalf("expected errors for outside paths: err1=%v err2=%v", err1, err2)
		}
		if !strings.HasPrefix(err1.Error(), "Not a file in the task workspace:") ||
			!strings.HasPrefix(err2.Error(), "Not a file in the task workspace:") {
			t.Fatalf("outside paths leaked existence via different error prefixes:\nerr1=%v\nerr2=%v", err1, err2)
		}

		// Planted dangling symlink inside workspace pointing outside must also return uniform error.
		dangLink := filepath.Join(ws, "probe_missing")
		if err := os.Symlink(missingOutside, dangLink); err != nil {
			t.Fatal(err)
		}
		if _, err := g.WorkspaceFile(grant, "probe_missing"); err == nil || !strings.HasPrefix(err.Error(), "Not a file in the task workspace:") {
			t.Fatalf("planted dangling symlink leaked host existence: %v", err)
		}
	})

	t.Run("McpDispatcher maps rate_limited/too_large to isError and hides internal details", func(t *testing.T) {
		t.Parallel()
		g := NewMcpGrants("http://127.0.0.1:18080/mcp", 18080, nil, nil)
		ctx, _ := tenant.WithCompany(context.Background(), "acme")
		grant, _ := g.OpenChat(ctx, "u1", "a1", "s1", "m1", t.TempDir())
		defer g.Close(grant)

		prov := &hardeningProvider{}
		disp := NewMcpDispatcher(g, nil, prov)
		auth := "Bearer " + grant.Token

		st, body := disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"rate_limit","arguments":{}}}`))
		if st != http.StatusOK || !strings.Contains(string(body), `"isError":true`) {
			t.Fatalf("rate_limit = (%d, %s), want 200 isError=true", st, string(body))
		}

		st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"secret_err","arguments":{}}}`))
		if st != http.StatusOK || !strings.Contains(string(body), `-32603`) || strings.Contains(string(body), "top_secret_db_pw") {
			t.Fatalf("secret_err leaked internal detail: (%d, %s)", st, string(body))
		}

		st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"unread_mat","arguments":{}}}`))
		if st != http.StatusOK || !strings.Contains(string(body), `"isError":true`) || strings.Contains(string(body), `-32603`) {
			t.Fatalf("UnreadableMaterialsError must return HTTP 200 isError=true, got (%d, %s)", st, string(body))
		}
	})
}

type hardeningProvider struct{}

func (p *hardeningProvider) Kinds() []GrantKind { return []GrantKind{GrantChat} }
func (p *hardeningProvider) Tools() []ToolDef   { return nil }
func (p *hardeningProvider) Handles(name string) bool {
	return name == "rate_limit" || name == "secret_err" || name == "unread_mat"
}
func (p *hardeningProvider) Call(_ context.Context, _ *Grant, name string, _ map[string]any) (McpToolResult, error) {
	switch name {
	case "rate_limit":
		return McpToolResult{}, apperror.RateLimited("slow down")
	case "unread_mat":
		return McpToolResult{}, &apperror.UnreadableMaterialsError{
			Items: []*apperror.UnreadableLinkError{{URL: "https://doc.example/1", Reason: "403"}},
		}
	default:
		return McpToolResult{}, apperror.Internal("dsn=postgres://u:top_secret_db_pw@db/x", nil)
	}
}
