package ingress

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	logscollectorpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricscollectorpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	tracecollectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

type verifierFunc func(context.Context, string) (Principal, error)

func (f verifierFunc) Verify(ctx context.Context, token string) (Principal, error) {
	return f(ctx, token)
}

func TestIngressRejectsMissingInvalidAndUnavailableCredentials(t *testing.T) {
	forwarded := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { forwarded++; w.WriteHeader(http.StatusOK) }))
	defer gateway.Close()
	verifier := verifierFunc(func(_ context.Context, token string) (Principal, error) {
		switch token {
		case strings.Repeat("v", 32):
			return Principal{AgentID: "agent-1", Scope: "otlp.write"}, nil
		case strings.Repeat("u", 32):
			return Principal{}, errors.New("Fleet unavailable")
		default:
			return Principal{}, nil
		}
	})
	handler, err := NewHandler(verifier, gateway.URL, gateway.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, authorization string
		want                int
	}{
		{"missing", "", http.StatusUnauthorized},
		{"invalid", "Bearer " + strings.Repeat("x", 32), http.StatusUnauthorized},
		{"unavailable", "Bearer " + strings.Repeat("u", 32), http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := testRequest("/v1/metrics", `{"resourceMetrics":[{"resource":{}}]}`, test.authorization)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status=%d, want %d", response.Code, test.want)
			}
		})
	}
	if forwarded != 0 {
		t.Fatalf("rejected requests forwarded %d times", forwarded)
	}
}

