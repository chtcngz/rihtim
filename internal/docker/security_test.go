package docker

import "testing"

func TestAuditContainerSecurity(t *testing.T) {
	inspects := []ContainerInspectSummary{
		{
			ID: "c1", Name: "postgres", Project: "dm-dev", Service: "postgres", Running: true,
			User: "", Privileged: false,
			Ports: []Port{{Host: "0.0.0.0", Public: 5432, Private: 5432, Protocol: "tcp"}},
		},
		{
			ID: "c2", Name: "traefik", Project: "dm-dev", Service: "gateway", Running: true,
			User: "1000:1000", Privileged: false,
			Ports: []Port{{Host: "0.0.0.0", Public: 443, Private: 443, Protocol: "tcp"}},
		},
		{
			ID: "c3", Name: "dind", Project: "ci", Service: "dind", Running: true,
			User: "0:0", Privileged: true,
			Ports: []Port{{Host: "127.0.0.1", Public: 2375, Private: 2375, Protocol: "tcp"}},
		},
		{
			ID: "c4", Name: "stopped-root", Running: false, User: "root",
		},
	}

	findings := AuditContainerSecurity(inspects)
	// Expected:
	// c1: root (warn) + public-port 5432 (high) = 2
	// c2: non-root, gateway 443 skipped = 0
	// c3: privileged (high) + root (warn), 127.0.0.1 port ok = 2
	// c4: stopped -> skipped = 0
	if len(findings) != 4 {
		t.Fatalf("expected 4 findings, got %d: %+v", len(findings), findings)
	}
	var highCount int
	for _, f := range findings {
		if f.Severity == "high" {
			highCount++
		}
	}
	if highCount != 2 {
		t.Fatalf("expected 2 high severity findings (privileged + 5432), got %d: %+v", highCount, findings)
	}
}
