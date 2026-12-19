package opampsupervisorconfig

import (
	"slices"
	"strings"
)

const (
	maxAttributes        = 64
	maxAttrKeyLength     = 128
	maxAttrValueLength   = 256
	maxEnvKeysAttrLength = 4096

	// AgentEnvKeysAttribute carries sorted, comma-separated collector.env variable names (never values).
	AgentEnvKeysAttribute = "arimms.env_keys"
)

// HostHardwareAttributes carries bounded host hardware facts emitted via OpAMP AgentDescription.
type HostHardwareAttributes struct {
	OSVersion    string
	Vendor       string
	SerialNumber string
	IPAddresses  []string
}

// BuildAgentAttributes constructs normalized OpAMP non_identifying_attributes
// matching fleet-manager's normalizeReport & Policy.Matches contract.
func BuildAgentAttributes(osName, arch, hostname, env string, hostTags map[string]string) map[string]string {
	return BuildAgentAttributesWithEnvKeys(osName, arch, hostname, env, hostTags, nil)
}

// BuildAgentAttributesWithEnvKeys builds normalized OpAMP attributes including configured env variable names (never values).
func BuildAgentAttributesWithEnvKeys(osName, arch, hostname, env string, hostTags map[string]string, envKeys []string) map[string]string {
	return BuildAgentAttributesFull(osName, arch, hostname, env, hostTags, envKeys, HostHardwareAttributes{})
}

// BuildAgentAttributesFull builds normalized OpAMP attributes including env keys and bounded host hardware facts.
func BuildAgentAttributesFull(osName, arch, hostname, env string, hostTags map[string]string, envKeys []string, hw HostHardwareAttributes) map[string]string {
	attrs := make(map[string]string, len(hostTags)+12)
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
	if v := boundAttrValue(hw.OSVersion); v != "" {
		attrs["os.description"] = v
	}
	if v := boundAttrValue(hw.Vendor); v != "" {
		attrs["host.vendor"] = v
	}
	if v := boundAttrValue(hw.SerialNumber); v != "" {
		attrs["host.serial_number"] = v
	}
	if encodedIPs := encodeIPAddresses(hw.IPAddresses); encodedIPs != "" {
		attrs["host.ip"] = encodedIPs
	}

	for rawKey, rawVal := range hostTags {
		key := normalizeHostTagKey(rawKey)
		val := strings.TrimSpace(rawVal)
		if key == "" || val == "" {
			continue
		}
		attrs[key] = val
	}

	if encodedKeys := encodeEnvKeys(envKeys); encodedKeys != "" {
		attrs[AgentEnvKeysAttribute] = encodedKeys
	}

	return attrs
}

func encodeEnvKeys(rawKeys []string) string {
	if len(rawKeys) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(rawKeys))
	cleaned := make([]string, 0, len(rawKeys))
	for _, raw := range rawKeys {
		k := strings.TrimSpace(raw)
		if k == "" || k == "OTEL_GATEWAY_ENDPOINT" || strings.HasPrefix(k, "AR_IMMS_") {
			continue
		}
		if strings.ContainsAny(k, "=\r\n\x00, \t") {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		cleaned = append(cleaned, k)
	}
	if len(cleaned) == 0 {
		return ""
	}
	slices.Sort(cleaned)
	var b strings.Builder
	for _, k := range cleaned {
		addLen := len(k)
		if b.Len() > 0 {
			addLen++
		}
		if b.Len()+addLen > maxEnvKeysAttrLength {
			break
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
	}
	return b.String()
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

func boundAttrValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > maxAttrValueLength {
		return strings.TrimSpace(trimmed[:maxAttrValueLength])
	}
	return trimmed
}

func encodeIPAddresses(rawIPs []string) string {
	if len(rawIPs) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(rawIPs))
	var b strings.Builder
	count := 0
	for _, raw := range rawIPs {
		ip := strings.TrimSpace(raw)
		if ip == "" {
			continue
		}
		if _, dup := seen[ip]; dup {
			continue
		}
		addLen := len(ip)
		if b.Len() > 0 {
			addLen++
		}
		if b.Len()+addLen > maxAttrValueLength || count >= 8 {
			break
		}
		seen[ip] = struct{}{}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(ip)
		count++
	}
	return b.String()
}
