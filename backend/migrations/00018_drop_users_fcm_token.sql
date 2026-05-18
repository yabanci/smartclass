-- +goose Up
-- Dead column: added by 00012_fcm_token.sql; PR #11 moved FCM tokens to the
-- device_tokens table (00016_device_tokens.sql). Nothing reads or writes this
-- column any more.
ALTER TABLE users DROP COLUMN IF EXISTS fcm_token;

-- +goose Down
ALTER TABLE users ADD COLUMN IF NOT EXISTS fcm_token TEXT NOT NULL DEFAULT '';
