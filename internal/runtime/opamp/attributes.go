package opampsupervisorconfig

import (
	"os"
	"strings"
)

const (
	// EnvAssetID identifies the simulated/managed asset node in Docker Edition.
	EnvAssetID = "AR_IMMS_ASSET_ID"
	// EnvRackID identifies the simulated/managed rack in Docker Edition.
	EnvRackID = "AR_IMMS_RACK"
	// EnvEdition identifies the agent distribution edition ("host" or "docker").
	EnvEdition = "AR_IMMS_EDITION"

	maxAttributes      = 64
	maxAttrKeyLength   = 128
	maxAttrValueLength = 256
)

// BuildAgentAttributes constructs normalized OpAMP non_identifying_attributes
// matching fleet-manager's normalizeReport & Policy.Matches contract.
func BuildAgentAttributes(osName, arch, hostname, env string, hostTags map[string]string) map[string]string {
	attrs := make(map[string]string, len(hostTags)+7)
	if v := strings.ToLower(strings.TrimSpace(osName)); v != "" {
		attrs["os.type"] = v
	}
	if v := strings.TrimSpace(arch); v != "" {
		attrs["host.arch"] = v
	}
	if v := strings.TrimSpace(hostname); v != "" {
		attrs["host.name"] = v
	}
	if v := strings.TrimSpace(env); v != "" {
		attrs["deployment.environment.name"] = v
	}

	for rawKey, rawVal := range hostTags {
		key := normalizeHostTagKey(rawKey)
		val := strings.TrimSpace(rawVal)
		if key == "" || val == "" {
			continue
		}
		attrs[key] = val
	}

	// Docker/env fallbacks when not explicitly overridden via hostTags.
	for envKey, tagName := range map[string]string{
		EnvAssetID: "asset_id",
		EnvRackID:  "rack",
		EnvEdition: "edition",
	} {
		fullKey := "arimms.tag." + tagName
		if _, exists := attrs[fullKey]; !exists {
			if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
				attrs[fullKey] = v
			}
		}
	}

	return attrs
}

func normalizeHostTagKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, prefix := range []string{"arimms.tag.", "host.tag.", "host_tags.", "tag."} {
		if strings.HasPrefix(trimmed, prefix) {
			suffix := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
			if suffix == "" {
				return ""
			}
			return "arimms.tag." + suffix
		}
	}
	return "arimms.tag." + trimmed
}
