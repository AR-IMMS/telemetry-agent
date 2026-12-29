package discovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

const (
	DockerAccessAccessible       = "accessible"
	DockerAccessPermissionDenied = "permission_denied"
	DockerAccessUnavailable      = "unavailable"

	StackPostgreSQL = "postgresql"
	StackMongoDB    = "mongodb"
	StackRedis      = "redis"
	StackMySQL      = "mysql"
	StackNginx      = "nginx"
	StackKafka      = "kafka"
	StackClickHouse = "clickhouse"
	StackRabbitMQ   = "rabbitmq"
	StackDocker     = "docker"
	StackHost       = "host"
	StackUnknown    = "unknown"

	RuntimeContainer = "container"
	RuntimeSystemd   = "systemd"
	RuntimeHost      = "host"

	SourceDockerContainer = "docker_container"
	SourceHostProcess     = "host_process"
	SourceSystemdUnit     = "systemd_unit"
	SourceListeningPort   = "listening_port"
	SourceConfigHint      = "config_hint"
	SourceTCPPort         = "tcp_port"
	SourceHostBaseline    = "host_baseline"

	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"

	MaxDetectedStacks = 30
	MaxUnknownStacks  = 20
	MaxSignals        = 16
)

// DetectedStack describes one runtime stack or container workload observed on a host.
type DetectedStack struct {
	Stack         string   `json:"stack"`
	Supported     bool     `json:"supported"`
	Source        string   `json:"source"`
	Confidence    string   `json:"confidence"`
	RuntimeEnv    string   `json:"runtime_env,omitempty"`
	Signals       []string `json:"signals,omitempty"`
	RuleID        string   `json:"rule_id,omitempty"`
	Priority      int      `json:"priority,omitempty"`
	TemplateHint  string   `json:"template_hint,omitempty"`
	Name          string   `json:"name,omitempty"`
	Image         string   `json:"image,omitempty"`
	ContainerName string   `json:"container_name,omitempty"`
	EndpointHint  string   `json:"endpoint_hint,omitempty"`
	Ports         []int    `json:"ports,omitempty"`
}

// Report is the secret-free host stack auto-discovery snapshot sent to Fleet Manager.
type Report struct {
	OS             string          `json:"os,omitempty"`
	DockerAccess   string          `json:"docker_access"`
	DetectedStacks []DetectedStack `json:"detected_stacks"`
	ScannedAt      time.Time       `json:"scanned_at"`
}

// Fingerprint computes a canonical SHA-256 digest of Report ignoring ScannedAt
// so background reporters only POST when observed stacks or docker access change.
func Fingerprint(r Report) string {
	type canonical struct {
		OS             string          `json:"os,omitempty"`
		DockerAccess   string          `json:"docker_access"`
		DetectedStacks []DetectedStack `json:"detected_stacks"`
	}
	stacks := make([]DetectedStack, len(r.DetectedStacks))
	copy(stacks, r.DetectedStacks)
	for i := range stacks {
		if len(stacks[i].Ports) > 1 {
			ports := make([]int, len(stacks[i].Ports))
			copy(ports, stacks[i].Ports)
			slices.Sort(ports)
			stacks[i].Ports = ports
		}
		if len(stacks[i].Signals) > 1 {
			sigs := make([]string, len(stacks[i].Signals))
			copy(sigs, stacks[i].Signals)
			slices.Sort(sigs)
			stacks[i].Signals = sigs
		}
	}
	slices.SortFunc(stacks, compareDetectedStack)
	b, _ := json.Marshal(canonical{
		OS:             strings.ToLower(strings.TrimSpace(r.OS)),
		DockerAccess:   strings.TrimSpace(r.DockerAccess),
		DetectedStacks: stacks,
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func compareDetectedStack(a, b DetectedStack) int {
	// Supported entries always come before unknown workloads.
	if a.Supported != b.Supported {
		if a.Supported {
			return -1
		}
		return 1
	}
	if a.Priority != b.Priority {
		if a.Priority > b.Priority {
			return -1
		}
		return 1
	}
	if c := strings.Compare(a.Stack, b.Stack); c != 0 {
		return c
	}
	if c := strings.Compare(a.RuntimeEnv, b.RuntimeEnv); c != 0 {
		return c
	}
	if c := strings.Compare(a.Source, b.Source); c != 0 {
		return c
	}
	if c := strings.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	return strings.Compare(a.ContainerName, b.ContainerName)
}
