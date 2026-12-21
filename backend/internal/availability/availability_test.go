package availability

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func hm(h, m int) time.Time {
	return time.Date(2000, 1, 1, h, m, 0, 0, time.UTC)
}

func TestComputeAvailableSlots_BreaksAndBackToBack(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatalf("LoadLocation falhou: %v", err)
	}

	target := time.Date(2026, 12, 20, 0, 0, 0, 0, loc)
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, loc)

	// Marcação existente 10:00 - 10:30 -> 10:30 deve ficar disponível (sem buffer)
	busy := []TimeWindow{
		{
			Start: time.Date(2026, 12, 20, 10, 0, 0, 0, loc),
			End:   time.Date(2026, 12, 20, 10, 30, 0, 0, loc),
		},
	}

	slots := ComputeAvailableSlots(ComputeParams{
		Date:                target,
		Location:            loc,
		Now:                 now,
		SlotIntervalMinutes: 30,
		ServiceDuration:     30 * time.Minute,
		MinAdvance:          30 * time.Minute,
		MaxAdvanceDays:      30,
		WorkingWindows:      []WorkingWindow{{StartTime: hm(9, 0), EndTime: hm(12, 0)}},
		Breaks:              []WorkingWindow{{StartTime: hm(11, 0), EndTime: hm(11, 30)}},
		BusyBookings:        busy,
		ProfessionalID:      uuid.New(),
	})

	// Esperado: 09:00, 09:30, 10:30, 11:30 (10:00 ocupado, 11:00 em pausa)
	want := []string{"09:00", "09:30", "10:30", "11:30"}
	if len(slots) != len(want) {
		t.Fatalf("esperava %d slots, obteve %d: %+v", len(want), len(slots), slots)
	}
	for i, w := range want {
		got := slots[i].StartsAt.Format("15:04")
		if got != w {
			t.Errorf("slot[%d] = %s, want %s", i, got, w)
		}
	}
}

func TestComputeAvailableSlots_MinAdvanceAndMaxDays(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Lisbon")
	now := time.Date(2026, 12, 15, 10, 15, 0, 0, loc)

	// No próprio dia, com minAdvance = 30m, 10:30 não deve aparecer (< 10:45), 11:00 deve aparecer
	slots := ComputeAvailableSlots(ComputeParams{
		Date:                now,
		Location:            loc,
		Now:                 now,
		SlotIntervalMinutes: 30,
		ServiceDuration:     30 * time.Minute,
		MinAdvance:          30 * time.Minute,
		MaxAdvanceDays:      7,
		WorkingWindows:      []WorkingWindow{{StartTime: hm(10, 0), EndTime: hm(11, 30)}},
		ProfessionalID:      uuid.New(),
	})

	if len(slots) != 1 || slots[0].StartsAt.Format("15:04") != "11:00" {
		t.Fatalf("esperava apenas 11:00, obteve: %+v", slots)
	}
}
