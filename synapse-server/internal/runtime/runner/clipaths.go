package runner

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Karlsk/synapse-os/internal/infra/config"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
)

const defaultNodeDir = "./data/runtime/node"

// NetworkOptions carries corporate proxy, CA bundle, npm registry, and optional
// pre-built child environment variables injected into launched CLI processes.
type NetworkOptions struct {
	HTTPProxy     string
	HTTPSProxy    string
	NoProxy       string
	CABundleFile  string
	NPMRegistry   string
	ExtraChildEnv map[string]string
}

// CliPaths resolves vendor CLI binaries (prioritizing Synapse-OS's private
// Node runtime over host PATH) and builds child-process environments with
// corporate network settings. It implements launcher.PathResolver.
type CliPaths struct {
	nodeRoot string
	net      NetworkOptions
}

var _ launcher.PathResolver = (*CliPaths)(nil)

// NewCliPaths creates a CliPaths rooted at nodeDir (defaults to
// "./data/runtime/node" when blank) with corporate network options net.
func NewCliPaths(nodeDir string, net NetworkOptions) *CliPaths {
	dir := strings.TrimSpace(nodeDir)
	if dir == "" {
		dir = defaultNodeDir
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = filepath.Clean(dir)
	} else {
		abs = filepath.Clean(abs)
	}
	copiedNet := net
	if len(net.ExtraChildEnv) > 0 {
		copiedNet.ExtraChildEnv = make(map[string]string, len(net.ExtraChildEnv))
		maps.Copy(copiedNet.ExtraChildEnv, net.ExtraChildEnv)
	}
	return &CliPaths{
		nodeRoot: abs,
		net:      copiedNet,
	}
}

// NewCliPathsFromRuntime creates a CliPaths directly consuming L0
// config.NetworkRuntime child environment settings.
func NewCliPathsFromRuntime(nodeDir string, netRT *config.NetworkRuntime) *CliPaths {
	var net NetworkOptions
	if netRT != nil {
		net.NoProxy = netRT.NoProxy
		if len(netRT.ChildEnv) > 0 {
			net.ExtraChildEnv = make(map[string]string, len(netRT.ChildEnv))
			maps.Copy(net.ExtraChildEnv, netRT.ChildEnv)
		}
	}
	return NewCliPaths(nodeDir, net)
}

// NodeRoot returns the normalized absolute path of the private Node root.
func (c *CliPaths) NodeRoot() string {
	return c.nodeRoot
}

// PrivateNodeBin returns "<nodeRoot>/current/bin".
func (c *CliPaths) PrivateNodeBin() string {
	return filepath.Join(c.nodeRoot, "current", "bin")
}

// SearchPath returns the ordered, deduplicated executable search directories:
// private Node bin first, then host PATH entries, then standard global bin dirs.
func (c *CliPaths) SearchPath() []string {
	seen := make(map[string]struct{})
	dirs := make([]string, 0, 12)
	add := func(d string) {
		if strings.TrimSpace(d) == "" {
			return
		}
		if _, ok := seen[d]; ok {
			return
		}
		seen[d] = struct{}{}
		dirs = append(dirs, d)
	}

	add(c.PrivateNodeBin())
	if hostPath := os.Getenv("PATH"); hostPath != "" {
		for _, d := range strings.Split(hostPath, string(os.PathListSeparator)) {
			add(d)
		}
	}
	add("/opt/homebrew/bin")
	add("/usr/local/bin")
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".npm-global", "bin"))
		add(filepath.Join(home, ".local", "bin"))
	}
	return dirs
}

func cliCandidates(name string) []string {
	if runtime.GOOS == "windows" {
		return []string{name + ".exe", name + ".cmd", name + ".bat", name}
	}
	return []string{name}
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

// Find locates cli across SearchPath (or directly when cli contains a path
// separator), trying Windows-executable extensions before bare names on Windows.
func (c *CliPaths) Find(cli string) (string, bool) {
	if strings.TrimSpace(cli) == "" {
		return "", false
	}
	if strings.ContainsAny(cli, `/\`) {
		dir := filepath.Dir(cli)
		base := filepath.Base(cli)
		for _, name := range cliCandidates(base) {
			candidate := filepath.Join(dir, name)
			if isExecutableFile(candidate) {
				return candidate, true
			}
		}
		return "", false
	}
	for _, dir := range c.SearchPath() {
		for _, name := range cliCandidates(cli) {
			candidate := filepath.Join(dir, name)
			if isExecutableFile(candidate) {
				return candidate, true
			}
		}
	}
	return "", false
}

// BuildEnv constructs child process environment variables in strict precedence:
// 1. Copy base minus strip keys;
// 2. Write merged PATH;
// 3. Apply corporate proxy/CA/npm/NetworkRuntime env vars when non-empty;
// 4. Overlay caller extra variables (highest precedence).
func (c *CliPaths) BuildEnv(base []string, extra map[string]string, strip []string) []string {
	stripSet := make(map[string]struct{}, len(strip))
	for _, k := range strip {
		stripSet[k] = struct{}{}
	}

	envMap := make(map[string]string, len(base)+len(extra)+12)
	order := make([]string, 0, len(base)+len(extra)+12)
	set := func(k, v string) {
		if _, exists := envMap[k]; !exists {
			order = append(order, k)
		}
		envMap[k] = v
	}

	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, drop := stripSet[k]; drop {
			continue
		}
		set(k, v)
	}

	set("PATH", strings.Join(c.SearchPath(), string(os.PathListSeparator)))

	for k, v := range c.net.ExtraChildEnv {
		if v != "" {
			set(k, v)
		}
	}
	if c.net.HTTPProxy != "" {
		set("HTTP_PROXY", c.net.HTTPProxy)
		set("http_proxy", c.net.HTTPProxy)
	}
	if c.net.HTTPSProxy != "" {
		set("HTTPS_PROXY", c.net.HTTPSProxy)
		set("https_proxy", c.net.HTTPSProxy)
	}
	if c.net.NoProxy != "" {
		set("NO_PROXY", c.net.NoProxy)
		set("no_proxy", c.net.NoProxy)
	}
	if c.net.CABundleFile != "" {
		set("NODE_EXTRA_CA_CERTS", c.net.CABundleFile)
	}
	if c.net.NPMRegistry != "" {
		set("NPM_CONFIG_REGISTRY", c.net.NPMRegistry)
	}

	for k, v := range extra {
		set(k, v)
	}

	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+envMap[k])
	}
	return out
}
