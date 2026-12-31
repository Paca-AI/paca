-- 000125_add_docs_delete_action.sql
-- Deleting documents and documentation folders is now its own action
-- (docs:delete); it was part of docs:write. Deleting is for project admins, so
-- the built-in Editor and Analyst roles do not get it, in existing projects as
-- in new ones.
--
-- Any other role that names docs:write was written by an administrator: each
-- of those statements gets the new action, conditions included, so the role
-- keeps what it allowed. Deny statements get it in every role, Editor and
-- Analyst too, so nothing that was denied is opened. Statements that use
-- "docs:*" or "*" already cover it. Safe to run twice.
--
-- Nothing marks Editor and Analyst as built in, so they are known by name: one
-- that was renamed gets the new action, and an administrator's own project
-- role with one of these names does not.

UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}', (
        SELECT jsonb_agg(
            CASE WHEN jsonb_typeof(s->'actions') = 'array'
                  AND (s->'actions') ? 'docs:write'
                  AND NOT (s->'actions') ? 'docs:delete'
                  AND (s->>'effect' = 'Deny' OR r.project_id IS NULL OR r.name NOT IN ('Editor', 'Analyst'))
            THEN jsonb_set(s, '{actions}', (s->'actions') || '["docs:delete"]'::jsonb)
            ELSE s END ORDER BY ord)
          FROM jsonb_array_elements(r.policy->'statements') WITH ORDINALITY AS t(s, ord)))
 WHERE jsonb_typeof(r.policy->'statements') = 'array'
   AND EXISTS (
        SELECT 1 FROM jsonb_array_elements(r.policy->'statements') AS s
         WHERE jsonb_typeof(s->'actions') = 'array' AND (s->'actions') ? 'docs:write');
