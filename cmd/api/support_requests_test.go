package main

import (
	"testing"
	"time"

	"github.com/HalefS/lira/internal/data"
)

// The handover follows the issue, so the moment a handover is closed has to be
// the issue's own resolution, not the moment someone happened to press Save.
// An issue saved as Ok without an end time has no resolution to copy, and
// leaving the handover pending would contradict the rule, so the save time is
// the honest fallback.
func TestHandoverResolutionMoment(t *testing.T) {
	resolved := time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC)
	now := time.Date(2026, 12, 1, 19, 0, 0, 0, time.UTC)
	ptr := func(t time.Time) *time.Time { return &t }

	cases := []struct {
		name  string
		issue *data.Issue
		want  time.Time
		ok    bool
	}{
		{
			name:  "a pending issue does not touch its handovers",
			issue: &data.Issue{Status: "Pending", ResolvedAt: ptr(resolved)},
			ok:    false,
		},
		{
			name:  "an Ok issue dates the handover at its own resolution",
			issue: &data.Issue{Status: "Ok", ResolvedAt: ptr(resolved)},
			want:  resolved,
			ok:    true,
		},
		{
			name:  "an Ok issue with no end time falls back to the save",
			issue: &data.Issue{Status: "Ok"},
			want:  now,
			ok:    true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := handoverResolutionMoment(c.issue, now)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if ok && !got.Equal(c.want) {
				t.Errorf("moment = %v, want %v", got, c.want)
			}
		})
	}
}
