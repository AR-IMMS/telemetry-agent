package application

import (
	"context"
	"testing"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/identity/discovery"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

type stubAttemptRepo struct {
	attempt domain.Attempt
}

func (r stubAttemptRepo) LoadAttempt() (domain.Attempt, error)       { return r.attempt, nil }
func (r stubAttemptRepo) CreateAttempt(domain.Attempt) error         { return nil }
func (r stubAttemptRepo) CompleteAttempt(string, domain.Result) error { return nil }
func (r stubAttemptRepo) FailAttempt(string, string) error           { return nil }

type stubCredStore struct{ values map[string]string }

func (s stubCredStore) Put(k, v string) error { s.values[k] = v; return nil }
func (s stubCredStore) Get(k string) (string, error) {
	return s.values[k], nil
}
func (s stubCredStore) Delete(k string) error { delete(s.values, k); return nil }

type stubDiscoveryClient struct {
	calls int
	last  discovery.Report
}

func (c *stubDiscoveryClient) ReportDiscovery(_ context.Context, _ domain.Origin, _ string, r discovery.Report) error {
	c.calls++
	c.last = r
	return nil
}

func TestDiscoveryLoopDedupsByFingerprint(t *testing.T) {
	client := &stubDiscoveryClient{}
	report := discovery.Report{
		DockerAccess: discovery.DockerAccessAccessible,
		DetectedStacks: []discovery.DetectedStack{
			{Stack: discovery.StackHost, Supported: true, Source: discovery.SourceHostBaseline, Confidence: discovery.ConfidenceHigh},
			{Stack: discovery.StackMongoDB, Supported: true, Source: discovery.SourceDockerContainer, Confidence: discovery.ConfidenceHigh},
		},
		ScannedAt: time.Now(),
	}
	loop := DiscoveryLoop{
		Repository:  stubAttemptRepo{attempt: domain.Attempt{Status: domain.AttemptRegistered, Origin: "https://fleet.example", CredentialRef: "ref-1"}},
		Credentials: stubCredStore{values: map[string]string{"ref-1": "tok-1"}},
		Client:      client,
		Scan:        func(context.Context) discovery.Report { return report },
	}

	fp1, sent1, err := loop.ReportOnce(context.Background(), "")
	if err != nil || !sent1 || client.calls != 1 {
		t.Fatalf("first report: sent=%v calls=%d err=%v", sent1, client.calls, err)
	}

	// Same stacks, later timestamp -> must skip POST.
	report.ScannedAt = report.ScannedAt.Add(5 * time.Minute)
	fp2, sent2, err := loop.ReportOnce(context.Background(), fp1)
	if err != nil || sent2 || fp2 != fp1 || client.calls != 1 {
		t.Fatalf("duplicate report: sent=%v calls=%d err=%v", sent2, client.calls, err)
	}

	// New stack discovered -> must POST again.
	report.DetectedStacks = append(report.DetectedStacks, discovery.DetectedStack{
		Stack: discovery.StackRedis, Supported: true, Source: discovery.SourceDockerContainer, Confidence: discovery.ConfidenceHigh,
	})
	_, sent3, err := loop.ReportOnce(context.Background(), fp2)
	if err != nil || !sent3 || client.calls != 2 {
		t.Fatalf("changed report: sent=%v calls=%d err=%v", sent3, client.calls, err)
	}
}
