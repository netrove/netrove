-- Backup runs and per-device scheduling state.
--
-- A run is one backup attempt of one device. Runs are claimed by collectors
-- under a lease: lease_epoch increments on every claim, and a collector may
-- only renew or complete a run while it holds the current epoch, so a
-- collector that lost its lease cannot overwrite a newer attempt.

CREATE TABLE runs (
	id VARCHAR(32) NOT NULL PRIMARY KEY,
	device VARCHAR(63) NOT NULL,
	backup_group VARCHAR(63) NOT NULL,
	node_pool VARCHAR(63) NOT NULL,
	-- schedule, manual or retry
	reason VARCHAR(16) NOT NULL,
	attempt INTEGER NOT NULL,
	-- queued, running, succeeded, failed or skipped
	state VARCHAR(16) NOT NULL,
	priority INTEGER NOT NULL,
	force_save BOOLEAN NOT NULL,
	requested_by VARCHAR(255) NOT NULL,
	not_before BIGINT NOT NULL,
	queued_at BIGINT NOT NULL,
	started_at BIGINT NOT NULL,
	finished_at BIGINT NOT NULL,
	collector VARCHAR(255) NOT NULL,
	lease_epoch BIGINT NOT NULL,
	lease_expires_at BIGINT NOT NULL,
	failure_class VARCHAR(32) NOT NULL,
	message MEDIUMTEXT NOT NULL,
	credential_used VARCHAR(63) NOT NULL,
	-- The version this run created or confirmed, if it succeeded.
	version_id VARCHAR(32) NOT NULL,
	changed BOOLEAN NOT NULL,
	-- How many collector log lines are stored in run_log.
	log_lines INTEGER NOT NULL DEFAULT 0,
	-- The step a running backup is in, reported live by the collector.
	current_step VARCHAR(255) NOT NULL,
	-- JSON array of timed steps, updated live while running.
	steps MEDIUMTEXT NOT NULL
);

CREATE INDEX runs_state_not_before ON runs (state, not_before);
CREATE INDEX runs_device_queued_at ON runs (device, queued_at);
CREATE INDEX runs_queued_at ON runs (queued_at);

CREATE TABLE device_state (
	device VARCHAR(63) NOT NULL PRIMARY KEY,
	-- The schedule next_run_at was computed from; a change recomputes it.
	schedule_key VARCHAR(255) NOT NULL,
	next_run_at BIGINT NOT NULL,
	last_run_id VARCHAR(32) NOT NULL,
	last_success_at BIGINT NOT NULL,
	last_failure_at BIGINT NOT NULL,
	last_failure_class VARCHAR(32) NOT NULL,
	consecutive_failures INTEGER NOT NULL,
	breaker_open_until BIGINT NOT NULL,
	host_key MEDIUMTEXT NOT NULL,
	FOREIGN KEY (device) REFERENCES devices (name) ON DELETE CASCADE
);
