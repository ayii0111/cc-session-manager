package session

import (
	"fmt"
	"time"
)

// RelativeTime formats an ISO timestamp relative to now ("3 min ago").
func RelativeTime(iso string, now time.Time) string {
	if iso == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return ""
	}
	totalSec := int(now.Sub(t) / time.Second)
	totalMin := totalSec / 60
	totalHr := totalMin / 60
	totalDay := totalHr / 24
	totalWk := totalDay / 7
	totalMo := totalDay / 30
	totalYr := totalDay / 365

	plural := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return fmt.Sprintf(many, n)
	}
	switch {
	case totalSec < 10:
		return "just now"
	case totalSec < 60:
		return fmt.Sprintf("%d sec ago", totalSec)
	case totalMin < 60:
		return fmt.Sprintf("%d min ago", totalMin)
	case totalHr < 24:
		if rem := totalMin - totalHr*60; rem > 0 {
			return fmt.Sprintf("%d hr %d min ago", totalHr, rem)
		}
		return fmt.Sprintf("%d hr ago", totalHr)
	case totalDay < 14:
		return plural(totalDay, "1 day ago", "%d days ago")
	case totalDay < 30:
		return plural(totalWk, "1 wk ago", "%d wks ago")
	case totalMo < 12:
		return plural(totalMo, "1 mo ago", "%d mo ago")
	}
	return plural(totalYr, "1 yr ago", "%d yrs ago")
}

func FileSize(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	kb := float64(bytes) / 1024
	if kb < 1024 {
		return fmt.Sprintf("%.1f KB", kb)
	}
	return fmt.Sprintf("%.1f MB", kb/1024)
}
