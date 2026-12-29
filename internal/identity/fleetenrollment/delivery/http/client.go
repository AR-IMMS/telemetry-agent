package http

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	pemutil "encoding/pem"
	"fmt"
	"io"
	nethttp "net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/identity/discovery"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

const maxResponseBytes = 64 << 10

// NewClientWithCA configures explicit Fleet TLS trust when a CA is supplied.
// Without a custom CA, the client retains its default TLS trust policy.
// Custom trust roots are never installed system-wide.
func NewClient(client *nethttp.Client) application.Client {
	if client == nil {
		client = &nethttp.Client{Timeout: 15 * time.Second}
	}
	secureClient := *client
	secureClient.CheckRedirect = func(_ *nethttp.Request, _ []*nethttp.Request) error {
		return nethttp.ErrUseLastResponse
	}
	return httpClient{client: &secureClient}
}

// NewClientWithCA adds an operator-supplied CA to OS trust for Fleet TLS.
// The CA is used only by this HTTP client and is never installed system-wide.
func NewClientWithCA(client *nethttp.Client, caFile string) (application.Client, error) {
	if strings.TrimSpace(caFile) == "" {
		return NewClient(client), nil
	}
	contents, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read Fleet CA file")
	}
	hasCA := false
	remaining := bytes.TrimSpace(contents)
	for len(remaining) > 0 {
		block, rest := pemutil.Decode(remaining)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("parse Fleet CA file")
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse Fleet CA certificate")
		}
		if certificate.IsCA {
			hasCA = true
		}
		remaining = bytes.TrimSpace(rest)
	}
	if !hasCA {
		return nil, fmt.Errorf("fleet CA file contains no CA certificate")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(contents) {
		return nil, fmt.Errorf("fleet CA file contains no usable PEM certificates")
	}
	if client == nil {
		client = &nethttp.Client{Timeout: 15 * time.Second}
	}
	secureClient := *client
	transport, ok := secureClient.Transport.(*nethttp.Transport)
	if secureClient.Transport == nil {
		transport, ok = nethttp.DefaultTransport.(*nethttp.Transport)
	}
	if !ok {
		return nil, fmt.Errorf("fleet TLS transport cannot be extended with a CA")
	}
	transport = transport.Clone()
	tlsConfig := transport.TLSClientConfig
	if tlsConfig == nil {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	} else {
		tlsConfig = tlsConfig.Clone()
		if tlsConfig.MinVersion < tls.VersionTLS12 {
			tlsConfig.MinVersion = tls.VersionTLS12
		}
	}

	// Reject insecure TLS settings inherited from the caller.
	if tlsConfig.InsecureSkipVerify {
		return nil, fmt.Errorf("insecure Fleet TLS verification is not supported")
	}

	tlsConfig.RootCAs = roots
	transport.TLSClientConfig = tlsConfig
	secureClient.Transport = transport
	return NewClient(&secureClient), nil
}

type httpClient struct{ client *nethttp.Client }

// Exchange sends one immutable invitation exchange to Fleet.
func (c httpClient) Exchange(ctx context.Context, origin domain.Origin, request domain.ExchangeRequest) (domain.EnrollmentResponse, error) {
	var response domain.EnrollmentResponse
	if err := request.Validate(); err != nil {
		return response, fmt.Errorf("invalid Fleet exchange request")
	}
	return c.post(ctx, origin, "/v1/enrollment/exchanges", request, []int{nethttp.StatusCreated, nethttp.StatusOK})
}

// Recover retrieves only the original exchange result using the persisted proof.
func (c httpClient) Recover(ctx context.Context, origin domain.Origin, request domain.RecoveryRequest) (domain.EnrollmentResponse, error) {
	var response domain.EnrollmentResponse
	if _, err := domain.ParseOrigin(origin.String()); err != nil {
		return response, err
	}
	if request.AttemptID == "" || request.AgentID == "" || len(request.RecoveryProof) < 32 {
		return response, fmt.Errorf("invalid Fleet recovery request")
	}
	return c.post(ctx, origin, "/v1/enrollment/recoveries", request, []int{nethttp.StatusOK})
}

