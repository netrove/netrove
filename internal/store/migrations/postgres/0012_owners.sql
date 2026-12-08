-- Credentials and access profiles can belong to a user (owner holds the
-- user ID). Only the owner changes a personal object; admins may delete it.
-- An empty owner marks a shared object, managed by admins: every object
-- created before this change stays shared, so existing backups keep working.
ALTER TABLE credentials ADD COLUMN owner VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE access_profiles ADD COLUMN owner VARCHAR(32) NOT NULL DEFAULT '';
