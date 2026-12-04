package gateway

import (
	"net/http"
	"slices"
	"strings"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
)

var (
	defaultAllowedHostPrefixes = []string{"LC_", "XDG_"}

	defaultAllowedHostKeys = map[string]struct{}{
		"PATH": {}, "HOME": {}, "USER": {}, "LOGNAME": {}, "SHELL": {},
		"LANG": {}, "TZ": {}, "TERM": {}, "TMPDIR": {}, "TEMP": {}, "TMP": {},
		"SSL_CERT_FILE": {}, "SSL_CERT_DIR": {}, "NODE_EXTRA_CA_CERTS": {},
		"HTTP_PROXY": {}, "http_proxy": {}, "HTTPS_PROXY": {}, "https_proxy": {},
		"NO_PROXY": {}, "no_proxy": {}, "NPM_CONFIG_REGISTRY": {},
	}

	builtinBlockedHostKeys = []string{
		"SECRET_KEY", "SUPERAGENT_SECRET_KEY", "SYNAPSE_SECRET_KEY_FILE",
		"SUPER_ADMIN_TOKEN", "SYNAPSE_SUPER_ADMIN_TOKEN", "SYNAPSE_PROMETHEUS_TOKEN",
		"DATABASE_URL", "SYNAPSE_PG_DSN", "PGPASSWORD", "PGPASSFILE", "PGUSER",
		"S3_ACCESS_KEY", "S3_SECRET_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
		"FEISHU_APP_SECRET", "DINGTALK_CLIENT_SECRET",
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL",
		"OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_API_KEY",
	}
)

// EnvPolicy controls host environment allowlist/blocklist filtering and
// corporate proxy/CA injection for CLI child processes.
type EnvPolicy struct {
	AllowedHostKeys  []string
	ExtraBlockedKeys []string
	HTTPProxy        string
	HTTPSProxy       string
	NoProxy          string
	CABundleFile     string
}

// EnvAssembler builds vendor-specific CLI child environments, strips platform
// secrets from host environments, and produces upstream model auth headers.
type EnvAssembler struct {
	policy     EnvPolicy
	allowedSet map[string]struct{}
}

// NewEnvAssembler constructs an EnvAssembler using policy (falling back to the
// built-in safe host allowlist when policy.AllowedHostKeys is empty).
func NewEnvAssembler(policy EnvPolicy) *EnvAssembler {
	var allowed map[string]struct{}
	if len(policy.AllowedHostKeys) > 0 {
		allowed = make(map[string]struct{}, len(policy.AllowedHostKeys))
		for _, k := range policy.AllowedHostKeys {
			if k = strings.TrimSpace(k); k != "" {
				allowed[k] = struct{}{}
			}
		}
	}
	return &EnvAssembler{
		policy:     policy,
		allowedSet: allowed,
	}
}

// ForClaude returns the environment overrides and host strip list required for
// a Claude Code CLI subprocess, stripping all platform secrets and host vendor keys.
func (a *EnvAssembler) ForClaude(cred *model.RunCredential) (map[string]string, []string) {
	env := make(map[string]string, 8)
	strip := a.baseStripKeys()
	if cred != nil {
		if cred.BaseURL != "" {
			env["ANTHROPIC_BASE_URL"] = cred.BaseURL
		}
		if cred.Bearer {
			env["ANTHROPIC_AUTH_TOKEN"] = cred.APIKey
		} else {
			env["ANTHROPIC_API_KEY"] = cred.APIKey
		}
	}
	a.applyProxyEnv(env)
	return env, strip
}

// ForCodex returns the environment overrides and host strip list required for
// a Codex CLI subprocess, stripping all platform secrets and host vendor keys.
func (a *EnvAssembler) ForCodex(cred *model.RunCredential) (map[string]string, []string) {
	env := make(map[string]string, 8)
	strip := a.baseStripKeys()
	if cred != nil {
		env["CODEX_API_KEY"] = cred.APIKey
	}
	a.applyProxyEnv(env)
	return env, strip
}

// SanitizeHostEnv filters hostEnv through the blocklist and safe allowlist,
// overlays corporate proxy/CA settings, and applies per-turn extra variables last.
func (a *EnvAssembler) SanitizeHostEnv(hostEnv []string, extra map[string]string, extraStrip []string) []string {
	blocked := make(map[string]struct{}, len(builtinBlockedHostKeys)+len(a.policy.ExtraBlockedKeys)+len(extraStrip))
	for _, k := range builtinBlockedHostKeys {
		blocked[k] = struct{}{}
	}
	for _, k := range a.policy.ExtraBlockedKeys {
		blocked[k] = struct{}{}
	}
	for _, k := range extraStrip {
		blocked[k] = struct{}{}
	}

	out := make(map[string]string, len(defaultAllowedHostKeys)+len(extra))
	for _, kv := range hostEnv {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, isBlocked := blocked[k]; isBlocked {
			continue
		}
		if a.isAllowedHostKey(k) {
			out[k] = v
		}
	}
	a.applyProxyEnv(out)
	for k, v := range extra {
		out[k] = v
	}
	return mapToEnvSlice(out)
}

// AuthHeaders builds upstream authentication headers for ep (Bearer vs x-api-key).
func (a *EnvAssembler) AuthHeaders(ep *spi.ResolvedEndpoint) http.Header {
	hdr := make(http.Header)
	if ep == nil || ep.APIKey == "" {
		return hdr
	}
	if ep.Bearer {
		hdr.Set("Authorization", "Bearer "+ep.APIKey)
	} else {
		hdr.Set("x-api-key", ep.APIKey)
	}
	return hdr
}

func (a *EnvAssembler) baseStripKeys() []string {
	strip := make([]string, 0, len(builtinBlockedHostKeys)+len(a.policy.ExtraBlockedKeys))
	strip = append(strip, builtinBlockedHostKeys...)
	strip = append(strip, a.policy.ExtraBlockedKeys...)
	return strip
}

func (a *EnvAssembler) isAllowedHostKey(k string) bool {
	if a.allowedSet != nil {
		_, ok := a.allowedSet[k]
		return ok
	}
	if _, ok := defaultAllowedHostKeys[k]; ok {
		return true
	}
	for _, prefix := range defaultAllowedHostPrefixes {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func (a *EnvAssembler) applyProxyEnv(env map[string]string) {
	if a.policy.HTTPProxy != "" {
		env["HTTP_PROXY"] = a.policy.HTTPProxy
		env["http_proxy"] = a.policy.HTTPProxy
	}
	if a.policy.HTTPSProxy != "" {
		env["HTTPS_PROXY"] = a.policy.HTTPSProxy
		env["https_proxy"] = a.policy.HTTPSProxy
	}
	if a.policy.NoProxy != "" {
		env["NO_PROXY"] = a.policy.NoProxy
		env["no_proxy"] = a.policy.NoProxy
	}
	if a.policy.CABundleFile != "" {
		env["NODE_EXTRA_CA_CERTS"] = a.policy.CABundleFile
	}
}

func mapToEnvSlice(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	return out
}
