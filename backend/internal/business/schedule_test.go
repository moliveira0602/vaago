package business

import "testing"

func TestValidScheduleRejectsOverlapsAndBreaksOutsideHours(t *testing.T) {
	makeDays := func() []scheduleDay {
		days := make([]scheduleDay, 7)
		for i := range days {
			days[i].DayOfWeek = i
		}
		days[1].Windows = []scheduleWindow{{Start: "09:00", End: "18:00"}}
		days[1].Breaks = []scheduleWindow{{Start: "13:00", End: "14:00"}}
		return days
	}
	if !validSchedule(makeDays()) {
		t.Fatal("expediente e pausa válidos foram rejeitados")
	}
	for _, tc := range []struct {
		name   string
		change func([]scheduleDay)
	}{
		{"overlapping hours", func(days []scheduleDay) {
			days[1].Windows = append(days[1].Windows, scheduleWindow{Start: "17:00", End: "19:00"})
		}},
		{"break outside hours", func(days []scheduleDay) { days[1].Breaks[0] = scheduleWindow{Start: "17:30", End: "18:30"} }},
		{"overlapping breaks", func(days []scheduleDay) {
			days[1].Breaks = append(days[1].Breaks, scheduleWindow{Start: "13:30", End: "14:30"})
		}},
		{"duplicate day", func(days []scheduleDay) { days[2].DayOfWeek = 1 }},
		{"malformed time", func(days []scheduleDay) { days[1].Windows[0].Start = "+9:00" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			days := makeDays()
			tc.change(days)
			if validSchedule(days) {
				t.Fatal("horário inválido foi aceite")
			}
		})
	}
}
