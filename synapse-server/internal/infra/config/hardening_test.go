package config

import (
	"strings"
	"testing"
)

func TestConfigHardening(t *testing.T) {
	t.Parallel()

	t.Run("comment-only YAML succeeds with defaults", func(t *testing.T) {
		t.Parallel()
		cfg, err := LoadFromBytes([]byte("# just a comment\n   # another\n"), nil, Overrides{})
		if err != nil {
			t.Fatalf("LoadFromBytes(comment-only) unexpected error: %v", err)
		}
		if cfg.Server.Listen == "" {
			t.Fatalf("expected default server.listen")
		}
	})

	t.Run("invalid memory.timezone fails validation", func(t *testing.T) {
		t.Parallel()
		cfg := Default()
		cfg.Memory.Timezone = "Mars/Olympus_Mons"
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "memory.timezone") {
			t.Fatalf("expected memory.timezone validation error, got %v", err)
		}
	})

	t.Run("proxy URL validation error redacts password", func(t *testing.T) {
		t.Parallel()
		cfg := Default()
		cfg.Network.HTTPProxy = "ftp://bob:mySecretProxyPass@proxy.corp:8080"
		err := cfg.Validate()
		if err == nil {
			t.Fatalf("expected proxy validation error")
		}
		if strings.Contains(err.Error(), "mySecretProxyPass") {
			t.Fatalf("proxy password leaked in Validate() error: %v", err)
		}
	})
}
