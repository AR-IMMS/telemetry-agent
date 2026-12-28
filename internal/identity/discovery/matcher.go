package discovery

import (
	"path"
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

// MatchDockerImage classifies a container image into a canonical Fleet stack
// or ("unknown", false, repoName) for unsupported workloads.
func MatchDockerImage(rawImage string) (stack string, supported bool, normalizedName string) {
	repo := NormalizeImageRepo(rawImage)
	if repo == "" {
		return StackUnknown, false, ""
	}
	base := path.Base(repo)
	switch {
	case isPostgreSQLRepo(repo, base):
		return StackPostgreSQL, true, base
	case isMongoDBRepo(repo, base):
		return StackMongoDB, true, base
	case isRedisRepo(repo, base):
		return StackRedis, true, base
	default:
		if len(repo) > 128 {
			repo = repo[:128]
		}
		return StackUnknown, false, repo
	}
}

func isPostgreSQLRepo(repo, base string) bool {
	if strings.Contains(repo, "bitnami/postgresql") || strings.Contains(repo, "postgres") || strings.Contains(repo, "postgis") || strings.Contains(repo, "timescaledb") {
		// Exclude exporters/proxies that aren't database servers themselves.
		if strings.Contains(base, "exporter") || strings.Contains(base, "pgbouncer") || strings.Contains(base, "pgadmin") {
			return false
		}
		return true
	}
	return false
}

func isMongoDBRepo(repo, base string) bool {
	if strings.Contains(base, "exporter") || strings.Contains(base, "express") || strings.Contains(base, "compass") {
		return false
	}
	return base == "mongo" || base == "mongodb" ||
		strings.Contains(repo, "bitnami/mongodb") ||
		strings.Contains(repo, "percona/percona-server-mongodb") ||
		strings.Contains(repo, "mongodb/mongodb-community-server") ||
		strings.Contains(repo, "mongodb/mongodb-enterprise-server")
}

func isRedisRepo(repo, base string) bool {
	if strings.Contains(base, "exporter") || strings.Contains(base, "insight") || strings.Contains(base, "commander") {
		return false
	}
	return base == "redis" || base == "redis-stack" || base == "redis-stack-server" || base == "valkey" ||
		strings.Contains(repo, "bitnami/redis") ||
		strings.Contains(repo, "bitnami/valkey")
}

// MatchProcessName classifies a host process name into a supported Fleet stack.
func MatchProcessName(procName string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(procName))
	name = strings.TrimSuffix(name, ".exe")
	switch name {
	case "postgres", "postmaster":
		return StackPostgreSQL, true
	case "mongod", "mongos":
		return StackMongoDB, true
	case "redis-server", "valkey-server":
		return StackRedis, true
	default:
		return "", false
	}
}

func defaultEndpointForStack(stack string) string {
	switch stack {
	case StackPostgreSQL:
		return "127.0.0.1:5432"
	case StackMongoDB:
		return "127.0.0.1:27017"
	case StackRedis:
		return "127.0.0.1:6379"
	default:
		return ""
	}
}

func truncateString(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return s[:max]
	}
	return s
}
