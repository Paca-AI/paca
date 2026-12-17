-- Who locked a managed copy (see 000089). Unlocking it, or editing its content
-- or title while it is locked, needs this account or a role with docs:lock.
-- It is the account id, not a project member id, so an agent or a service
-- account can be the locker. NULL when the document is not locked, and on a
-- lock written before this column existed: nobody is its locker, so only
-- docs:lock can lift it.

ALTER TABLE documents ADD COLUMN IF NOT EXISTS locked_by UUID;
