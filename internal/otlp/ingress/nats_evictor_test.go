package ingress

import "testing"

func TestParseRevocationIDsSupportsUninstallAndRevokeEnvelopes(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantAgent string
		wantNode  string
		wantErr   bool
	}{
		{
			name:      "flat uninstalled payload",
			raw:       `{"agent_id":"a-1","node_id":"n-1","reason":"AGENT_UNINSTALLED"}`,
			wantAgent: "a-1",
			wantNode:  "n-1",
		},
		{
			name:      "envelope uninstalled payload",
			raw:       `{"event_type":"fleet.agent.uninstalled","schema_version":1,"payload":{"agent_id":"a-2","enrollment_id":"e-2","node_id":"n-2","reason":"AGENT_UNINSTALLED"}}`,
			wantAgent: "a-2",
			wantNode:  "n-2",
		},
		{
			name:    "missing both ids",
			raw:     `{"payload":{"reason":"AGENT_UNINSTALLED"}}`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			agentID, nodeID, err := ParseRevocationIDs([]byte(tc.raw))
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if agentID != tc.wantAgent || nodeID != tc.wantNode {
				t.Fatalf("got (%q,%q), want (%q,%q)", agentID, nodeID, tc.wantAgent, tc.wantNode)
			}
		})
	}
}

func TestEvictorSubjectIncludesAgentUninstalled(t *testing.T) {
	if subjectAgentUninstalled != "fleet.agent.uninstalled" {
		t.Fatalf("unexpected subjectAgentUninstalled: %q", subjectAgentUninstalled)
	}
}
