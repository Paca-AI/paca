-- 000112_split_task_delete_and_comment_actions.sql
-- Deleting tasks (tasks:delete) and commenting on them (tasks:comment) are now
-- their own actions; both were part of tasks:write. Every statement that names
-- tasks:write gets the two new actions, Deny statements and statements with
-- conditions included, so no existing role gains or loses access. Statements
-- that use "tasks:*" or "*" already cover them.
--
-- Seeding never rewrites the policy of a project role that already exists, so
-- the shipped templates only reach new projects. Safe to run twice. Like every
-- migration here this is one-way.

UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}', (
        SELECT jsonb_agg(
            CASE WHEN jsonb_typeof(s->'actions') = 'array' AND (s->'actions') ? 'tasks:write' THEN
                jsonb_set(s, '{actions}',
                  (s->'actions')
                  || CASE WHEN (s->'actions') ? 'tasks:delete'  THEN '[]'::jsonb ELSE '["tasks:delete"]'::jsonb END
                  || CASE WHEN (s->'actions') ? 'tasks:comment' THEN '[]'::jsonb ELSE '["tasks:comment"]'::jsonb END)
            ELSE s END ORDER BY ord)
          FROM jsonb_array_elements(r.policy->'statements') WITH ORDINALITY AS t(s, ord)))
 WHERE jsonb_typeof(r.policy->'statements') = 'array'
   AND EXISTS (
        SELECT 1 FROM jsonb_array_elements(r.policy->'statements') AS s
         WHERE jsonb_typeof(s->'actions') = 'array' AND (s->'actions') ? 'tasks:write');
