-- Configuration history. Contents are stored once per distinct hash,
-- zstd-compressed, and versions point at them. A device keeps its history
-- after it is deleted, so there is no foreign key to devices.

CREATE TABLE config_blobs (
	hash VARCHAR(64) NOT NULL PRIMARY KEY,
	size BIGINT NOT NULL,
	content LONGBLOB NOT NULL,
	created_at BIGINT NOT NULL
);

CREATE TABLE config_versions (
	id VARCHAR(32) NOT NULL PRIMARY KEY,
	device VARCHAR(63) NOT NULL,
	-- Per-device version number, starting at 1.
	number BIGINT NOT NULL,
	blob_hash VARCHAR(64) NOT NULL,
	template VARCHAR(63) NOT NULL,
	run_id VARCHAR(32) NOT NULL,
	size BIGINT NOT NULL,
	line_count BIGINT NOT NULL,
	lines_added BIGINT NOT NULL,
	lines_removed BIGINT NOT NULL,
	created_at BIGINT NOT NULL,
	FOREIGN KEY (blob_hash) REFERENCES config_blobs (hash)
);

CREATE UNIQUE INDEX config_versions_device_number ON config_versions (device, number);
CREATE INDEX config_versions_created_at ON config_versions (created_at);
