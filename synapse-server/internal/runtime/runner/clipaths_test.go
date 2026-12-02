package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/infra/config"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

func envSliceToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestCliPathsPrivateNodePriorityFindAndBuildEnv(t *testing.T) {
	// Not parallel: mutates PATH via t.Setenv.
	tmp := t.TempDir()
	nodeRoot := filepath.Join(tmp, "node")
	privBin := filepath.Join(nodeRoot, "current", "bin")
	hostBin := filepath.Join(tmp, "hostbin")
	if err := os.MkdirAll(privBin, 0o755); err != nil {
		t.Fatalf("mkdir privBin: %v", err)
	}
	if err := os.MkdirAll(hostBin, 0o755); err != nil {
		t.Fatalf("mkdir hostBin: %v", err)
	}

	privTool := filepath.Join(privBin, "synapse-fake-cli")
	hostTool := filepath.Join(hostBin, "synapse-fake-cli")
	nonExec := filepath.Join(privBin, "non-exec-file")
	for _, f := range []string{privTool, hostTool} {
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}
	if err := os.WriteFile(nonExec, []byte("plain"), 0o644); err != nil {
		t.Fatalf("write nonExec: %v", err)
	}

	t.Setenv("PATH", hostBin+string(os.PathListSeparator)+hostBin) // duplicate to verify dedupe

	cp := runner.NewCliPaths(nodeRoot, runner.NetworkOptions{
		HTTPProxy:    "http://proxy.corp:8080",
		HTTPSProxy:   "http://proxy.corp:8443",
		NoProxy:      "localhost,127.0.0.1,.corp.local",
		CABundleFile: "/etc/ssl/corp-ca.pem",
		NPMRegistry:  "https://npm.corp.local",
	})
	var _ launcher.PathResolver = cp

	if cp.NodeRoot() != nodeRoot {
		t.Fatalf("NodeRoot() = %q, want %q", cp.NodeRoot(), nodeRoot)
	}
	if cp.PrivateNodeBin() != privBin {
		t.Fatalf("PrivateNodeBin() = %q, want %q", cp.PrivateNodeBin(), privBin)
	}

	sp := cp.SearchPath()
	if len(sp) < 2 || sp[0] != privBin || sp[1] != hostBin {
		t.Fatalf("SearchPath() order unexpected: %v", sp)
	}
	// Ensure deduplicated.
	seen := make(map[string]bool)
	for _, d := range sp {
		if seen[d] {
			t.Fatalf("duplicate dir %q in SearchPath: %v", d, sp)
		}
		seen[d] = true
	}

	// Private Node bin wins over host PATH.
	found, ok := cp.Find("synapse-fake-cli")
	if !ok || found != privTool {
		t.Fatalf("Find(synapse-fake-cli) = (%q, %v), want (%q, true)", found, ok, privTool)
	}
	// Non-executable file is ignored.
	if _, ok := cp.Find("non-exec-file"); ok {
		t.Fatalf("Find(non-exec-file) unexpectedly returned true")
	}
	// Blank returns false.
	if _, ok := cp.Find("   "); ok {
		t.Fatalf("Find(blank) unexpectedly returned true")
	}
	// Explicit path with separator resolves directly.
	if got, ok := cp.Find(hostTool); !ok || got != hostTool {
		t.Fatalf("Find(explicit path) = (%q, %v), want (%q, true)", got, ok, hostTool)
	}

	// BuildEnv strips keys, sets merged PATH, injects corporate network env, and lets extra win.
	base := []string{
		"KEEP=1",
		"ANTHROPIC_API_KEY=host-secret",
		"HTTP_PROXY=http://old-proxy:1234",
	}
	built := envSliceToMap(cp.BuildEnv(
		base,
		map[string]string{
			"HTTP_PROXY":        "http://override-proxy:9999",
			"ANTHROPIC_API_KEY": "tenant-key",
		},
		[]string{"ANTHROPIC_API_KEY"},
	))

	if built["KEEP"] != "1" {
		t.Fatalf("expected KEEP=1 preserved, got %q", built["KEEP"])
	}
	if !strings.HasPrefix(built["PATH"], privBin+string(os.PathListSeparator)) {
		t.Fatalf("expected PATH prefixed with privBin, got %q", built["PATH"])
	}
	if built["HTTPS_PROXY"] != "http://proxy.corp:8443" || built["https_proxy"] != "http://proxy.corp:8443" {
		t.Fatalf("expected HTTPS_PROXY/https_proxy injected, got %q / %q", built["HTTPS_PROXY"], built["https_proxy"])
	}
	if built["NO_PROXY"] != "localhost,127.0.0.1,.corp.local" || built["no_proxy"] != "localhost,127.0.0.1,.corp.local" {
		t.Fatalf("expected NO_PROXY/no_proxy injected, got %q / %q", built["NO_PROXY"], built["no_proxy"])
	}
	if built["NODE_EXTRA_CA_CERTS"] != "/etc/ssl/corp-ca.pem" {
		t.Fatalf("expected NODE_EXTRA_CA_CERTS injected, got %q", built["NODE_EXTRA_CA_CERTS"])
	}
	if built["NPM_CONFIG_REGISTRY"] != "https://npm.corp.local" {
		t.Fatalf("expected NPM_CONFIG_REGISTRY injected, got %q", built["NPM_CONFIG_REGISTRY"])
	}
	if built["HTTP_PROXY"] != "http://override-proxy:9999" {
		t.Fatalf("expected extra HTTP_PROXY override to win, got %q", built["HTTP_PROXY"])
	}
	if built["ANTHROPIC_API_KEY"] != "tenant-key" {
		t.Fatalf("expected extra ANTHROPIC_API_KEY to set value after strip, got %q", built["ANTHROPIC_API_KEY"])
	}

	// Strip without re-adding must remove host secret completely.
	stripped := envSliceToMap(cp.BuildEnv(base, nil, []string{"ANTHROPIC_API_KEY"}))
	if _, exists := stripped["ANTHROPIC_API_KEY"]; exists {
		t.Fatalf("expected ANTHROPIC_API_KEY stripped from child env")
	}
}

func TestNewCliPathsFromRuntimePropagatesNetworkRuntime(t *testing.T) {
	t.Parallel()

	rt, err := config.BuildNetworkRuntime(
		config.NetworkConfig{
			HTTPProxy:  "http://corp-http:8080",
			HTTPSProxy: "http://corp-https:8443",
			NoProxy:    ".internal",
		},
		config.RuntimeConfig{
			NPMRegistry: "https://registry.internal",
		},
	)
	if err != nil {
		t.Fatalf("BuildNetworkRuntime: %v", err)
	}

	cp := runner.NewCliPathsFromRuntime(t.TempDir(), rt)
	env := envSliceToMap(cp.BuildEnv(nil, nil, nil))
	if env["HTTPS_PROXY"] != "http://corp-https:8443" || env["NPM_CONFIG_REGISTRY"] != "https://registry.internal" {
		t.Fatalf("expected NetworkRuntime ChildEnv propagated, got %+v", env)
	}
	if !strings.Contains(env["NO_PROXY"], "127.0.0.1") || !strings.Contains(env["NO_PROXY"], ".internal") {
		t.Fatalf("expected loopback + .internal in NO_PROXY, got %q", env["NO_PROXY"])
	}

	// Nil NetworkRuntime must work safely.
	nilCP := runner.NewCliPathsFromRuntime("", nil)
	if nilCP.NodeRoot() == "" {
		t.Fatalf("expected default NodeRoot when nodeDir is empty")
	}
}
