-- 000113_admin_role_covers_user.sql
-- The built-in ADMIN role holds everything the built-in USER role allows, so an
-- ADMIN controls accounts holding USER and can create users' and global agents'
-- default role (docs/architecture/authorization.md, "Controlling an account").
-- USER allows users:read on "role", "role/*" and "sso", which ADMIN lacked
-- (bootstrap/defaultroles/policies/admin.json).

UPDATE roles
   SET policy = jsonb_set(policy, '{statements}', (
           SELECT jsonb_agg(
                      CASE WHEN s->>'sid' = 'ReadUsers'
                           THEN jsonb_set(s, '{resources}', '["user", "user/*", "role", "role/*", "sso"]'::jsonb)
                           ELSE s
                      END ORDER BY i)
             FROM jsonb_array_elements(policy->'statements') WITH ORDINALITY AS t(s, i))),
       updated_at = NOW()
 WHERE project_id IS NULL
   AND name = 'ADMIN';
