package ingress

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxOTLPBodyBytes = 4 << 20
	requestTimeout   = 10 * time.Second
	contentTypeJSON  = "application/json"
	contentTypeProto = "application/x-protobuf"
	agentIDAttrKey   = "agent_id"
	nodeIDAttrKey    = "node_id"
)

var errBodyTooLarge = errors.New("OTLP body too large")

// Principal is the Fleet-authenticated identity and authorization for one request.
type Principal struct {
	AgentID   string
	NodeID    string
	Scope     string
	ExpiresAt time.Time
}

// Verifier resolves an opaque bearer against Fleet on every ingestion request.
// It returns an empty AgentID for a rejected credential and an error when Fleet
// is unavailable. Implementations must not cache positive results.
type Verifier interface {
	Verify(context.Context, string) (Principal, error)
}

type handler struct {
	verifier Verifier
	client   *http.Client
	gateway  string
}

// NewHandler creates the fail-closed public OTLP/HTTP ingress supporting protobuf and JSON.
// gatewayURL must point to the private, unauthenticated Collector receiver.
func NewHandler(verifier Verifier, gatewayURL string, client *http.Client) (http.Handler, error) {
	if verifier == nil || client == nil {
		return nil, fmt.Errorf("Fleet verifier and Gateway HTTP client are required")
	}
	parsed, err := url.Parse(gatewayURL)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("internal Gateway URL must be an HTTP origin")
	}
	privateClient := *client
	privateClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return handler{verifier: verifier, client: &privateClient, gateway: strings.TrimSuffix(gatewayURL, "/")}, nil
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "TLS required", http.StatusUpgradeRequired)
		return
	}
	if r.Method != http.MethodPost || signalField(r.URL.Path) == "" {
		http.NotFound(w, r)
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (contentType != contentTypeJSON && contentType != contentTypeProto) {
		http.Error(w, "OTLP/HTTP protobuf or JSON required", http.StatusUnsupportedMediaType)
		return
	}
	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	if encoding != "" && encoding != "gzip" {
		http.Error(w, "unsupported Content-Encoding", http.StatusUnsupportedMediaType)
		return
	}
	token, ok := bearerToken(r.Header.Values("Authorization"))
	if !ok {
		slog.Warn("otlp ingress rejected missing or malformed bearer token", "method", r.Method, "path", r.URL.Path, "remote", r.RemoteAddr)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	principal, err := h.verifier.Verify(ctx, token)
	if err != nil {
		slog.Error("otlp ingress credential authority verification failed", "path", r.URL.Path, "remote", r.RemoteAddr, "error", err)
		http.Error(w, "credential authority unavailable", http.StatusServiceUnavailable)
		return
	}
	if principal.AgentID == "" || principal.ExpiresAt.Before(time.Now()) && !principal.ExpiresAt.IsZero() {
		slog.Warn("otlp ingress rejected unauthorized or expired credential", "path", r.URL.Path, "agent_id", principal.AgentID, "remote", r.RemoteAddr)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if principal.Scope != "otlp.write" {
		slog.Warn("otlp ingress rejected insufficient credential scope", "path", r.URL.Path, "agent_id", principal.AgentID, "scope", principal.Scope)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.ContentLength > maxOTLPBodyBytes {
		http.Error(w, "OTLP body too large", http.StatusRequestEntityTooLarge)
		return
	}
	body, err := readBoundedBody(r.Body, encoding)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			http.Error(w, "OTLP body too large", http.StatusRequestEntityTooLarge)
			return
		}
		slog.Warn("otlp ingress invalid request body", "path", r.URL.Path, "agent_id", principal.AgentID, "error", err)
		http.Error(w, "invalid OTLP request body", http.StatusBadRequest)
		return
	}

	var clean []byte
	if contentType == contentTypeProto {
		clean, err = rewriteAgentIDProto(body, r.URL.Path, principal.AgentID, principal.NodeID)
	} else {
		clean, err = rewriteAgentID(body, signalField(r.URL.Path), principal.AgentID, principal.NodeID)
	}
	if err != nil {
		slog.Warn("otlp ingress invalid payload", "path", r.URL.Path, "agent_id", principal.AgentID, "content_type", contentType, "error", err)
		http.Error(w, "invalid OTLP payload", http.StatusBadRequest)
		return
	}

	forward, err := http.NewRequestWithContext(ctx, http.MethodPost, h.gateway+r.URL.Path, bytes.NewReader(clean))
	if err != nil {
		slog.Error("otlp ingress failed to build gateway request", "path", r.URL.Path, "gateway", h.gateway, "error", err)
		http.Error(w, "Gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	forward.Header.Set("Content-Type", contentType)
	response, err := h.client.Do(forward)
	if err != nil {
		slog.Error("otlp ingress gateway forward failed", "path", r.URL.Path, "gateway", h.gateway, "agent_id", principal.AgentID, "error", err)
		http.Error(w, "Gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		slog.Error("otlp ingress gateway returned non-2xx status", "path", r.URL.Path, "gateway", h.gateway, "agent_id", principal.AgentID, "status_code", response.StatusCode)
		http.Error(w, "Gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", contentType)
	if contentType == contentTypeJSON {
		_, _ = io.WriteString(w, "{}")
	}
}

func readBoundedBody(r io.Reader, encoding string) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxOTLPBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxOTLPBodyBytes {
		return nil, errBodyTooLarge
	}
	if encoding != "gzip" {
		return raw, nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	decompressed, err := io.ReadAll(io.LimitReader(gz, maxOTLPBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(decompressed) > maxOTLPBodyBytes {
		return nil, errBodyTooLarge
	}
	return decompressed, nil
}

func signalField(path string) string {
	switch path {
	case "/v1/metrics":
		return "resourceMetrics"
	case "/v1/logs":
		return "resourceLogs"
	case "/v1/traces":
		return "resourceSpans"
	default:
		return ""
	}
}

func bearerToken(values []string) (string, bool) {
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
		return "", false
	}
	token := strings.TrimPrefix(values[0], "Bearer ")
	if len(token) < 32 || len(token) > 256 || strings.IndexFunc(token, func(r rune) bool {
		return r <= ' ' || r == ',' || r == ';'
	}) >= 0 {
		return "", false
	}
	return token, true
}
