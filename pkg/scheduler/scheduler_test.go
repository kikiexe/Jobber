package scheduler

import (
	"testing"
	"time"
)

func TestNextRunDuration(t *testing.T) {
	loc := time.FixedZone("WIB", 7*60*60)

	// Scenario 1: Current time is 07:00, target is 08:00 on the same day
	now1 := time.Date(2026, 10, 29, 7, 0, 0, 0, loc)
	dur1 := NextRunDuration(now1, 8, 0, loc)
	if dur1 != 1*time.Hour {
		t.Errorf("expected 1h duration, got %v", dur1)
	}

	// Scenario 2: Current time is 09:00, target is 08:00 tomorrow (in 23 hours)
	now2 := time.Date(2026, 10, 29, 9, 0, 0, 0, loc)
	dur2 := NextRunDuration(now2, 8, 0, loc)
	if dur2 != 23*time.Hour {
		t.Errorf("expected 23h duration, got %v", dur2)
	}

	// Scenario 3: Current time is exactly 08:00:00, next run should be tomorrow at 08:00 (24h)
	now3 := time.Date(2026, 10, 29, 8, 0, 0, 0, loc)
	dur3 := NextRunDuration(now3, 8, 0, loc)
	if dur3 != 24*time.Hour {
		t.Errorf("expected 24h duration, got %v", dur3)
	}
}

func TestGetTargetLocation(t *testing.T) {
	loc := GetTargetLocation()
	if loc == nil {
		t.Fatal("expected non-nil location")
	}
}
