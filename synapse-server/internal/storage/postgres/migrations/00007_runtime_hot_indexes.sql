-- +goose Up
-- Hot-path composite and partial indexes for SSE replay, inbox timeline, and untagged file worker.
CREATE INDEX idx_agent_event_session_id ON agent_event (company_id, session_id, id);
CREATE INDEX idx_inbox_event_owner_received ON inbox_event (company_id, owner, received_at DESC);
CREATE INDEX idx_work_file_untagged ON work_file (company_id, created_at ASC) WHERE deleted = FALSE AND tag_state = '';

-- +goose Down
DROP INDEX IF EXISTS idx_work_file_untagged;
DROP INDEX IF EXISTS idx_inbox_event_owner_received;
DROP INDEX IF EXISTS idx_agent_event_session_id;
