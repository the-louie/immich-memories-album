package main

import (
	"testing"
	"time"
)

func days(n int) *int { return &n }

func TestDaysWindowsEarlierYearsOnly(t *testing.T) {
	w := Windows(Rule{Days: days(3)}, Date{2026, time.December, 1}, 2023)
	if len(w) != 3 {
		t.Fatalf("got %d windows, want 3 (2023, 2024, 2025)", len(w))
	}
	if w[0].Year != 2023 || w[2].Year != 2025 {
		t.Fatalf("years %d..%d", w[0].Year, w[2].Year)
	}
	if w[2].From != (Date{2025, time.November, 28}) || w[2].To != (Date{2025, time.December, 4}) {
		t.Fatalf("2025 window %+v", w[2])
	}
}

func TestDaysZeroIsExactDate(t *testing.T) {
	w := Windows(Rule{Days: days(0)}, Date{2026, time.March, 15}, 2025)
	if len(w) != 1 || w[0].From != w[0].To || w[0].From != (Date{2025, time.March, 15}) {
		t.Fatalf("%+v", w)
	}
}

func TestDaysAcrossNewYear(t *testing.T) {
	w := Windows(Rule{Days: days(3)}, Date{2026, time.January, 1}, 2025)
	if w[0].From != (Date{2024, time.December, 29}) || w[0].To != (Date{2025, time.January, 4}) || w[0].Year != 2025 {
		t.Fatalf("%+v", w[0])
	}
}

func TestLeapDayFallsBackTo28th(t *testing.T) {
	w := Windows(Rule{Days: days(0)}, Date{2028, time.February, 29}, 2023)
	for _, x := range w {
		want := 28
		if leap(x.Year) {
			want = 29
		}
		if x.From.M != time.February || x.From.D != want {
			t.Fatalf("year %d: %+v", x.Year, x.From)
		}
	}
}

func TestISOWeek(t *testing.T) {
	// 2026-12-01 is in ISO week 49. Week 49 of 2025 is 2025-12-01..07.
	w := Windows(Rule{ISOWeek: true}, Date{2026, time.December, 1}, 2025)
	if len(w) != 1 || w[0].From != (Date{2025, time.December, 1}) || w[0].To != (Date{2025, time.December, 7}) {
		t.Fatalf("%+v", w)
	}
}

func TestISOWeek53FallsBackTo52(t *testing.T) {
	// 2026-12-31 is in ISO week 53 of 2026. 2025 has 52 weeks; 2020 has 53.
	w := Windows(Rule{ISOWeek: true}, Date{2026, time.December, 31}, 2020)
	for _, x := range w {
		_, wk := x.From.t().ISOWeek()
		want := 52
		if weeksIn(x.Year) == 53 {
			want = 53
		}
		if wk != want || x.From.t().Weekday() != time.Monday {
			t.Fatalf("year %d: week %d from %v", x.Year, wk, x.From)
		}
	}
}

func TestISOWeekUsesISOYear(t *testing.T) {
	// 2027-01-01 is a Friday in ISO week 53 of 2026: earlier years are < 2026.
	w := Windows(Rule{ISOWeek: true}, Date{2027, time.January, 1}, 2024)
	if len(w) != 2 || w[1].Year != 2025 {
		t.Fatalf("%+v", w)
	}
}

func TestWindowContains(t *testing.T) {
	w := Window{From: Date{2025, 11, 28}, To: Date{2025, 12, 4}}
	for d, want := range map[Date]bool{
		{2025, 11, 27}: false, {2025, 11, 28}: true, {2025, 12, 4}: true, {2025, 12, 5}: false,
	} {
		if w.Contains(d) != want {
			t.Errorf("%v: got %v", d, !want)
		}
	}
}
