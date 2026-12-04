-- 000103_scope_analyst_deny_to_refinement.sql
-- The Analyst role's LeaveDraftsUnassigned and LeaveDraftsUnplanned Deny
-- statements matched every assigned or planned task, so a member holding
-- Analyst and Editor lost tasks:write on all of them. Analyst can only write
-- refinement tasks anyway, so limiting both Denies to the refinement category
-- changes nothing for Analyst alone and stops them overriding other roles.
--
-- Only statements still identical to the shipped ones are rewritten, so
-- edits made by admins are kept. Like every migration here this is one-way.

BEGIN;

UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}', (
        SELECT jsonb_agg(
                 CASE
                   WHEN s.stmt IN (
                        replace('{"sid":"LeaveDraftsUnassigned","effect":"Deny","actions":["tasks:write"],"resources":["project/PROJECT_ID/task/*"],"conditions":{"StringLike":{"task.assignee_id":["*"]}}}', 'PROJECT_ID', r.project_id::text)::jsonb,
                        replace('{"sid":"LeaveDraftsUnplanned","effect":"Deny","actions":["tasks:write"],"resources":["project/PROJECT_ID/task/*"],"conditions":{"StringLike":{"task.sprint_id":["*"]}}}', 'PROJECT_ID', r.project_id::text)::jsonb)
                        THEN jsonb_set(s.stmt, '{conditions,In}', '{"task.status_category":["refinement"]}'::jsonb)
                   ELSE s.stmt
                 END ORDER BY s.ord)
          FROM jsonb_array_elements(r.policy->'statements') WITH ORDINALITY AS s(stmt, ord)))
 WHERE r.name = 'Analyst'
   AND r.project_id IS NOT NULL
   AND jsonb_typeof(r.policy->'statements') = 'array';

COMMIT;
