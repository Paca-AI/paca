-- 000115_global_chat_permission.sql
-- Chatting with a global agent outside any project was open to every signed-in
-- account. It now needs conversations:read and conversations:write on the agent
-- ("agent/<id>"). Every workspace role gets the statement the shipped USER role
-- has (bootstrap/defaultroles/policies/user.json), so everyone holding one keeps
-- access.
--
-- Left alone:
--   * Project-role templates, as PolicyIsProjectTemplate (domain/role) defines
--     them: every resource is "project/*" or starts with "project/*/". Naming
--     "agent/*" would end that and let them be attached platform-wide, where
--     they reach every project.
--   * Roles that already allow both actions on every global agent without
--     conditions, such as SUPER_ADMIN and ADMIN. This also makes the migration
--     safe to run twice.
-- A role without statements is not a template and gets the statement. A Deny a
-- role has on these actions keeps winning over the new statement.

UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}',
           CASE WHEN jsonb_typeof(r.policy->'statements') = 'array' THEN r.policy->'statements' ELSE '[]'::jsonb END
           || '[{"sid": "ChatWithGlobalAgents", "effect": "Allow",
                 "actions": ["conversations:read", "conversations:write"],
                 "resources": ["agent", "agent/*"]}]'::jsonb),
       updated_at = NOW()
 WHERE r.project_id IS NULL
   AND jsonb_typeof(r.policy) = 'object'
   -- A policy without a statement list grants nothing, like an empty one.
   AND COALESCE(jsonb_typeof(r.policy->'statements'), 'null') IN ('array', 'null')
   -- Not a template: no statement at all, or one naming something else.
   AND (
        COALESCE(r.policy->'statements', 'null'::jsonb) IN ('null'::jsonb, '[]'::jsonb)
        OR EXISTS (
            SELECT 1
              FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.policy->'statements') = 'array'
                                             THEN r.policy->'statements' ELSE '[]'::jsonb END) AS s
             WHERE COALESCE(s->'resources', 'null'::jsonb) IN ('null'::jsonb, '[]'::jsonb)
                OR EXISTS (
                    SELECT 1
                      FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(s->'resources') = 'array'
                                                          THEN s->'resources' ELSE '[]'::jsonb END) AS res
                     WHERE res <> 'project/*' AND res NOT LIKE 'project/*/%')))
   -- At least one of the two actions is not allowed yet.
   AND EXISTS (
        SELECT 1
          FROM unnest(ARRAY['conversations:read', 'conversations:write']) AS action
         WHERE NOT EXISTS (
            SELECT 1
              FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.policy->'statements') = 'array'
                                             THEN r.policy->'statements' ELSE '[]'::jsonb END) AS s
             WHERE s->>'effect' = 'Allow'
               AND COALESCE(s->'conditions', 'null'::jsonb) IN ('null'::jsonb, '{}'::jsonb)
               AND s->'actions' ?| ARRAY['*', 'conversations:*', action]
               AND s->'resources' ?| ARRAY['*', 'agent/*']));
