package scheduler

import (
	"hash/fnv"
	"time"

	"github.com/netrove/netrove/internal/inventory"
)

// dailySpread is the window over which devices of a daily schedule are
// spread, so that thousands of devices do not all connect at 02:00:00.
const dailySpread = 30 * time.Minute

// offset returns a stable per-device offset in [0, window).
func offset(device string, window time.Duration) time.Duration {
	if window <= 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(device))
	secs := int64(window / time.Second)
	if secs <= 0 {
		return 0
	}
	return time.Duration(int64(h.Sum64()>>1)%secs) * time.Second
}

// scheduleKey identifies a schedule; a device's next run is recomputed
// when its group's key changes.
func scheduleKey(s inventory.Schedule) string {
	return s.Every + "|" + s.DailyAt + "|" + s.Timezone
}

// nextRun returns the first scheduled time for device strictly after t.
//
// Interval schedules run at a fixed per-device phase, so a device backed up
// every 4h always runs at the same minutes past the hour. Daily schedules
// run at dailyAt in the group's time zone plus a per-device spread.
func nextRun(s inventory.Schedule, device string, after time.Time) time.Time {
	if every := s.Interval(); every > 0 {
		off := offset(device, every)
		base := after.Add(-off).Truncate(every)
		next := base.Add(off)
		for !next.After(after) {
			next = next.Add(every)
		}
		return next.Truncate(time.Second)
	}
	at, err := time.Parse("15:04", s.DailyAt)
	if err != nil {
		at = time.Date(0, 1, 1, 2, 0, 0, 0, time.UTC)
	}
	loc := s.Location()
	local := after.In(loc)
	spread := offset(device, dailySpread)
	for day := 0; day < 3; day++ {
		d := local.AddDate(0, 0, day)
		// time.Date normalizes times that fall in a DST gap.
		cand := time.Date(d.Year(), d.Month(), d.Day(), at.Hour(), at.Minute(), 0, 0, loc).Add(spread)
		if cand.After(after) {
			return cand.UTC()
		}
	}
	return after.Add(24 * time.Hour).UTC() // unreachable
}

// backoff returns the wait before retry attempt n+1 after n failed attempts.
func backoff(p inventory.RetryPolicy, attempt int) time.Duration {
	initial, err := time.ParseDuration(p.InitialBackoff)
	if err != nil || initial <= 0 {
		initial = 30 * time.Second
	}
	maxB, err := time.ParseDuration(p.MaxBackoff)
	if err != nil || maxB < initial {
		maxB = initial
	}
	d := initial
	for i := 1; i < attempt && d < maxB; i++ {
		d *= 2
	}
	return min(d, maxB)
}
