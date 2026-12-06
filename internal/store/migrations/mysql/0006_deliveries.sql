-- Deliveries copy new configuration versions to the targets of the
-- device's output group. They form a durable queue, so a target that is
-- down catches up later, in order, even across restarts.

CREATE TABLE deliveries (
	id VARCHAR(32) NOT NULL PRIMARY KEY,
	version_id VARCHAR(32) NOT NULL,
	device VARCHAR(63) NOT NULL,
	-- The device's group at the time of the version, for git layouts.
	device_group VARCHAR(63) NOT NULL,
	version_number BIGINT NOT NULL,
	output_group VARCHAR(63) NOT NULL,
	target VARCHAR(63) NOT NULL,
	-- pending, delivered, superseded or failed
	state VARCHAR(16) NOT NULL,
	attempts INTEGER NOT NULL,
	next_attempt_at BIGINT NOT NULL,
	last_error MEDIUMTEXT NOT NULL,
	created_at BIGINT NOT NULL,
	delivered_at BIGINT NOT NULL
);

CREATE INDEX deliveries_state_next ON deliveries (state, next_attempt_at);
CREATE INDEX deliveries_device_target ON deliveries (device, output_group, target);
CREATE INDEX deliveries_version ON deliveries (version_id);
