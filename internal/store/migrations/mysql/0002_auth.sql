-- Local users and their tokens. IDs are random hex strings generated in Go,
-- and times are Unix seconds, so the schema is identical on every database.
CREATE TABLE users (
	id VARCHAR(32) NOT NULL PRIMARY KEY,
	username VARCHAR(64) NOT NULL UNIQUE,
	password_hash VARCHAR(255) NOT NULL,
	role VARCHAR(16) NOT NULL,
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	created_at BIGINT NOT NULL,
	last_login_at BIGINT NULL
);

-- kind is "api" for long-lived API tokens and "session" for logins.
-- Only the SHA-256 of a token is stored.
CREATE TABLE tokens (
	id VARCHAR(32) NOT NULL PRIMARY KEY,
	user_id VARCHAR(32) NOT NULL,
	kind VARCHAR(16) NOT NULL,
	name VARCHAR(200) NOT NULL,
	token_hash CHAR(64) NOT NULL UNIQUE,
	prefix VARCHAR(16) NOT NULL,
	created_at BIGINT NOT NULL,
	expires_at BIGINT NULL,
	last_used_at BIGINT NULL,
	-- Table-level form: MySQL ignores inline REFERENCES clauses.
	FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE INDEX tokens_user ON tokens (user_id, kind);
