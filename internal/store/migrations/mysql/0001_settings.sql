-- Key/value settings owned by the control plane, such as the instance ID.
CREATE TABLE settings (
	name VARCHAR(200) NOT NULL PRIMARY KEY,
	value MEDIUMTEXT NOT NULL,
	updated_at BIGINT NOT NULL
);
