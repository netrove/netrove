-- Inventory objects. Each row keeps its spec as JSON text; columns that are
-- queried or referenced are copied out of the spec. resource_version
-- increments on every change for optimistic concurrency.

CREATE TABLE credentials (
	name VARCHAR(63) NOT NULL PRIMARY KEY,
	description VARCHAR(1000) NOT NULL,
	labels TEXT NOT NULL,
	spec TEXT NOT NULL,
	-- JSON object of sealed secrets (see internal/secrets).
	secrets TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	resource_version BIGINT NOT NULL
);

CREATE TABLE access_profiles (
	name VARCHAR(63) NOT NULL PRIMARY KEY,
	description VARCHAR(1000) NOT NULL,
	labels TEXT NOT NULL,
	spec TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	resource_version BIGINT NOT NULL
);

CREATE TABLE backup_groups (
	name VARCHAR(63) NOT NULL PRIMARY KEY,
	description VARCHAR(1000) NOT NULL,
	labels TEXT NOT NULL,
	spec TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	resource_version BIGINT NOT NULL
);

CREATE TABLE output_groups (
	name VARCHAR(63) NOT NULL PRIMARY KEY,
	description VARCHAR(1000) NOT NULL,
	labels TEXT NOT NULL,
	spec TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	resource_version BIGINT NOT NULL
);

CREATE TABLE devices (
	name VARCHAR(63) NOT NULL PRIMARY KEY,
	description VARCHAR(1000) NOT NULL,
	labels TEXT NOT NULL,
	spec TEXT NOT NULL,
	address VARCHAR(255) NOT NULL,
	template VARCHAR(63) NOT NULL,
	access_profile VARCHAR(63) NOT NULL,
	backup_group VARCHAR(63) NOT NULL,
	output_group VARCHAR(63) NOT NULL,
	enabled BOOLEAN NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	resource_version BIGINT NOT NULL,
	FOREIGN KEY (access_profile) REFERENCES access_profiles (name),
	FOREIGN KEY (backup_group) REFERENCES backup_groups (name),
	FOREIGN KEY (output_group) REFERENCES output_groups (name)
);

CREATE INDEX devices_access_profile ON devices (access_profile);
CREATE INDEX devices_backup_group ON devices (backup_group);
CREATE INDEX devices_output_group ON devices (output_group);
CREATE INDEX devices_template ON devices (template);
