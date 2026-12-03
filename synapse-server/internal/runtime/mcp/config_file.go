package mcp

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/spi"
)

// BuildTempConfigMount constructs an enforced-0600 spi.TempFileSpec for
// LocalLauncher to mount mcpConfig as ${mount:mcp-config}. Returns false when
// mcpConfig is blank.
func BuildTempConfigMount(mcpConfig string) (spi.TempFileSpec, bool) {
	if strings.TrimSpace(mcpConfig) == "" {
		return spi.TempFileSpec{}, false
	}
	return spi.TempFileSpec{
		Key:     "mcp-config",
		Prefix:  "superagent-mcp-",
		Suffix:  ".json",
		Content: []byte(mcpConfig),
		Mode:    0o600,
	}, true
}

// WriteTempMCPConfig writes mcpConfig to an owner-only (0600) OS temp file and
// returns its path plus an idempotent cleanup closure.
func WriteTempMCPConfig(mcpConfig string) (path string, cleanup func(), err error) {
	if strings.TrimSpace(mcpConfig) == "" {
		return "", nil, apperror.InvalidArg("mcp config must not be empty")
	}
	f, err := os.CreateTemp("", "superagent-mcp-*.json")
	if err != nil {
		return "", nil, fmt.Errorf("create temp mcp config: %w", err)
	}
	p := f.Name()
	remove := func() { _ = os.Remove(p) }

	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		remove()
		return "", nil, fmt.Errorf("chmod temp mcp config: %w", err)
	}
	if _, err := f.WriteString(mcpConfig); err != nil {
		_ = f.Close()
		remove()
		return "", nil, fmt.Errorf("write temp mcp config: %w", err)
	}
	if err := f.Close(); err != nil {
		remove()
		return "", nil, fmt.Errorf("close temp mcp config: %w", err)
	}

	var once sync.Once
	return p, func() { once.Do(remove) }, nil
}
