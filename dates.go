package main

import "time"

// Window is an inclusive range of calendar dates (time-of-day ignored),
// labelled with the year it is a memory of.
type Window struct {
	Year     int
	From, To Date
}

// Date is a calendar date with no time zone.
type Date struct {
	Y int
	M time.Month
	D int
}

func dateOf(t time.Time) Date { return Date{t.Year(), t.Month(), t.Day()} }

func (d Date) t() time.Time { return time.Date(d.Y, d.M, d.D, 0, 0, 0, 0, time.UTC) }

func (d Date) AddDays(n int) Date { return dateOf(d.t().AddDate(0, 0, n)) }

func (d Date) Before(o Date) bool { return d.t().Before(o.t()) }

func (w Window) Contains(d Date) bool { return !d.Before(w.From) && !w.To.Before(d) }

// Windows lists the date windows of one rule for every earlier year from
// oldest up to (not including) today's year. oldest is the first year to
// consider; a window is labelled with the year it belongs to.
func Windows(r Rule, today Date, oldest int) []Window {
	var out []Window
	if r.ISOWeek {
		isoYear, week := today.t().ISOWeek()
		for y := oldest; y < isoYear; y++ {
			w := week
			if w == 53 && weeksIn(y) < 53 {
				w = 52
			}
			mon := isoMonday(y, w)
			out = append(out, Window{Year: y, From: mon, To: mon.AddDays(6)})
		}
		return out
	}
	n := *r.Days
	for y := oldest; y < today.Y; y++ {
		day := today.D
		if today.M == time.February && today.D == 29 && !leap(y) {
			day = 28
		}
		c := Date{y, today.M, day}
		out = append(out, Window{Year: y, From: c.AddDays(-n), To: c.AddDays(n)})
	}
	return out
}

func leap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

// weeksIn returns 52 or 53: the number of ISO weeks in ISO year y.
func weeksIn(y int) int {
	_, w := time.Date(y, time.December, 28, 0, 0, 0, 0, time.UTC).ISOWeek()
	return w
}

// isoMonday returns the Monday of ISO week w in ISO year y.
func isoMonday(y, w int) Date {
	jan4 := time.Date(y, time.January, 4, 0, 0, 0, 0, time.UTC)
	offset := (int(jan4.Weekday()) + 6) % 7 // days since Monday
	return dateOf(jan4.AddDate(0, 0, -offset+(w-1)*7))
}
