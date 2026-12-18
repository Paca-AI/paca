-- Who locked a managed copy (see 000089). Unlocking it, or editing its content
-- or title while it is locked, needs this account or a role with docs:lock.
-- It is the account id, not a project member id, so an agent or a service
-- account can be the locker. NULL when the document is not locked.
--
-- A lock written before this column existed has no locker. Left NULL it would
-- be gated by docs:lock alone and the tool that synced the document would be
-- locked out, so each such lock is assigned to the account of the document's
-- last editor, which is almost always that tool. documents.updated_by is a
-- project member id, so it is mapped to the member's account. A locked
-- document with no last editor stays NULL: only docs:lock can lift it.

ALTER TABLE documents ADD COLUMN IF NOT EXISTS locked_by UUID;

-- The backfill is not numbered in the change feed (000088), like the content
-- hash backfill: this keeps every locked document out of the feed, and keeps
-- documents_bump_seq from locking doc_sync_state after the rows, the reverse
-- of the order writers take, which could deadlock a write during a deploy.
-- Transaction-local: each migration file runs in its own transaction.
SELECT set_config('paca.skip_doc_seq', 'on', true);

UPDATE documents d SET locked_by = pm.account_id
FROM project_members pm
WHERE d.source_locked AND d.locked_by IS NULL AND pm.id = d.updated_by;
