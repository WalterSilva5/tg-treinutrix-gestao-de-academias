package app

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Datas e horários no fuso local do servidor, espelhando api/src/time.js.
// Datas "AAAA-MM-DD" (sem hora) valem o dia inteiro local.

var dateOnlyRE = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)

func isDateOnly(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	return dateOnlyRE.MatchString(strings.TrimSpace(s))
}

func localDayKey(t time.Time) string {
	return t.Local().Format("2006-01-02")
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

var localLayouts = []string{
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04",
}

// parseDate devolve nil para vazio/inválido. endOfDay só afeta "AAAA-MM-DD".
func parseDate(value any, endOfDay bool) *time.Time {
	if value == nil {
		return nil
	}
	switch v := value.(type) {
	case time.Time:
		t := v
		return &t
	case float64:
		t := time.UnixMilli(int64(v))
		return &t
	case int64:
		t := time.UnixMilli(v)
		return &t
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil
		}
		if m := dateOnlyRE.FindStringSubmatch(s); m != nil {
			y, _ := strconv.Atoi(m[1])
			mo, _ := strconv.Atoi(m[2])
			d, _ := strconv.Atoi(m[3])
			if endOfDay {
				t := time.Date(y, time.Month(mo), d, 23, 59, 59, 999_000_000, time.Local)
				return &t
			}
			t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.Local)
			return &t
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return &t
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return &t
		}
		for _, layout := range localLayouts {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				return &t
			}
		}
		// Aceita data/hora em formato brasileiro/ISO sem segundos.
		for _, layout := range []string{"02/01/2006", "02/01/2006 15:04", "2006/01/02"} {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				return &t
			}
		}
	}
	return nil
}

func startOfDay(t time.Time) time.Time {
	l := t.Local()
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.Local)
}

func endOfDayTime(t time.Time) time.Time {
	l := t.Local()
	return time.Date(l.Year(), l.Month(), l.Day(), 23, 59, 59, 999_000_000, time.Local)
}

func minutesOfDay(t time.Time) int {
	l := t.Local()
	return l.Hour()*60 + l.Minute()
}

func startOfWeek(t time.Time) time.Time {
	d := startOfDay(t)
	return d.AddDate(0, 0, -int(d.Weekday()))
}

func endOfWeek(t time.Time) time.Time {
	return startOfWeek(t).AddDate(0, 0, 7).Add(-time.Millisecond)
}

// addMonths replica o setMonth do JS: preserva o dia quando possível e limita
// ao último dia do mês de destino.
func addMonths(t time.Time, months int) time.Time {
	l := t.Local()
	day := l.Day()
	first := time.Date(l.Year(), l.Month(), 1, l.Hour(), l.Minute(), l.Second(), l.Nanosecond(), time.Local)
	dest := first.AddDate(0, months, 0)
	lastDay := time.Date(dest.Year(), dest.Month()+1, 0, 0, 0, 0, 0, time.Local).Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(dest.Year(), dest.Month(), day, l.Hour(), l.Minute(), l.Second(), l.Nanosecond(), time.Local)
}

func endOfMonth(t time.Time) time.Time {
	l := t.Local()
	return time.Date(l.Year(), l.Month()+1, 0, 23, 59, 59, 999_000_000, time.Local)
}
