package ingress

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	subjectAgentRevoked          = "fleet.agent.revoked"
	subjectAgentUninstalled      = "fleet.agent.uninstalled"
	subjectOTLPCredentialRotated = "fleet.otlp.credential_rotated"
)

type revocationEventEnvelope struct {
	Payload *revocationEventFields `json:"payload"`
	revocationEventFields
}

type revocationEventFields struct {
	AgentID string `json:"agent_id"`
	NodeID  string `json:"node_id"`
}

// StartNATSEvictor connects to NATS and evicts cached OTLP principals whenever
// a fleet.agent.revoked or fleet.otlp.credential_rotated event is published.
// It returns a close function.
func StartNATSEvictor(natsURL string, cache *CachedVerifier, logger *slog.Logger) (func(), error) {
	if strings.TrimSpace(natsURL) == "" || cache == nil {
		return func() {}, nil
	}
	nc, err := nats.Connect(
		natsURL,
		nats.Name("ar-imms-otlp-ingress-evictor"),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("connect NATS for OTLP cache eviction: %w", err)
	}
	onEvent := func(msg *nats.Msg) {
		agentID, nodeID, parseErr := ParseRevocationIDs(msg.Data)
		if parseErr != nil {
			if logger != nil {
				logger.Warn("ignoring malformed revocation message", "subject", msg.Subject, "error", parseErr)
			}
			return
		}
		cache.Evict(agentID, nodeID)
	}
	revokedSub, err := nc.Subscribe(subjectAgentRevoked, onEvent)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("subscribe %s: %w", subjectAgentRevoked, err)
	}
	uninstalledSub, err := nc.Subscribe(subjectAgentUninstalled, onEvent)
	if err != nil {
		_ = revokedSub.Unsubscribe()
		nc.Close()
		return nil, fmt.Errorf("subscribe %s: %w", subjectAgentUninstalled, err)
	}
	rotatedSub, err := nc.Subscribe(subjectOTLPCredentialRotated, onEvent)
	if err != nil {
		_ = revokedSub.Unsubscribe()
		_ = uninstalledSub.Unsubscribe()
		nc.Close()
		return nil, fmt.Errorf("subscribe %s: %w", subjectOTLPCredentialRotated, err)
	}
	return func() {
		_ = revokedSub.Unsubscribe()
		_ = uninstalledSub.Unsubscribe()
		_ = rotatedSub.Unsubscribe()
		nc.Close()
	}, nil
}

// ParseRevocationIDs extracts agent_id and/or node_id from either flat Fleet
// revocation messages or Core BusinessFactEnvelope payloads.
func ParseRevocationIDs(raw []byte) (agentID, nodeID string, err error) {
	var env revocationEventEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", "", err
	}
	fields := env.revocationEventFields
	if env.Payload != nil {
		fields = *env.Payload
	}
	agentID = strings.TrimSpace(fields.AgentID)
	nodeID = strings.TrimSpace(fields.NodeID)
	if agentID == "" && nodeID == "" {
		return "", "", errors.New("revocation payload missing agent_id and node_id")
	}
	return agentID, nodeID, nil
}
