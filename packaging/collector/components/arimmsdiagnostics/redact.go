package arimmsdiagnostics

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxDiagnosticLineRunes = 2048

var (
	bearerTokenPattern = regexp.MustCompile(`(?i)\b(bearer|basic|token)\s+[A-Za-z0-9._~+/=-]{4,}`)
	kvSecretPattern    = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|authorization|x[_-]?api[_-]?key|credential|bearer[_-]?token|dsn|connection[_-]?string)\s*([:=])\s*("[^"]*"|'[^']*'|[^\s,;}\]]+)`)
	urlUserInfoPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/:@\s]+:)([^/@\s]+)(@)`)
	pemKeyPattern      = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
	jwtPattern         = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
)

// RedactSecretLine scrubs secret material and control characters from a single log or error line.
func RedactSecretLine(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	if !utf8.ValidString(clean) {
		clean = strings.ToValidUTF8(clean, "?")
	}
	clean = pemKeyPattern.ReplaceAllString(clean, "[REDACTED_PRIVATE_KEY]")
	clean = urlUserInfoPattern.ReplaceAllString(clean, "${1}[REDACTED]${3}")
	clean = bearerTokenPattern.ReplaceAllString(clean, "$1 [REDACTED]")
	clean = kvSecretPattern.ReplaceAllString(clean, "${1}${2}[REDACTED]")
	clean = jwtPattern.ReplaceAllString(clean, "[REDACTED_JWT]")
	clean = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, clean)
	clean = strings.TrimSpace(clean)
	runes := []rune(clean)
	if len(runes) > maxDiagnosticLineRunes {
		clean = string(runes[:maxDiagnosticLineRunes]) + "..."
	}
	return clean
}
