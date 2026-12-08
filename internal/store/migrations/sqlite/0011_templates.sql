-- Custom device templates. Built-in templates ship inside the binary; these
-- are written through the API or UI. yaml is the document exactly as saved,
-- validated before it is stored. resource_version increments on every
-- change for optimistic concurrency.
CREATE TABLE templates (
	name VARCHAR(63) NOT NULL PRIMARY KEY,
	yaml TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	resource_version BIGINT NOT NULL
);
