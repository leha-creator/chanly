-- +goose Up
-- Keep the original operation and approval for audit. Only one recovery is possible.
ALTER TABLE rocketwork_operation DROP CONSTRAINT rocketwork_operation_action_check,
    ADD CONSTRAINT rocketwork_operation_action_check CHECK (action IN ('create','complete','sign_act','resume_sign_act','pay','cancel','withdrawal'));
ALTER TABLE payout_step_approval DROP CONSTRAINT payout_step_approval_action_check,
    ADD CONSTRAINT payout_step_approval_action_check CHECK (action IN ('create','complete','sign_act','resume_sign_act','pay'));

-- +goose Down
-- Refuse rollback if it would invalidate historical checkpoints.
ALTER TABLE rocketwork_operation DROP CONSTRAINT rocketwork_operation_action_check,
    ADD CONSTRAINT rocketwork_operation_action_check CHECK (action IN ('create','complete','sign_act','pay','cancel','withdrawal'));
ALTER TABLE payout_step_approval DROP CONSTRAINT payout_step_approval_action_check,
    ADD CONSTRAINT payout_step_approval_action_check CHECK (action IN ('create','complete','sign_act','pay'));
