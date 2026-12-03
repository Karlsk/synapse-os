package gateway_test

import (
	"testing"

	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
)

func TestIsEndpointFailureAndIsModelFailure(t *testing.T) {
	t.Parallel()

	endpointTrue := []string{
		"API Error: 429 Too Many Requests",
		"HTTP 401 Unauthorized",
		"status 503 service temporarily down",
		"code: 529 overloaded_error",
		"invalid_api_key provided",
		"Failed to authenticate with provider",
		"OAuth token has expired",
		"insufficient_quota on account",
		"您的账户额度已用完",
		"余额不足，请充值",
		"账户已欠费",
		"ECONNREFUSED 127.0.0.1:443",
		"socket hang up",
		"无法连接到上游服务",
	}
	for _, msg := range endpointTrue {
		if !gateway.IsEndpointFailure(msg) {
			t.Errorf("IsEndpointFailure(%q) = false, want true", msg)
		}
		if !gateway.IsModelFailure(msg) {
			t.Errorf("IsModelFailure(%q) = false, want true (superset of endpoint failure)", msg)
		}
	}

	modelOnlyTrue := []string{
		"model not found: claude-old",
		"model_not_found",
		"The model does not exist",
		"deprecated model id",
		"模型不存在",
		"该模型不可用",
		"upstream returned 404 for model",
	}
	for _, msg := range modelOnlyTrue {
		if gateway.IsEndpointFailure(msg) {
			t.Errorf("IsEndpointFailure(%q) = true, want false", msg)
		}
		if !gateway.IsModelFailure(msg) {
			t.Errorf("IsModelFailure(%q) = false, want true", msg)
		}
	}

	bothFalse := []string{
		"",
		"   ",
		"tool execution failed: permission denied on /etc/shadow",
		"syntax error near unexpected token",
		"invalid JSON in user prompt",
		"bad request: temperature out of range",
		"port 4040 already in use",
	}
	for _, msg := range bothFalse {
		if gateway.IsEndpointFailure(msg) {
			t.Errorf("IsEndpointFailure(%q) = true, want false", msg)
		}
		if gateway.IsModelFailure(msg) {
			t.Errorf("IsModelFailure(%q) = true, want false", msg)
		}
	}
}
