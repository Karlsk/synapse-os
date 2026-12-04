package runner

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

func TestRunnerHardening(t *testing.T) {
	t.Parallel()

	t.Run("JSONLineRunner blocks symlinked .superagent escape", func(t *testing.T) {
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

		r := &JSONLineRunner{adapter: &dummyAdapter{}}
		req := model.AgentRunRequest{WorkspaceDir: ws, SessionID: "s1"}
		r.recordSession(req, "ext-123")
		if _, err := os.Stat(filepath.Join(outside, "codex-session-s1")); !os.IsNotExist(err) {
			t.Fatalf("recordSession wrote outside workspace through .superagent symlink!")
		}
	})

	t.Run("ImageAttachmentStore rejects oversized base64 pre-decode and requires 6-byte GIF magic", func(t *testing.T) {
		t.Parallel()
		ctx, err := tenant.WithCompany(context.Background(), "acme")
		if err != nil {
			t.Fatal(err)
		}
		store := NewImageAttachmentStore(t.TempDir())
		huge := strings.Repeat("A", base64.StdEncoding.EncodedLen(MaxImageBytes)+100)
		_, err = store.Save(ctx, "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", []model.ImageUpload{
			{Data: huge},
		})
		if apperror.CodeOf(err) != apperror.CodeInvalidArgument {
			t.Fatalf("Save(huge) err = %v, want InvalidArg", err)
		}

		if _, ok := SniffImage([]byte("GIF8xxpayload")); ok {
			t.Fatalf("SniffImage accepted bogus GIF8xx magic")
		}
		if mt, ok := SniffImage([]byte("GIF89a\x01\x00")); !ok || mt != "image/gif" {
			t.Fatalf("SniffImage(GIF89a) = (%q, %v), want (image/gif, true)", mt, ok)
		}
	})

	t.Run("tokenUsageNothingUsed follows billed subset semantics", func(t *testing.T) {
		t.Parallel()
		if !tokenUsageNothingUsed(model.TokenUsage{Reasoning: 12}) {
			t.Fatalf("reasoning alone is a subset of output and must not count as billed usage")
		}
		if tokenUsageNothingUsed(model.TokenUsage{Output: 1}) {
			t.Fatalf("non-zero output must count as billed usage")
		}
	})
}

type dummyAdapter struct{ JSONLineAdapter }

func (d *dummyAdapter) Type() model.AgentType { return model.AgentTypeCodex }
