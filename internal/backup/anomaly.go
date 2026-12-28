package backup

import (
	"fmt"
	"math"
	"slices"
)

// SizeAnomaly describes a significant backup size drop or gain relative to recent verified backups.
type SizeAnomaly struct {
	CurrentBytes     int64
	BaselineBytes    int64
	PercentChange    float64
	ThresholdPercent int
	Direction        string // "dropped" or "grew"
	Message          string
}

func formatAnomalyBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// CheckSizeAnomaly compares currentBytes against the median of positive prevSizes.
// Returns nil if thresholdPct <= 0, currentBytes <= 0, no positive baseline exists,
// or |percentChange| < thresholdPct.
func CheckSizeAnomaly(currentBytes int64, prevSizes []int64, thresholdPct int) *SizeAnomaly {
	if thresholdPct <= 0 || currentBytes <= 0 {
		return nil
	}
	valid := make([]int64, 0, len(prevSizes))
	for _, s := range prevSizes {
		if s > 0 {
			valid = append(valid, s)
		}
	}
	if len(valid) == 0 {
		return nil
	}

	slices.Sort(valid)
	mid := len(valid) / 2
	var baseline int64
	if len(valid)%2 == 1 {
		baseline = valid[mid]
	} else {
		baseline = (valid[mid-1] + valid[mid]) / 2
	}
	if baseline <= 0 {
		return nil
	}

	pctChange := (float64(currentBytes-baseline) / float64(baseline)) * 100.0
	absPct := math.Abs(pctChange)
	if absPct < float64(thresholdPct) {
		return nil
	}

	direction := "grew"
	if pctChange < 0 {
		direction = "dropped"
	}
	msg := fmt.Sprintf("Backup size %s by %.1f%% (%s vs recent baseline %s, threshold %d%%)",
		direction, absPct, formatAnomalyBytes(currentBytes), formatAnomalyBytes(baseline), thresholdPct)

	return &SizeAnomaly{
		CurrentBytes:     currentBytes,
		BaselineBytes:    baseline,
		PercentChange:    pctChange,
		ThresholdPercent: thresholdPct,
		Direction:        direction,
		Message:          msg,
	}
}
