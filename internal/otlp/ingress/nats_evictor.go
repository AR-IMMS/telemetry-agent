package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	fleetEventsStreamName        = "FLEET_EVENTS"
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
// a fleet.agent.revoked, fleet.agent.uninstalled, or fleet.otlp.credential_rotated
// event is published. It flushes the entire cache on disconnect/reconnect and
// prefers a JetStream OrderedConsumer when the FLEET_EVENTS stream exists.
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
		nats.DisconnectErrHandler(func(_ *nats.Conn, discErr error) {
			cache.Clear()
			if logger != nil {
				logger.Warn("NATS disconnected; cleared OTLP verify cache", "error", discErr)
			}
		}),
		nats.ReconnectHandler(func(_ *nats.Conn) {
			cache.Clear()
			if logger != nil {
				logger.Info("NATS reconnected; cleared OTLP verify cache")
			}
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("connect NATS for OTLP cache eviction: %w", err)
	}
	handleRaw := func(subject string, data []byte) {
		agentID, nodeID, parseErr := ParseRevocationIDs(data)
		if parseErr != nil {
			if logger != nil {
				logger.Warn("ignoring malformed revocation message", "subject", subject, "error", parseErr)
			}
			return
		}
		cache.Evict(agentID, nodeID)
	}

	if closeJS, ok := tryStartJetStreamEvictor(nc, cache, logger, handleRaw); ok {
		return closeJS, nil
	}

	onEvent := func(msg *nats.Msg) {
		handleRaw(msg.Subject, msg.Data)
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

func tryStartJetStreamEvictor(
	nc *nats.Conn,
	cache *CachedVerifier,
	logger *slog.Logger,
	handleRaw func(subject string, data []byte),
) (func(), bool) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := js.Stream(ctx, fleetEventsStreamName); err != nil {
		if logger != nil {
			logger.Info("FLEET_EVENTS JetStream stream unavailable; falling back to Core NATS evictor", "error", err)
		}
		return nil, false
	}
	consumer, err := js.OrderedConsumer(ctx, fleetEventsStreamName, jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{
			subjectAgentRevoked,
			subjectAgentUninstalled,
			subjectOTLPCredentialRotated,
		},
		DeliverPolicy: jetstream.DeliverNewPolicy,
	})
	if err != nil {
		if logger != nil {
			logger.Warn("failed to create JetStream ordered consumer; falling back to Core NATS evictor", "error", err)
		}
		return nil, false
	}
	cc, err := consumer.Consume(
		func(msg jetstream.Msg) {
			handleRaw(msg.Subject(), msg.Data())
		},
		jetstream.ConsumeErrHandler(func(_ jetstream.ConsumeContext, consumeErr error) {
			cache.Clear()
			if logger != nil {
				logger.Warn("JetStream evictor consume error; cleared OTLP verify cache", "error", consumeErr)
			}
		}),
	)
	if err != nil {
		if logger != nil {
			logger.Warn("failed to start JetStream evictor consumer; falling back to Core NATS evictor", "error", err)
		}
		return nil, false
	}
	if logger != nil {
		logger.Info("started JetStream ordered consumer for OTLP cache eviction", "stream", fleetEventsStreamName)
	}
	return func() {
		cc.Stop()
		nc.Close()
	}, true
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
