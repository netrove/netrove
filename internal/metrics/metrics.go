// Package metrics renders Prometheus metrics from the database at scrape
// time. Reading the database instead of keeping counters in memory means
// the numbers survive restarts and agree across control plane replicas.
package metrics

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netrove/netrove/internal/nodes"
	"github.com/netrove/netrove/internal/store"
)

// window is the period of the *_24h metrics.
const window = 24 * time.Hour

type writer struct {
	w   io.Writer
	err error
}

func (m *writer) header(name, typ, help string) {
	m.printf("# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}

func (m *writer) sample(name string, labels map[string]string, v float64) {
	var parts []string
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%q", k, labels[k]))
	}
	l := ""
	if len(parts) > 0 {
		l = "{" + strings.Join(parts, ",") + "}"
	}
	m.printf("%s%s %s\n", name, l, strconv.FormatFloat(v, 'f', -1, 64))
}

func (m *writer) printf(format string, args ...any) {
	if m.err == nil {
		_, m.err = fmt.Fprintf(m.w, format, args...)
	}
}

// Write renders the backup metrics. Series labeled with device names are
// included only when perDevice is set, because device names are visible
// only to callers allowed to see every device.
func Write(ctx context.Context, db *store.DB, w io.Writer, now time.Time, perDevice bool) error {
	m := &writer{w: w}
	q := func(name, typ, help, query string, args []any, labels ...string) error {
		rows, err := db.QueryContext(ctx, db.Rebind(query), args...)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		defer rows.Close()
		m.header(name, typ, help)
		for rows.Next() {
			vals := make([]string, len(labels))
			dest := make([]any, len(labels)+1)
			for i := range vals {
				dest[i] = &vals[i]
			}
			var v float64
			dest[len(labels)] = &v
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			lm := map[string]string{}
			for i, l := range labels {
				lm[l] = vals[i]
			}
			m.sample(name, lm, v)
		}
		return rows.Err()
	}
	since := now.Add(-window).Unix()
	steps := []func() error{
		func() error {
			return q("netrove_devices", "gauge", "Devices by backup group and whether backups are enabled.",
				"SELECT backup_group, CASE WHEN enabled THEN 'true' ELSE 'false' END, COUNT(*) FROM devices GROUP BY backup_group, enabled",
				nil, "backup_group", "enabled")
		},
		func() error {
			return q("netrove_runs_active", "gauge", "Backups queued or running.",
				"SELECT backup_group, state, COUNT(*) FROM runs WHERE state IN ('queued', 'running') GROUP BY backup_group, state",
				nil, "backup_group", "state")
		},
		func() error {
			return q("netrove_runs_finished_24h", "gauge", "Backups finished in the last 24 hours by result and failure class.",
				"SELECT backup_group, state, failure_class, COUNT(*) FROM runs WHERE state IN ('succeeded', 'failed', 'skipped') AND finished_at >= ? GROUP BY backup_group, state, failure_class",
				[]any{since}, "backup_group", "state", "failure_class")
		},
		func() error {
			return q("netrove_run_duration_seconds_sum_24h", "gauge", "Total run time of backups finished in the last 24 hours; divide by netrove_runs_finished_24h for the mean.",
				"SELECT backup_group, SUM(finished_at - started_at) FROM runs WHERE state IN ('succeeded', 'failed') AND started_at > 0 AND finished_at >= ? GROUP BY backup_group",
				[]any{since}, "backup_group")
		},
		func() error {
			if !perDevice {
				return nil
			}
			return q("netrove_device_last_success_timestamp_seconds", "gauge", "Unix time of each device's last successful backup; alert when it gets old.",
				"SELECT device, last_success_at FROM device_state WHERE last_success_at > 0", nil, "device")
		},
		func() error {
			if !perDevice {
				return nil
			}
			return q("netrove_device_consecutive_failures", "gauge", "Failed backups in a row per device, for devices with at least one.",
				"SELECT device, consecutive_failures FROM device_state WHERE consecutive_failures > 0", nil, "device")
		},
		func() error {
			return q("netrove_devices_breaker_open", "gauge", "Devices whose circuit breaker is open.",
				"SELECT COUNT(*) FROM device_state WHERE breaker_open_until > ?", []any{now.Unix()})
		},
		func() error {
			return q("netrove_deliveries", "gauge", "Output deliveries waiting or given up, by output group and target.",
				"SELECT output_group, target, state, COUNT(*) FROM deliveries WHERE state IN ('pending', 'failed') GROUP BY output_group, target, state",
				nil, "output_group", "target", "state")
		},
		func() error {
			return q("netrove_config_versions", "gauge", "Configuration versions stored.",
				"SELECT COUNT(*) FROM config_versions", nil)
		},
		func() error {
			return q("netrove_collectors", "gauge", "Remote collectors by node pool and whether they were seen in the last minute.",
				"SELECT node_pool, online, COUNT(*) FROM (SELECT node_pool, CASE WHEN last_seen_at >= ? THEN 'true' ELSE 'false' END AS online FROM collectors) c GROUP BY node_pool, online",
				[]any{now.Add(-nodes.OnlineWithin).Unix()}, "node_pool", "online")
		},
	}
	for _, f := range steps {
		if err := f(); err != nil {
			return err
		}
	}
	return m.err
}
