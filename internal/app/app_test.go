package app

import (
	"ptwatchpro/internal/model"
	"strings"
	"testing"
)

func TestAnomalyReason(t *testing.T) {
	prev := model.Snapshot{Uploaded: 1000, Downloaded: 500, Seeding: 10, SeedingSize: 100}
	if got := anomalyReason(prev, model.Snapshot{Uploaded: 100, Downloaded: 500, Seeding: 10, SeedingSize: 100}, 20); !strings.Contains(got, "上传") {
		t.Fatalf("expected upload anomaly, got %q", got)
	}
	if got := anomalyReason(prev, model.Snapshot{Uploaded: 1100, Downloaded: 520, Seeding: 11, SeedingSize: 120}, 20); got != "" {
		t.Fatalf("unexpected anomaly %q", got)
	}
	knownZero := model.Snapshot{Uploaded: 1100, Downloaded: 520, SeedingKnown: true, SeedingSizeKnown: true}
	if got := anomalyReason(prev, knownZero, 20); got != "" {
		t.Fatalf("a confirmed zero seeding count is valid, got %q", got)
	}
}
