package ingress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	logscollectorpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricscollectorpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	tracecollectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

func rewriteAgentIDProto(body []byte, path, agentID, nodeID string) ([]byte, error) {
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
			rm.Resource = setResourceAgentIDProto(rm.Resource, agentID, nodeID)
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
			rl.Resource = setResourceAgentIDProto(rl.Resource, agentID, nodeID)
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
			rs.Resource = setResourceAgentIDProto(rs.Resource, agentID, nodeID)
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

func setResourceAgentIDProto(res *resourcepb.Resource, agentID, nodeID string) *resourcepb.Resource {
	if res == nil {
		res = &resourcepb.Resource{}
	}
	res.Attributes = append(scrubProtoAttrs(res.Attributes), &commonpb.KeyValue{
		Key:   agentIDAttrKey,
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: agentID}},
	})
	if nodeID != "" {
		res.Attributes = append(res.Attributes, &commonpb.KeyValue{
			Key:   nodeIDAttrKey,
			Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: nodeID}},
		})
	}
	return res
}

func scrubProtoAttrs(attrs []*commonpb.KeyValue) []*commonpb.KeyValue {
	if len(attrs) == 0 {
		return attrs
	}
	kept := attrs[:0]
	for _, kv := range attrs {
		if kv != nil && kv.Key != agentIDAttrKey && kv.Key != nodeIDAttrKey {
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

func rewriteAgentID(body []byte, field, agentID, nodeID string) ([]byte, error) {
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
		attributes = append(attributes, map[string]any{"key": agentIDAttrKey, "value": map[string]any{"stringValue": agentID}})
		if nodeID != "" {
			attributes = append(attributes, map[string]any{"key": nodeIDAttrKey, "value": map[string]any{"stringValue": nodeID}})
		}
		resource["attributes"] = attributes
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
							if !ok || (entry["key"] != agentIDAttrKey && entry["key"] != nodeIDAttrKey) {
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
