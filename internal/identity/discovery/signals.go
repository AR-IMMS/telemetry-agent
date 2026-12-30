package discovery

import (
	"context"
	"os"
	"regexp"
	"strings"
)

// ProcessInfo captures lightweight, secret-free host process metadata.
type ProcessInfo struct {
	PID     int
	Name    string
	Cmdline string
}

// ListeningSocket links an open TCP listening port to its owning process when readable.
type ListeningSocket struct {
	Port        int
	PID         int
	ProcessName string
	Addr        string
}

// SystemdUnit represents a running systemd service unit observed on Linux hosts.
type SystemdUnit struct {
	Name     string
	SubState string
	MainPID  int
}

var (
	// Matches optionally quoted values ("...", '...', or unquoted token).
	longSecretFlagRe  = regexp.MustCompile(`(?i)(--?(?:password|passwd|pass|token|secret|api[-_]?key|auth[-_]?key|access[-_]?key|requirepass|masterauth)[=\s]+)(?:"[^"]*"|'[^']*'|[^\s"']+)`)
	shortPassFlagRe   = regexp.MustCompile(`(\s-p\s+)(?:"[^"]*"|'[^']*'|[^\s"']+)`)
	shortMySQLPassRe  = regexp.MustCompile(`(?i)(\b(?:mysql|mysqldump|mysqladmin)\b[^\n]*?\s-p)([^\s"'-][^\s"']*)`)
	uriCredsRe        = regexp.MustCompile(`(://[^:/\s"']*):([^@/\s"']+)@`)
	envInlineSecretRe = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:PASSWORD|PASSWD|MYSQL_PWD|TOKEN|SECRET|API_KEY|ACCESS_KEY|REQUIREPASS|MASTERAUTH|DATABASE_URL|AUTH_TOKEN)[A-Z0-9_]*)=(?:"[^"]*"|'[^']*'|[^\s"']+)`)
)

// SanitizeCmdline strips null separators, redacts sensitive CLI/env/URI values, and bounds length.
func SanitizeCmdline(raw string) string {
	s := strings.ReplaceAll(raw, "\x00", " ")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = uriCredsRe.ReplaceAllString(s, `${1}:<redacted>@`)
	s = longSecretFlagRe.ReplaceAllString(s, `${1}<redacted>`)
	s = shortPassFlagRe.ReplaceAllString(s, `${1}<redacted>`)
	s = shortMySQLPassRe.ReplaceAllString(s, `${1}<redacted>`)
	s = envInlineSecretRe.ReplaceAllString(s, `${1}=<redacted>`)
	return truncateString(s, 256)
}

// ScanConfigAndEnvHints safely checks existence of rule config files (without reading
// contents) and presence of env hint keys (without reading or returning env values).
func ScanConfigAndEnvHints(_ context.Context, rules []StackRule) map[string][]string {
	out := make(map[string][]string)
	for _, r := range rules {
		var hints []string
		for _, cfgPath := range r.ConfigPaths {
			if cfgPath == "" {
				continue
			}
			if _, err := os.Stat(cfgPath); err == nil {
				hints = append(hints, "config_exists:"+cfgPath)
			}
		}
		for _, envKey := range r.EnvKeyHints {
			if envKey == "" {
				continue
			}
			if _, ok := os.LookupEnv(envKey); ok {
				hints = append(hints, "env_present:"+envKey)
			}
		}
		if len(hints) > 0 {
			out[r.ID] = hints
		}
	}
	return out
}