func TestIngressOverwritesEveryClientAgentIDBeforeForwarding(t *testing.T) {
	var forwarded []byte
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer gateway.Close()
	handler, err := NewHandler(verifierFunc(func(context.Context, string) (Principal, error) {
		return Principal{AgentID: "verified-agent", NodeID: "verified-node", Scope: "otlp.write", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}), gateway.URL, gateway.Client())
	if err != nil {
		t.Fatal(err)
	}
	body := `{"resourceMetrics":[{"resource":{"attributes":[{"key":"agent_id","value":{"stringValue":"spoofed"}},{"key":"node_id","value":{"stringValue":"spoofed-node"}},{"key":"host.name","value":{"stringValue":"host"}}]},"scopeMetrics":[{"metrics":[{"name":"m","gauge":{"dataPoints":[{"attributes":[{"key":"agent_id","value":{"stringValue":"spoofed-point"}},{"key":"node_id","value":{"stringValue":"spoofed-point-node"}}]}]}}]}]}]}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, testRequest("/v1/metrics", body, "Bearer "+strings.Repeat("v", 32)))
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d, body=%s", response.Code, response.Body.String())
	}
	if strings.Contains(string(forwarded), "spoofed") {
		t.Fatalf("client identity survived: %s", forwarded)
	}
	var payload map[string]any
	if err := json.Unmarshal(forwarded, &payload); err != nil {
		t.Fatal(err)
	}
	resources := payload["resourceMetrics"].([]any)
	attrs := resources[0].(map[string]any)["resource"].(map[string]any)["attributes"].([]any)
	if len(attrs) != 3 {
		t.Fatalf("resource attributes=%v", attrs)
	}
	if attrs[1].(map[string]any)["value"].(map[string]any)["stringValue"] != "verified-agent" {
		t.Fatalf("verified agent_id absent: %v", attrs)
	}
	if attrs[2].(map[string]any)["key"] != "node_id" || attrs[2].(map[string]any)["value"].(map[string]any)["stringValue"] != "verified-node" {
		t.Fatalf("verified node_id absent: %v", attrs)
	}

	// Empty NodeID still scrubs spoofed node_id without attaching empty node_id attribute.
	emptyNodeHandler, err := NewHandler(verifierFunc(func(context.Context, string) (Principal, error) {
		return Principal{AgentID: "verified-agent", Scope: "otlp.write"}, nil
	}), gateway.URL, gateway.Client())
	if err != nil {
		t.Fatal(err)
	}
	resp2 := httptest.NewRecorder()
	emptyNodeHandler.ServeHTTP(resp2, testRequest("/v1/metrics", body, "Bearer "+strings.Repeat("v", 32)))
	if resp2.Code != http.StatusOK || strings.Contains(string(forwarded), "spoofed") || strings.Contains(string(forwarded), `"node_id"`) {
		t.Fatalf("empty node_id leaked or attached: code=%d body=%s", resp2.Code, forwarded)
	}
}

func TestIngressSupportsProtobufAndGzipAcrossAllSignals(t *testing.T) {
	var forwardedBody []byte
	var forwardedCT string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwardedCT = r.Header.Get("Content-Type")
		forwardedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", contentTypeProto)
		w.WriteHeader(http.StatusOK)
	}))
	defer gateway.Close()

	handler, err := NewHandler(verifierFunc(func(context.Context, string) (Principal, error) {
		return Principal{AgentID: "verified-agent", NodeID: "verified-node", Scope: "otlp.write"}, nil
	}), gateway.URL, gateway.Client())
	if err != nil {
		t.Fatal(err)
	}
	token := "Bearer " + strings.Repeat("v", 32)

	t.Run("logs_protobuf_gzip", func(t *testing.T) {
		raw, err := proto.Marshal(&logscollectorpb.ExportLogsServiceRequest{
			ResourceLogs: []*logspb.ResourceLogs{{
				Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
					strKV("agent_id", "spoofed-res"),
					strKV("node_id", "spoofed-res-node"),
					strKV("host.name", "edge-01"),
				}},
				ScopeLogs: []*logspb.ScopeLogs{{
					Scope: &commonpb.InstrumentationScope{Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-scope"), strKV("node_id", "spoofed-scope-node")}},
					LogRecords: []*logspb.LogRecord{{
						Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-log"), strKV("node_id", "spoofed-log-node"), strKV("level", "error")},
					}},
				}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := testProtoRequest(t, "/v1/logs", raw, true, token)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
		}
		if forwardedCT != contentTypeProto {
			t.Fatalf("forwarded Content-Type=%q, want %q", forwardedCT, contentTypeProto)
		}
		var got logscollectorpb.ExportLogsServiceRequest
		if err := proto.Unmarshal(forwardedBody, &got); err != nil {
			t.Fatal(err)
		}
		assertAttrValue(t, got.ResourceLogs[0].Resource.Attributes, "agent_id", "verified-agent")
		assertAttrValue(t, got.ResourceLogs[0].Resource.Attributes, "node_id", "verified-node")
		assertNoAttr(t, got.ResourceLogs[0].ScopeLogs[0].Scope.Attributes, "agent_id")
		assertNoAttr(t, got.ResourceLogs[0].ScopeLogs[0].Scope.Attributes, "node_id")
		assertNoAttr(t, got.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes, "agent_id")
		assertNoAttr(t, got.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes, "node_id")
		assertAttrValue(t, got.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes, "level", "error")
	})

	t.Run("traces_protobuf", func(t *testing.T) {
		raw, err := proto.Marshal(&tracecollectorpb.ExportTraceServiceRequest{
			ResourceSpans: []*tracepb.ResourceSpans{{
				Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-res"), strKV("node_id", "spoofed-res-node")}},
				ScopeSpans: []*tracepb.ScopeSpans{{
					Scope: &commonpb.InstrumentationScope{Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-scope"), strKV("node_id", "spoofed-scope-node")}},
					Spans: []*tracepb.Span{{
						Name:       "order",
						Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-span"), strKV("node_id", "spoofed-span-node"), strKV("http.method", "GET")},
						Events:     []*tracepb.Span_Event{{Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-ev"), strKV("node_id", "spoofed-ev-node")}}},
						Links:      []*tracepb.Span_Link{{Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-link"), strKV("node_id", "spoofed-link-node")}}},
					}},
				}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := testProtoRequest(t, "/v1/traces", raw, false, token)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
		}
		var got tracecollectorpb.ExportTraceServiceRequest
		if err := proto.Unmarshal(forwardedBody, &got); err != nil {
			t.Fatal(err)
		}
		assertAttrValue(t, got.ResourceSpans[0].Resource.Attributes, "agent_id", "verified-agent")
		assertAttrValue(t, got.ResourceSpans[0].Resource.Attributes, "node_id", "verified-node")
		sp := got.ResourceSpans[0].ScopeSpans[0].Spans[0]
		assertNoAttr(t, sp.Attributes, "agent_id")
		assertNoAttr(t, sp.Attributes, "node_id")
		assertNoAttr(t, sp.Events[0].Attributes, "agent_id")
		assertNoAttr(t, sp.Events[0].Attributes, "node_id")
		assertNoAttr(t, sp.Links[0].Attributes, "agent_id")
		assertNoAttr(t, sp.Links[0].Attributes, "node_id")
	})

	t.Run("metrics_protobuf_gzip", func(t *testing.T) {
		raw, err := proto.Marshal(&metricscollectorpb.ExportMetricsServiceRequest{
			ResourceMetrics: []*metricspb.ResourceMetrics{{
				Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{strKV("node_id", "spoofed-res-node")}},
				ScopeMetrics: []*metricspb.ScopeMetrics{{
					Metrics: []*metricspb.Metric{{
						Name: "m",
						Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
							DataPoints: []*metricspb.NumberDataPoint{{
								Attributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-dp"), strKV("node_id", "spoofed-dp-node")},
								Exemplars:  []*metricspb.Exemplar{{FilteredAttributes: []*commonpb.KeyValue{strKV("agent_id", "spoofed-ex"), strKV("node_id", "spoofed-ex-node")}}},
							}},
						}},
					}},
				}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := testProtoRequest(t, "/v1/metrics", raw, true, token)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
		}
		var got metricscollectorpb.ExportMetricsServiceRequest
		if err := proto.Unmarshal(forwardedBody, &got); err != nil {
			t.Fatal(err)
		}
		assertAttrValue(t, got.ResourceMetrics[0].Resource.Attributes, "agent_id", "verified-agent")
		assertAttrValue(t, got.ResourceMetrics[0].Resource.Attributes, "node_id", "verified-node")
		dp := got.ResourceMetrics[0].ScopeMetrics[0].Metrics[0].GetGauge().DataPoints[0]
		assertNoAttr(t, dp.Attributes, "agent_id")
		assertNoAttr(t, dp.Attributes, "node_id")
		assertNoAttr(t, dp.Exemplars[0].FilteredAttributes, "agent_id")
		assertNoAttr(t, dp.Exemplars[0].FilteredAttributes, "node_id")
	})
}

func TestIngressRejectsGzipBombUnsupportedEncodingAndMalformedProto(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("invalid request must not be forwarded")
	}))
	defer gateway.Close()

	handler, err := NewHandler(verifierFunc(func(context.Context, string) (Principal, error) {
		return Principal{AgentID: "agent-1", Scope: "otlp.write"}, nil
	}), gateway.URL, gateway.Client())
	if err != nil {
		t.Fatal(err)
	}
	token := "Bearer " + strings.Repeat("v", 32)

	t.Run("gzip_bomb", func(t *testing.T) {
		oversized := bytes.Repeat([]byte("A"), maxOTLPBodyBytes+1024)
		req := testProtoRequest(t, "/v1/logs", oversized, true, token)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("gzip bomb status=%d, want 413", resp.Code)
		}
	})

	t.Run("unsupported_encoding", func(t *testing.T) {
		req := testProtoRequest(t, "/v1/logs", []byte("abc"), false, token)
		req.Header.Set("Content-Encoding", "br")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("unsupported encoding status=%d, want 415", resp.Code)
		}
	})

	t.Run("malformed_gzip", func(t *testing.T) {
		req := testProtoRequest(t, "/v1/logs", []byte("not-gzip"), false, token)
		req.Header.Set("Content-Encoding", "gzip")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("malformed gzip status=%d, want 400", resp.Code)
		}
	})

	t.Run("empty_protobuf_resources", func(t *testing.T) {
		raw, _ := proto.Marshal(&logscollectorpb.ExportLogsServiceRequest{})
		req := testProtoRequest(t, "/v1/logs", raw, false, token)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("empty proto resources status=%d, want 400", resp.Code)
		}
	})
}

func TestIngressRequiresTLSAndRejectsWrongScopeExpiryAndMalformedJSON(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Fatal("invalid request was forwarded") }))
	defer gateway.Close()
	principal := Principal{AgentID: "agent-1", Scope: "otlp.write"}
	handler, err := NewHandler(verifierFunc(func(context.Context, string) (Principal, error) { return principal, nil }), gateway.URL, gateway.Client())
	if err != nil {
		t.Fatal(err)
	}
	token := "Bearer " + strings.Repeat("v", 32)
	request := testRequest("/v1/metrics", `{"resourceMetrics":[]}`, token)
	request.TLS = nil
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUpgradeRequired {
		t.Fatalf("plaintext status=%d", response.Code)
	}
	principal.Scope = "opamp.connect"
	request = testRequest("/v1/metrics", `{"resourceMetrics":[]}`, token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("wrong scope status=%d", response.Code)
	}
	principal.Scope, principal.ExpiresAt = "otlp.write", time.Now().Add(-time.Second)
	request = testRequest("/v1/metrics", `{"resourceMetrics":[]}`, token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expired status=%d", response.Code)
	}
	principal.ExpiresAt = time.Time{}
	request = testRequest("/v1/metrics", `{"resourceMetrics":`, token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("malformed status=%d", response.Code)
	}
}

func testRequest(path, body, authorization string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "https://gateway.example.test"+path, strings.NewReader(body))
	request.TLS = &tls.ConnectionState{}
	request.Header.Set("Content-Type", "application/json")
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	return request
}

func testProtoRequest(t *testing.T, path string, payload []byte, compress bool, authorization string) *http.Request {
	t.Helper()
	body := payload
	if compress {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		if _, err := gz.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		body = buf.Bytes()
	}
	req := httptest.NewRequest(http.MethodPost, "https://gateway.example.test"+path, bytes.NewReader(body))
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Content-Type", contentTypeProto)
	if compress {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

func strKV(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{
		Key:   k,
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}},
	}
}

func assertAttrValue(t *testing.T, attrs []*commonpb.KeyValue, key, want string) {
	t.Helper()
	for _, kv := range attrs {
		if kv != nil && kv.Key == key {
			if kv.Value.GetStringValue() == want {
				return
			}
			t.Fatalf("attr %q = %q, want %q", key, kv.Value.GetStringValue(), want)
		}
	}
	t.Fatalf("attr %q not found in %v", key, attrs)
}

func assertNoAttr(t *testing.T, attrs []*commonpb.KeyValue, key string) {
	t.Helper()
	for _, kv := range attrs {
		if kv != nil && kv.Key == key {
			t.Fatalf("unexpected attr %q survived: %v", key, kv)
		}
	}
}
