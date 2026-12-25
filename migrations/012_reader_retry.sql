BEGIN;
-- A local reader mismatch is recoverable. Keep due_at and generation intact.
ALTER TABLE wf.timers
  ADD COLUMN deferred_reader text,
  ADD COLUMN reader_retry_at timestamptz,
  ADD CONSTRAINT reader_retry_pair CHECK ((deferred_reader IS NULL) = (reader_retry_at IS NULL));
GRANT UPDATE(deferred_reader,reader_retry_at) ON wf.timers TO tessora_runtime;
COMMIT;
