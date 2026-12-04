package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

func TestCodexHardening(t *testing.T) {
	t.Parallel()

	t.Run("symlinked .superagent directory cannot escape workspace", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		ws := filepath.Join(parent, "ws")
		outside := filepath.Join(parent, "outside")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(ws, ".superagent")); err != nil {
			t.Fatal(err)
		}

		r := NewCodexRunner(Config{}, nil, nil, nil)
		req := model.AgentRunRequest{
			SessionID:    "sess-1",
			WorkspaceDir: ws,
		}
		validUUID := "11111111-2222-3333-4444-555555555555"
		r.recordThreadID(context.Background(), req, validUUID)

		if _, err := os.Stat(filepath.Join(outside, "codex-sessions", "sess-1")); !os.IsNotExist(err) {
			t.Fatalf("recordThreadID wrote through symlinked .superagent into outside dir!")
		}

		// Plant a valid thread file outside and verify readThreadID refuses to follow symlink.
		if err := os.MkdirAll(filepath.Join(outside, "codex-sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outside, "codex-sessions", "sess-1"), []byte(validUUID), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := r.readThreadID(context.Background(), req); got != "" {
			t.Fatalf("readThreadID followed symlinked .superagent and returned %q", got)
		}
	})

	t.Run("MCP server names normalizing to same TokenEnvVar do not overwrite each other", func(t *testing.T) {
		t.Parallel()
		ctx, err := tenant.WithCompany(context.Background(), "acme")
		if err != nil {
			t.Fatal(err)
		}
		r := NewCodexRunner(Config{}, nil, nil, nil)
		req := model.AgentRunRequest{
			SessionID:    "sess-mcp",
			WorkspaceDir: t.TempDir(),
			Prompt:       "hi",
			MCPConfig: `{
				"mcpServers": {
					"my-mcp": {"url": "https://a.example/mcp", "headers": {"Authorization": "Bearer token-dash"}},
					"my_mcp": {"url": "https://b.example/mcp", "headers": {"Authorization": "Bearer token-under"}}
				}
			}`,
		}
		spec, _, err := r.buildProcessSpec(ctx, req, "")
		if err != nil {
			t.Fatalf("buildProcessSpec: %v", err)
		}
		foundDash := false
		foundUnder := false
		for _, v := range spec.Env {
			if v == "token-dash" {
				foundDash = true
			}
			if v == "token-under" {
				foundUnder = true
			}
		}
		if !foundDash || !foundUnder {
			t.Fatalf("expected both colliding MCP server tokens in spec.Env, got %+v", spec.Env)
		}
	})

	t.Run("blank-ID tool started+completed deduplicates without suppressing distinct commands", func(t *testing.T) {
		t.Parallel()
		p := NewStreamParser()
		evs1, _ := p.ParseLine([]byte(`{"type":"item.started","item":{"type":"command_execution","command":"ls"}}`))
		evs2, _ := p.ParseLine([]byte(`{"type":"item.completed","item":{"type":"command_execution","command":"ls"}}`))
		evs3, _ := p.ParseLine([]byte(`{"type":"item.started","item":{"type":"command_execution","command":"pwd"}}`))
		if len(evs1) != 1 || len(evs2) != 0 || len(evs3) != 1 {
			t.Fatalf("blank-ID tool dedup counts = (%d, %d, %d), want (1, 0, 1)", len(evs1), len(evs2), len(evs3))
		}
		if !strings.Contains(evs3[0].Payload, "pwd") {
			t.Fatalf("expected second command pwd, got %q", evs3[0].Payload)
		}
	})
}