// RotateOTLP exchanges the agent's active OpAMP token for a replacement OTLP bearer.
func (c httpClient) RotateOTLP(ctx context.Context, origin domain.Origin, agentID, opampToken string) (domain.OTLPCredential, error) {
	var out domain.OTLPCredential
	if _, err := domain.ParseOrigin(origin.String()); err != nil {
		return out, err
	}
	if strings.TrimSpace(agentID) == "" || strings.TrimSpace(opampToken) == "" {
		return out, fmt.Errorf("agent ID and OpAMP bearer token are required")
	}
	body, err := json.Marshal(struct {
		AgentID string `json:"agent_id"`
	}{AgentID: agentID})
	if err != nil {
		return out, fmt.Errorf("encode OTLP rotation request")
	}
	request, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodPost, origin.String()+"/v1/credentials/rotate", bytes.NewReader(body))
	if err != nil {
		return out, fmt.Errorf("create OTLP rotation request")
	}
	request.Header.Set("Authorization", "Bearer "+opampToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, application/problem+json")
	response, err := c.client.Do(request)
	if err != nil {
		return out, fmt.Errorf("send OTLP rotation request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != nethttp.StatusOK {
		return out, decodeProblem(response)
	}
	if !hasNoStore(response.Header.Get("Cache-Control")) {
		return out, fmt.Errorf("fleet credential response must include Cache-Control: no-store")
	}
	var payload struct {
		SchemaVersion int        `json:"schema_version"`
		ID            string     `json:"credential_id"`
		Token         string     `json:"credential"`
		Scope         string     `json:"credential_scope"`
		ExpiresAt     *time.Time `json:"credential_expires_at"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || payload.SchemaVersion != 1 {
		return out, fmt.Errorf("decode OTLP rotation response")
	}
	if strings.TrimSpace(payload.ID) == "" || strings.TrimSpace(payload.Token) == "" || payload.Scope != "otlp.write" || payload.ExpiresAt == nil {
		return out, fmt.Errorf("fleet OTLP rotation response is invalid")
	}
	return domain.OTLPCredential{
		ID:        payload.ID,
		Token:     payload.Token,
		Scope:     payload.Scope,
		ExpiresAt: payload.ExpiresAt,
	}, nil
}

// GetDesiredPackage queries Fleet Manager for a target binary upgrade package.
func (c httpClient) GetDesiredPackage(ctx context.Context, origin domain.Origin, opampToken, osName, arch string) (domain.DesiredPackage, error) {
	var out domain.DesiredPackage
	if _, err := domain.ParseOrigin(origin.String()); err != nil {
		return out, err
	}
	if strings.TrimSpace(opampToken) == "" {
		return out, fmt.Errorf("OpAMP bearer token is required")
	}
	query := url.Values{}
	if strings.TrimSpace(osName) != "" {
		query.Set("os", strings.ToLower(strings.TrimSpace(osName)))
	}
	if strings.TrimSpace(arch) != "" {
		query.Set("arch", strings.ToLower(strings.TrimSpace(arch)))
	}
	endpoint := origin.String() + "/v1/agents/self/desired-package"
	if encoded := query.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	request, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodGet, endpoint, nil)
	if err != nil {
		return out, fmt.Errorf("create desired-package request")
	}
	request.Header.Set("Authorization", "Bearer "+opampToken)
	request.Header.Set("Accept", "application/json, application/problem+json")
	response, err := c.client.Do(request)
	if err != nil {
		return out, fmt.Errorf("send desired-package request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == nethttp.StatusNoContent {
		return out, nil
	}
	if response.StatusCode != nethttp.StatusOK {
		return out, decodeProblem(response)
	}
	if !hasNoStore(response.Header.Get("Cache-Control")) {
		return out, fmt.Errorf("fleet desired-package response must include Cache-Control: no-store")
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil || out.SchemaVersion != 1 {
		return domain.DesiredPackage{}, fmt.Errorf("decode desired-package response")
	}
	if strings.TrimSpace(out.PackageName) == "" || strings.TrimSpace(out.Version) == "" || strings.TrimSpace(out.DownloadURL) == "" || len(strings.TrimSpace(out.SHA256)) != 64 {
		return domain.DesiredPackage{}, fmt.Errorf("fleet desired-package response is invalid")
	}
	out.HasUpdate = true
	return out, nil
}

// ReportPackageStatus submits a Mode B binary upgrade progress update to Fleet Manager.
func (c httpClient) ReportPackageStatus(ctx context.Context, origin domain.Origin, opampToken string, report domain.PackageStatusReport) error {
	if _, err := domain.ParseOrigin(origin.String()); err != nil {
		return err
	}
	if strings.TrimSpace(opampToken) == "" {
		return fmt.Errorf("OpAMP bearer token is required")
	}
	body, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode package status request")
	}
	request, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodPost, origin.String()+"/v1/agents/self/package-status", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create package status request")
	}
	request.Header.Set("Authorization", "Bearer "+opampToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, application/problem+json")
	response, err := c.client.Do(request)
	if err != nil {
		return fmt.Errorf("send package status request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == nethttp.StatusNoContent || response.StatusCode == nethttp.StatusOK {
		return nil
	}
	return decodeProblem(response)
}

// UninstallNotifyRequest describes a best-effort agent-initiated uninstall notification.
type UninstallNotifyRequest struct {
	Reason       string `json:"reason"`
	AgentVersion string `json:"agent_version,omitempty"`
	Purge        bool   `json:"purge,omitempty"`
}

// NotifyUninstall sends a best-effort POST /v1/agents/self/uninstall authenticated
// with the agent's OpAMP bearer token. 200, 204, 401, and 404 are treated as clean
// completion (already revoked or absent).
func (c httpClient) NotifyUninstall(ctx context.Context, origin domain.Origin, opampToken string, req UninstallNotifyRequest) error {
	if _, err := domain.ParseOrigin(origin.String()); err != nil {
		return err
	}
	if strings.TrimSpace(opampToken) == "" {
		return fmt.Errorf("OpAMP bearer token is required")
	}
	if strings.TrimSpace(req.Reason) == "" {
		req.Reason = "AGENT_UNINSTALLED"
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode uninstall notify request")
	}
	request, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodPost, origin.String()+"/v1/agents/self/uninstall", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create uninstall notify request")
	}
	request.Header.Set("Authorization", "Bearer "+opampToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, application/problem+json")
	response, err := c.client.Do(request)
	if err != nil {
		return fmt.Errorf("send uninstall notify request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case nethttp.StatusOK, nethttp.StatusNoContent, nethttp.StatusUnauthorized, nethttp.StatusNotFound:
		return nil
	default:
		return decodeProblem(response)
	}
}

// ReportDiscovery submits a secret-free host stack auto-discovery snapshot to Fleet Manager.
func (c httpClient) ReportDiscovery(ctx context.Context, origin domain.Origin, opampToken string, report discovery.Report) error {
	if _, err := domain.ParseOrigin(origin.String()); err != nil {
		return err
	}
	if strings.TrimSpace(opampToken) == "" {
		return fmt.Errorf("OpAMP bearer token is required")
	}
	body, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode discovery report request")
	}
	request, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodPost, origin.String()+"/v1/agents/self/discovery", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create discovery report request")
	}
	request.Header.Set("Authorization", "Bearer "+opampToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, application/problem+json")
	response, err := c.client.Do(request)
	if err != nil {
		return fmt.Errorf("send discovery report request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == nethttp.StatusOK || response.StatusCode == nethttp.StatusNoContent {
		return nil
	}
	return decodeProblem(response)
}

func (c httpClient) post(ctx context.Context, origin domain.Origin, path string, value any, successCodes []int) (domain.EnrollmentResponse, error) {
	var result domain.EnrollmentResponse
	body, err := json.Marshal(value)
	if err != nil {
		return result, fmt.Errorf("encode Fleet enrollment request")
	}
	request, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodPost, origin.String()+path, bytes.NewReader(body))
	if err != nil {
		return result, fmt.Errorf("create Fleet enrollment request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, application/problem+json")
	response, err := c.client.Do(request)
	if err != nil {
		return result, fmt.Errorf("send Fleet enrollment request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if !containsStatus(successCodes, response.StatusCode) {
		return result, decodeProblem(response)
	}
	if !hasNoStore(response.Header.Get("Cache-Control")) {
		return result, fmt.Errorf("fleet credential response must include Cache-Control: no-store")
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return domain.EnrollmentResponse{}, fmt.Errorf("decode Fleet enrollment response")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return domain.EnrollmentResponse{}, fmt.Errorf("fleet enrollment response contains trailing data")
	}
	return result, nil
}

func decodeProblem(response *nethttp.Response) error {
	var problem struct {
		Code string `json:"code"`
	}
	// Retain only the bounded, stable code; never include server detail in errors.
	_ = json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes)).Decode(&problem)
	code := safeProblemCode(problem.Code)
	retryAfter := time.Duration(0)
	if raw := strings.TrimSpace(response.Header.Get("Retry-After")); raw != "" {
		if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
			retryAfter = time.Duration(seconds) * time.Second
		}
	}
	return ProblemError{Status: response.StatusCode, Code: code, RetryAfter: retryAfter}
}

func safeProblemCode(value string) string {
	code := strings.TrimSpace(value)
	if len(code) < 2 || len(code) > 64 || code[0] < 'A' || code[0] > 'Z' {
		return ""
	}
	for i := 0; i < len(code); i++ {
		if (code[i] < 'A' || code[i] > 'Z') && (code[i] < '0' || code[i] > '9') && code[i] != '_' {
			return ""
		}
	}
	return code
}

// ProblemError contains only sanitized response metadata.
type ProblemError struct {
	Status     int
	Code       string
	RetryAfter time.Duration
}

// OutcomeUncertain reports whether Fleet may have committed the exchange despite its response status.
func (e ProblemError) OutcomeUncertain() bool {
	return e.Status == nethttp.StatusRequestTimeout || e.Status == nethttp.StatusTooEarly ||
		e.Status == nethttp.StatusTooManyRequests || e.Status >= nethttp.StatusInternalServerError
}

// Error returns a safe status and optional machine code without response detail.
func (e ProblemError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("Fleet returned HTTP %d (%s)", e.Status, e.Code)
	}
	return fmt.Sprintf("Fleet returned HTTP %d", e.Status)
}

func containsStatus(values []int, status int) bool {
	for _, value := range values {
		if value == status {
			return true
		}
	}
	return false
}

func hasNoStore(value string) bool {
	for _, directive := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(directive), "no-store") {
			return true
		}
	}
	return false
}
