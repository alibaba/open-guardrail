-- +goose Up
ALTER TABLE policy_binding
  ADD COLUMN enforcement TEXT NOT NULL DEFAULT 'AUDIT'
  CHECK (enforcement IN ('ENFORCE', 'AUDIT'));

ALTER TABLE guardrail_run
  ADD COLUMN enforcement TEXT NOT NULL DEFAULT 'AUDIT'
  CHECK (enforcement IN ('ENFORCE', 'AUDIT'));

-- +goose Down
ALTER TABLE guardrail_run DROP COLUMN enforcement;
ALTER TABLE policy_binding DROP COLUMN enforcement;
