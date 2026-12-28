package backup

import (
	"strings"
	"testing"
)

func TestCheckSizeAnomaly(t *testing.T) {
	// No baseline or disabled threshold -> nil.
	if a := CheckSizeAnomaly(1000, nil, 20); a != nil {
		t.Fatalf("expected nil with no baseline, got %+v", a)
	}
	if a := CheckSizeAnomaly(1000, []int64{0, -5}, 20); a != nil {
		t.Fatalf("expected nil with non-positive baseline, got %+v", a)
	}
	if a := CheckSizeAnomaly(5000, []int64{1000}, 0); a != nil {
		t.Fatalf("expected nil when threshold=0, got %+v", a)
	}

	// Within ±20% -> nil.
	if a := CheckSizeAnomaly(1199, []int64{1000}, 20); a != nil {
		t.Fatalf("expected nil for +19.9%%, got %+v", a)
	}
	if a := CheckSizeAnomaly(801, []int64{1000}, 20); a != nil {
		t.Fatalf("expected nil for -19.9%%, got %+v", a)
	}

	// Exact ±20% triggers warning.
	grew := CheckSizeAnomaly(1200, []int64{1000}, 20)
	if grew == nil || grew.Direction != "grew" || !strings.Contains(grew.Message, "20.0%") {
		t.Fatalf("expected grew 20%% anomaly, got %+v", grew)
	}
	dropped := CheckSizeAnomaly(800, []int64{1000}, 20)
	if dropped == nil || dropped.Direction != "dropped" || !strings.Contains(dropped.Message, "20.0%") {
		t.Fatalf("expected dropped 20%% anomaly, got %+v", dropped)
	}

	// Large drop and gain.
	bigDrop := CheckSizeAnomaly(250_000, []int64{1_000_000}, 20)
	if bigDrop == nil || bigDrop.Direction != "dropped" || !strings.Contains(bigDrop.Message, "75.0%") {
		t.Fatalf("expected -75%% drop, got %+v", bigDrop)
	}
	bigGain := CheckSizeAnomaly(3_400_000, []int64{1_000_000}, 20)
	if bigGain == nil || bigGain.Direction != "grew" || !strings.Contains(bigGain.Message, "240.0%") {
		t.Fatalf("expected +240%% gain, got %+v", bigGain)
	}

	// Median resists a single huge outlier in 5 previous backups.
	prev := []int64{1000, 1010, 990, 1005, 50000} // median = 1005
	if a := CheckSizeAnomaly(1020, prev, 20); a != nil {
		t.Fatalf("expected median baseline to ignore outlier, got %+v", a)
	}
	outlierDrop := CheckSizeAnomaly(500, prev, 20)
	if outlierDrop == nil || outlierDrop.BaselineBytes != 1005 || outlierDrop.Direction != "dropped" {
		t.Fatalf("expected baseline 1005 drop, got %+v", outlierDrop)
	}
}
