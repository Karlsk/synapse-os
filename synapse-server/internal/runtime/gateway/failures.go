package gateway

import (
	"regexp"
	"strings"
)

var (
	endpointStatusPattern = regexp.MustCompile(
		`(?i)(api error|status|http|code)[^\n]{0,16}?\b(401|402|403|429|500|502|503|504|529)\b`,
	)
	model404Pattern = regexp.MustCompile(`\b404\b`)

	endpointFailurePhrases = []string{
		"invalid api key", "invalid x-api-key", "invalid_api_key", "incorrect api key", "authentication_error",
		"authentication failed", "unauthorized", "forbidden", "api key not valid",
		"failed to authenticate", "oauth session expired", "oauth token has expired",
		"rate limit", "rate_limit", "too many requests", "quota", "insufficient_quota", "credit balance",
		"billing", "额度", "余额不足", "欠费",
		"overloaded", "service unavailable", "bad gateway", "gateway timeout", "internal server error",
		"econnrefused", "econnreset", "enotfound", "etimedout", "connection refused", "connection error",
		"fetch failed", "socket hang up", "could not resolve host", "error sending request", "network error",
		"无法连接",
	}

	modelGonePhrases = []string{
		"model not found", "model_not_found", "not_found_error",
		"does not exist", "no such model", "unknown model", "invalid model", "model is not supported",
		"not supported model", "deprecated", "模型不存在", "模型不可用",
	}
)

// IsEndpointFailure reports whether errMsg indicates a recoverable endpoint or
// credential failure (rejected key, exhausted quota/rate limit, upstream 5xx,
// or network error) that switching to another pool key can resolve.
func IsEndpointFailure(errMsg string) bool {
	if strings.TrimSpace(errMsg) == "" {
		return false
	}
	if endpointStatusPattern.MatchString(errMsg) {
		return true
	}
	lower := strings.ToLower(errMsg)
	for _, phrase := range endpointFailurePhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

// IsModelFailure reports whether errMsg indicates the requested model could not
// be reached or used at all (any endpoint failure plus model-not-found / 404).
func IsModelFailure(errMsg string) bool {
	if IsEndpointFailure(errMsg) {
		return true
	}
	if strings.TrimSpace(errMsg) == "" {
		return false
	}
	lower := strings.ToLower(errMsg)
	for _, phrase := range modelGonePhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return model404Pattern.MatchString(lower)
}
