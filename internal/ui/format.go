package ui

import (
	"fmt"
	"time"
)

// Duration renders a duration for humans: "850ms", "8.4s", "2m 05s".
func Duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	total := int(d.Round(time.Second).Seconds())
	if total < 3600 {
		return fmt.Sprintf("%dm %02ds", total/60, total%60)
	}
	return fmt.Sprintf("%dh %02dm", total/3600, total%3600/60)
}

// Bytes renders a byte count with decimal units: "512 B", "1.4 GB".
func Bytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value, exp := float64(n), 0
	for value >= unit && exp < 4 {
		value /= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", value, "kMGT"[exp-1])
}

// Rate renders a transfer rate: "38.2 MB/s". Zero elapsed gives "-".
func Rate(n int64, elapsed time.Duration) string {
	if elapsed <= 0 || n <= 0 {
		return "-"
	}
	return Bytes(int64(float64(n)/elapsed.Seconds())) + "/s"
}
