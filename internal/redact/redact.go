// Package redact masks credentials and secret-like tokens in raw debug output.
package redact

import (
	"regexp"
	"strings"
)

var (
	// Authorization headers in HTTP/text or JSON form.
	authHeaderTextRe = regexp.MustCompile(`(?im)(authorization\s*:\s*)(?:bearer\s+)?\S+`)
	authHeaderJSONRe = regexp.MustCompile(`(?i)("authorization"\s*:\s*)"[^"]*"`)

	// Bearer <token> anywhere.
	bearerRe = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9\-._~+/]+=*`)

	// JWTs (eyJ...) with 1 or more dot-separated base64url segments.
	jwtRe = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*`)

	// API keys starting with sk- (e.g. sk-ant-..., sk-proj-...).
	skKeyRe = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)

	// Long (>=32 char) base64, base64url, or hex-like strings (= only as trailing padding).
	longTokenRe = regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`)
)

const placeholder = "[REDACTED]"

// Redact masks secrets in raw bytes and returns the redacted string.
func Redact(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	return RedactString(string(raw))
}

// RedactString masks secrets in s and returns the redacted string.
func RedactString(s string) string {
	if s == "" {
		return ""
	}
	s = authHeaderJSONRe.ReplaceAllString(s, `$1"`+placeholder+`"`)
	s = authHeaderTextRe.ReplaceAllString(s, `${1}`+placeholder)
	s = bearerRe.ReplaceAllString(s, `${1}`+placeholder)
	s = jwtRe.ReplaceAllString(s, placeholder)
	s = skKeyRe.ReplaceAllString(s, placeholder)
	s = longTokenRe.ReplaceAllStringFunc(s, func(m string) string {
		// Avoid re-redacting our own placeholder if somehow adjacent.
		if strings.Contains(m, placeholder) {
			return m
		}
		return placeholder
	})
	return s
}
