package chat

import "strings"

// TurnFailure uses only known error categories. Raw provider messages may
// contain credentials, account identifiers or request content.
func TurnFailure(reason string) string {
	s := strings.ToLower(reason)
	has := func(parts ...string) bool {
		for _, part := range parts {
			if strings.Contains(s, part) {
				return true
			}
		}
		return false
	}
	switch {
	case has("insufficient_quota", "billing_hard_limit", "insufficient credits", "credit balance", "billing limit"):
		return "Turn failed. Check your provider’s billing and available credits before retrying."
	case has("rate_limit", "rate limit", "too many requests", "usage_limit", "usage limit"):
		return "Turn failed. The provider’s usage limit was reached. Wait for it to reset before retrying."
	case has("authentication_error", "invalid_api_key", "invalid api key", "unauthorized", "token expired", "token_expired", "sign in again", "not logged in"):
		return "Turn failed. Sign in to the agent on the machine running this work, then retry."
	case has("context_length", "context window", "context limit", "maximum context"):
		return "Turn failed. The conversation is too long. Try /compact or start a new work."
	case has("connection reset", "connection refused", "network is unreachable", "network error", "timed out", "timeout"):
		return "Turn failed. Check the machine’s connection and the latest reply before retrying."
	}
	return "Turn failed. Open Terminal for details."
}
