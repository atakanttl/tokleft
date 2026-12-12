package redact

import (
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantGone []string
		wantKept []string
	}{
		{
			name:  "empty",
			input: "",
		},
		{
			name:     "jwt",
			input:    `{"token":"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U","ok":true}`,
			wantGone: []string{"eyJhbGci", "dozjgNry"},
			wantKept: []string{`"token":"[REDACTED]"`, `"ok":true`},
		},
		{
			name:     "sk key",
			input:    `key=sk-ant-api03-1234567890abcdef and sk-proj-abcdefghij`,
			wantGone: []string{"sk-ant-api03", "sk-proj-abcdefghij"},
			wantKept: []string{"key=[REDACTED] and [REDACTED]"},
		},
		{
			name:     "bearer header and value",
			input:    "Authorization: Bearer short_tok\nX-Other: Bearer another-token-123\n",
			wantGone: []string{"short_tok", "another-token-123"},
			wantKept: []string{"Authorization: [REDACTED]", "X-Other: Bearer [REDACTED]"},
		},
		{
			name:     "json authorization header",
			input:    `{"Authorization": "Bearer secret123", "status": "ok"}`,
			wantGone: []string{"secret123"},
			wantKept: []string{`"Authorization": "[REDACTED]"`, `"status": "ok"`},
		},
		{
			name:     "long base64 and hex",
			input:    `hex=0123456789abcdef0123456789abcdef b64=ABCDEFGHIJKLMNOPQRSTUVWXYZabcdef== short=abc123`,
			wantGone: []string{"0123456789abcdef0123456789abcdef", "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdef=="},
			wantKept: []string{"hex=[REDACTED]", "b64=[REDACTED]", "short=abc123"},
		},
		{
			name:     "preserves normal timestamps and urls",
			input:    `{"resetsAt":"2026-12-13T05:49:38.876Z","url":"https://api.anthropic.com/api/oauth/usage"}`,
			wantKept: []string{"2026-12-13T05:49:38.876Z", "https://api.anthropic.com/api/oauth/usage"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact([]byte(tc.input))
			for _, s := range tc.wantGone {
				if strings.Contains(got, s) {
					t.Errorf("Redact(%q) still contains %q: %q", tc.input, s, got)
				}
			}
			for _, s := range tc.wantKept {
				if !strings.Contains(got, s) {
					t.Errorf("Redact(%q) missing %q: %q", tc.input, s, got)
				}
			}
		})
	}
}
