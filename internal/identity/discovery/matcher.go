package discovery

import (
	"strings"
)

// SanitizeImage strips any accidental registry user:pass@ prefix and bounds length.
func SanitizeImage(raw string) string {
	img := strings.TrimSpace(raw)
	if img == "" {
		return ""
	}
	if at := strings.LastIndex(img, "@"); at != -1 {
		// Keep digest refs like image@sha256:... intact; only strip user:pass@ before host.
		after := img[at+1:]
		if !strings.HasPrefix(after, "sha256:") && !strings.HasPrefix(after, "sha512:") {
			img = after
		}
	}
	if len(img) > 128 {
		img = img[:128]
	}
	return img
}

// NormalizeImageRepo extracts the lowercase repository basename without tag or digest.
func NormalizeImageRepo(raw string) string {
	img := SanitizeImage(raw)
	if img == "" {
		return ""
	}
	if idx := strings.Index(img, "@"); idx != -1 {
		img = img[:idx]
	}
	// Strip tag after the last colon if it appears after the last slash.
	lastSlash := strings.LastIndex(img, "/")
	lastColon := strings.LastIndex(img, ":")
	if lastColon > lastSlash {
		img = img[:lastColon]
	}
	return strings.ToLower(strings.TrimSpace(img))
}

// MatchDockerImage classifies a container image using the embedded DefaultRules.
func MatchDockerImage(rawImage string) (stack string, supported bool, normalizedName string) {
	rule, repo, matched := DefaultRules().MatchImage(rawImage)
	if repo == "" {
		return StackUnknown, false, ""
	}
	if !matched {
		return StackUnknown, false, truncateString(repo, 128)
	}
	if !rule.Supported {
		return rule.Stack, false, truncateString(repo, 128)
	}
	return rule.Stack, true, truncateString(repoBase(repo), 128)
}

// MatchProcessName classifies a host process name into a supported Fleet stack.
func MatchProcessName(procName string) (string, bool) {
	rule, _, matched := DefaultRules().MatchProcess(procName, "")
	if !matched || !rule.Supported {
		return "", false
	}
	return rule.Stack, true
}

func repoBase(repo string) string {
	if idx := strings.LastIndex(repo, "/"); idx != -1 && idx+1 < len(repo) {
		return repo[idx+1:]
	}
	return repo
}

func defaultEndpointForStack(stack string) string {
	switch stack {
	case StackPostgreSQL:
		return "127.0.0.1:5432"
	case StackMongoDB:
		return "127.0.0.1:27017"
	case StackRedis:
		return "127.0.0.1:6379"
	case StackMySQL:
		return "127.0.0.1:3306"
	case StackNginx:
		return "127.0.0.1:80"
	case StackKafka:
		return "127.0.0.1:9092"
	case StackClickHouse:
		return "127.0.0.1:8123"
	case StackRabbitMQ:
		return "127.0.0.1:5672"
	default:
		return ""
	}
}

func truncateString(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
