-- Non-admin users see no devices unless they have scopes or all_devices is
-- set. Users that existed before this change keep seeing every device.
ALTER TABLE users ADD COLUMN all_devices BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE users SET all_devices = TRUE
WHERE role <> 'admin' AND id NOT IN (SELECT user_id FROM user_scopes);
