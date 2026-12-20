package usecase

import (
	"testing"
	"time"
)

func TestClosedAt(t *testing.T) {
	prev := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		prev   time.Time
		closed bool
		want   time.Time
	}{
		{"開いたまま", time.Time{}, false, time.Time{}},
		{"今閉じる", time.Time{}, true, now},
		{"閉じたまま", prev, true, prev},
		{"開き直す", prev, false, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := closedAt(tc.prev, tc.closed, now); !got.Equal(tc.want) {
				t.Errorf("closedAt(%v, %v) = %v, want %v", tc.prev, tc.closed, got, tc.want)
			}
		})
	}
}
