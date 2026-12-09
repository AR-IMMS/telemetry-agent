package collectorconfig

import (
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const maxLayerBytes = 1 << 20

func loadLayer(layer Layer) (map[string]any, error) {
	// Limit each source before YAML parsing so configuration input cannot consume
	// unbounded memory during rendering.
	file, err := os.Open(layer.Path)
	if err != nil {
		return nil, fmt.Errorf("open %s layer %q: %w", layer.Name, layer.Path, err)
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxLayerBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s layer %q: %w", layer.Name, layer.Path, err)
	}
	if len(content) > maxLayerBytes {
		return nil, fmt.Errorf("read %s layer %q: exceeds %d bytes", layer.Name, layer.Path, maxLayerBytes)
	}
	var document map[string]any
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, fmt.Errorf("parse %s layer %q: %w", layer.Name, layer.Path, err)
	}
	if document == nil {
		document = map[string]any{}
	}
	return document, nil
}

// Render merges, validates, substitutes, and serializes configuration layers.
func Render(input RenderInput) ([]byte, error) {
	if len(input.Layers) == 0 && len(input.InlineLayers) == 0 {
		return nil, fmt.Errorf("render configuration: no layers supplied")
	}
	merged := map[string]any{}
	for _, layer := range input.Layers {
		document, err := loadLayer(layer)
		if err != nil {
			return nil, err
		}
		merged = mergeDocument(merged, document)
	}

	for _, layer := range input.InlineLayers {
		merged = mergeDocument(merged, layer.Document)
	}

	rendered, err := RenderDocument(merged)
	if err != nil {
		return nil, err
	}
	values := renderValues(input)
	if len(values) > 0 {
		rendered = substituteValues(rendered, values)
	}

	return rendered, nil
}

// RenderDocument validates and serializes one already-merged Collector document.
// It does not merge layers or mutate the supplied document.
func RenderDocument(document map[string]any) ([]byte, error) {
	if err := ValidateDocument(document); err != nil {
		return nil, fmt.Errorf("validate rendered configuration: %w", err)
	}
	encoded, err := yaml.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode rendered configuration: %w", err)
	}
	return encoded, nil
}

func renderValues(input RenderInput) map[string]string {
	values := make(map[string]string, len(input.Values)+2)

	for key, value := range input.Values {
		values[key] = value
	}

	// Platform-derived identity is reserved: callers must not replace a
	// verified machine identity with arbitrary template values.
	if input.Platform.Hostname != "" {
		values["host.name"] = input.Platform.Hostname
	}

	if input.Platform.HostID != "" {
		values["host.id"] = input.Platform.HostID
	}

	return values
}

func substituteValues(document []byte, values map[string]string) []byte {
	// Substitution is intentionally explicit and literal; values are not interpreted
	// as YAML or shell syntax after rendering.
	result := string(document)
	for key, value := range values {
		result = strings.ReplaceAll(result, "${value:"+key+"}", value)
	}
	return []byte(result)
}
