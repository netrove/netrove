-- The log of each backup run: what the collector did on the device, then
-- what the control plane did with the result (versions, git commits and
-- pushes). seq orders the lines of one run.

CREATE TABLE run_log (
	run_id VARCHAR(32) NOT NULL,
	seq INTEGER NOT NULL,
	at_ms BIGINT NOT NULL,
	-- info, warn or error
	level VARCHAR(8) NOT NULL,
	-- collector, controller or output
	source VARCHAR(16) NOT NULL,
	message MEDIUMTEXT NOT NULL,
	PRIMARY KEY (run_id, seq)
);
