-- Scopes limit which devices a non-admin user sees and changes. A user with
-- no scopes sees every device.
CREATE TABLE scopes (
	name VARCHAR(63) NOT NULL PRIMARY KEY,
	description VARCHAR(1000) NOT NULL,
	labels TEXT NOT NULL,
	spec TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	resource_version BIGINT NOT NULL
);

CREATE TABLE user_scopes (
	user_id VARCHAR(32) NOT NULL,
	scope VARCHAR(63) NOT NULL,
	PRIMARY KEY (user_id, scope),
	FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
	FOREIGN KEY (scope) REFERENCES scopes (name)
);

CREATE INDEX user_scopes_scope ON user_scopes (scope);
