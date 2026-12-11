package ingress

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	logscollectorpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricscollectorpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	tracecollectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

const (
	maxOTLPBodyBytes = 4 << 20
	requestTimeout   = 10 * time.Second
	contentTypeJSON  = "application/json"
	contentTypeProto = "application/x-protobuf"
	agentIDAttrKey   = "agent_id"
)

var errBodyTooLarge = errors.New("OTLP body too large")

// Principal is the Fleet-authenticated identity and authorization for one request.
type Principal struct {
	AgentID   string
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
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	principal, err := h.verifier.Verify(ctx, token)
	if err != nil {
		http.Error(w, "credential authority unavailable", http.StatusServiceUnavailable)
		return
	}
	if principal.AgentID == "" || principal.ExpiresAt.Before(time.Now()) && !principal.ExpiresAt.IsZero() {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if principal.Scope != "otlp.write" {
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
		http.Error(w, "invalid OTLP request body", http.StatusBadRequest)
		return
	}

	var clean []byte
	if contentType == contentTypeProto {
		clean, err = rewriteAgentIDProto(body, r.URL.Path, principal.AgentID)
	} else {
		clean, err = rewriteAgentID(body, signalField(r.URL.Path), principal.AgentID)
	}
	if err != nil {
		http.Error(w, "invalid OTLP payload", http.StatusBadRequest)
		return
	}

	forward, err := http.NewRequestWithContext(ctx, http.MethodPost, h.gateway+r.URL.Path, bytes.NewReader(clean))
	if err != nil {
		http.Error(w, "Gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	forward.Header.Set("Content-Type", contentType)
	response, err := h.client.Do(forward)
	if err != nil {
		http.Error(w, "Gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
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

func rewriteAgentIDProto(body []byte, path, agentID string) ([]byte, error) {
	switch path {
	case "/v1/metrics":
		var req metricscollectorpb.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		if len(req.ResourceMetrics) == 0 {
			return nil, fmt.Errorf("OTLP resourceMetrics is missing")
		}
		for _, rm := range req.ResourceMetrics {
			if rm == nil {
				return nil, fmt.Errorf("OTLP resourceMetrics entry is nil")
			}
			rm.Resource = setResourceAgentIDProto(rm.Resource, agentID)
			for _, sm := range rm.ScopeMetrics {
				if sm == nil {
					continue
				}
				if sm.Scope != nil {
					sm.Scope.Attributes = scrubProtoAttrs(sm.Scope.Attributes)
				}
				for _, m := range sm.Metrics {
					scrubMetricDataPointsProto(m)
				}
			}
		}
		return proto.Marshal(&req)

	case "/v1/logs":
		var req logscollectorpb.ExportLogsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		if len(req.ResourceLogs) == 0 {
			return nil, fmt.Errorf("OTLP resourceLogs is missing")
		}
		for _, rl := range req.ResourceLogs {
			if rl == nil {
				return nil, fmt.Errorf("OTLP resourceLogs entry is nil")
			}
			rl.Resource = setResourceAgentIDProto(rl.Resource, agentID)
			for _, sl := range rl.ScopeLogs {
				if sl == nil {
					continue
				}
				if sl.Scope != nil {
					sl.Scope.Attributes = scrubProtoAttrs(sl.Scope.Attributes)
				}
				for _, lr := range sl.LogRecords {
					if lr != nil {
						lr.Attributes = scrubProtoAttrs(lr.Attributes)
					}
				}
			}
		}
		return proto.Marshal(&req)

	case "/v1/traces":
		var req tracecollectorpb.ExportTraceServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		if len(req.ResourceSpans) == 0 {
			return nil, fmt.Errorf("OTLP resourceSpans is missing")
		}
		for _, rs := range req.ResourceSpans {
			if rs == nil {
				return nil, fmt.Errorf("OTLP resourceSpans entry is nil")
			}
			rs.Resource = setResourceAgentIDProto(rs.Resource, agentID)
			for _, ss := range rs.ScopeSpans {
				if ss == nil {
					continue
				}
				if ss.Scope != nil {
					ss.Scope.Attributes = scrubProtoAttrs(ss.Scope.Attributes)
				}
				for _, sp := range ss.Spans {
					if sp == nil {
						continue
					}
					sp.Attributes = scrubProtoAttrs(sp.Attributes)
					for _, ev := range sp.Events {
						if ev != nil {
							ev.Attributes = scrubProtoAttrs(ev.Attributes)
						}
					}
					for _, ln := range sp.Links {
						if ln != nil {
							ln.Attributes = scrubProtoAttrs(ln.Attributes)
						}
					}
				}
			}
		}
		return proto.Marshal(&req)

	default:
		return nil, fmt.Errorf("unsupported OTLP signal path %q", path)
	}
}

func setResourceAgentIDProto(res *resourcepb.Resource, agentID string) *resourcepb.Resource {
	if res == nil {
		res = &resourcepb.Resource{}
	}
	res.Attributes = append(scrubProtoAttrs(res.Attributes), &commonpb.KeyValue{
		Key:   agentIDAttrKey,
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: agentID}},
	})
	return res
}

func scrubProtoAttrs(attrs []*commonpb.KeyValue) []*commonpb.KeyValue {
	if len(attrs) == 0 {
		return attrs
	}
	kept := attrs[:0]
	for _, kv := range attrs {
		if kv != nil && kv.Key != agentIDAttrKey {
			kept = append(kept, kv)
		}
	}
	return kept
}

func scrubMetricDataPointsProto(m *metricspb.Metric) {
	if m == nil {
		return
	}
	switch data := m.Data.(type) {
	case *metricspb.Metric_Gauge:
		if data.Gauge != nil {
			scrubNumberDataPoints(data.Gauge.DataPoints)
		}
	case *metricspb.Metric_Sum:
		if data.Sum != nil {
			scrubNumberDataPoints(data.Sum.DataPoints)
		}
	case *metricspb.Metric_Histogram:
		if data.Histogram != nil {
			for _, dp := range data.Histogram.DataPoints {
				if dp != nil {
					dp.Attributes = scrubProtoAttrs(dp.Attributes)
					scrubExemplars(dp.Exemplars)
				}
			}
		}
	case *metricspb.Metric_ExponentialHistogram:
		if data.ExponentialHistogram != nil {
			for _, dp := range data.ExponentialHistogram.DataPoints {
				if dp != nil {
					dp.Attributes = scrubProtoAttrs(dp.Attributes)
					scrubExemplars(dp.Exemplars)
				}
			}
		}
	case *metricspb.Metric_Summary:
		if data.Summary != nil {
			for _, dp := range data.Summary.DataPoints {
				if dp != nil {
					dp.Attributes = scrubProtoAttrs(dp.Attributes)
				}
			}
		}
	}
}

func scrubNumberDataPoints(dps []*metricspb.NumberDataPoint) {
	for _, dp := range dps {
		if dp != nil {
			dp.Attributes = scrubProtoAttrs(dp.Attributes)
			scrubExemplars(dp.Exemplars)
		}
	}
}

func scrubExemplars(exemplars []*metricspb.Exemplar) {
	for _, ex := range exemplars {
		if ex != nil {
			ex.FilteredAttributes = scrubProtoAttrs(ex.FilteredAttributes)
		}
	}
}

func rewriteAgentID(body []byte, field, agentID string) ([]byte, error) {
	var document map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF || document == nil {
		return nil, fmt.Errorf("OTLP JSON must contain one object")
	}
	resources, ok := document[field].([]any)
	if !ok || len(resources) == 0 {
		return nil, fmt.Errorf("OTLP resource list is missing")
	}
	scrubAgentIDs(document)
	for _, item := range resources {
		group, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("OTLP resource group is invalid")
		}
		resource, ok := group["resource"].(map[string]any)
		if !ok {
			resource = map[string]any{}
			group["resource"] = resource
		}
		attributes, _ := resource["attributes"].([]any)
		resource["attributes"] = append(attributes, map[string]any{"key": agentIDAttrKey, "value": map[string]any{"stringValue": agentID}})
	}
	return json.Marshal(document)
}

func scrubAgentIDs(root any) {
	stack := []any{root}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch value := current.(type) {
		case map[string]any:
			for key, child := range value {
				if key == "attributes" {
					if attributes, ok := child.([]any); ok {
						kept := make([]any, 0, len(attributes))
						for _, attribute := range attributes {
							entry, ok := attribute.(map[string]any)
							if !ok || entry["key"] != agentIDAttrKey {
								kept = append(kept, attribute)
							}
						}
						value[key] = kept
						child = kept
					}
				}
				stack = append(stack, child)
			}
		case []any:
			stack = append(stack, value...)
		}
	}
}
