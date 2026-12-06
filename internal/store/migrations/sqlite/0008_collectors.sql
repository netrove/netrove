-- Remote collectors and the one-time tokens that let them join.
-- Only SHA-256 hashes of tokens are stored.

CREATE TABLE join_tokens (
	id VARCHAR(32) NOT NULL PRIMARY KEY,
	token_hash CHAR(64) NOT NULL UNIQUE,
	node_pool VARCHAR(63) NOT NULL,
	created_by VARCHAR(64) NOT NULL,
	created_at BIGINT NOT NULL,
	expires_at BIGINT NOT NULL,
	-- Set when a collector used the token; it cannot be used again.
	used_at BIGINT NOT NULL,
	used_by VARCHAR(63) NOT NULL
);

CREATE TABLE collectors (
	id VARCHAR(32) NOT NULL PRIMARY KEY,
	name VARCHAR(63) NOT NULL UNIQUE,
	node_pool VARCHAR(63) NOT NULL,
	token_hash CHAR(64) NOT NULL UNIQUE,
	version VARCHAR(64) NOT NULL,
	address VARCHAR(255) NOT NULL,
	created_at BIGINT NOT NULL,
	last_seen_at BIGINT NOT NULL
);
