-- +goose Up
-- Existing and new defaults start in observation mode.
ALTER TABLE scene
  ADD COLUMN default_enforcement VARCHAR(32) NOT NULL DEFAULT 'AUDIT' CHECK (default_enforcement IN ('ENFORCE', 'AUDIT'));

-- +goose Down
ALTER TABLE scene DROP COLUMN default_enforcement;
