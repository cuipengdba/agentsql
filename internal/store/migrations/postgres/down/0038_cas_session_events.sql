LOCK TABLE cas_event_receipts, cas_subject_state, cas_login_sessions IN ACCESS EXCLUSIVE MODE;
-- A downgrade must never silently erase revocations or idempotency receipts.
-- Only an unused integration can roll back automatically.
CREATE TEMPORARY TABLE cas_session_rollback_guard (used_rows BIGINT CHECK (used_rows = 0));
INSERT INTO cas_session_rollback_guard SELECT COUNT(*) FROM cas_subject_state;
INSERT INTO cas_session_rollback_guard SELECT COUNT(*) FROM cas_event_receipts;
DROP TABLE cas_session_rollback_guard;
DROP TABLE cas_login_sessions;
DROP TABLE cas_subject_state;
DROP TABLE cas_event_receipts;
