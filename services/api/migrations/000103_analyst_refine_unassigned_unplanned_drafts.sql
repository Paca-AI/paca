-- 000103_analyst_refine_unassigned_unplanned_drafts.sql
-- The Analyst role kept drafts unassigned and unplanned with two Deny
-- statements. A Deny beats every Allow, so a member holding Analyst and Editor
-- could not update a refinement task that has an assignee or a sprint, even
-- though Editor allows it. The restriction now lives in RefineDrafts itself:
-- Analyst may write refinement tasks that have no assignee and no sprint
-- (StringNotLike is true when the attribute is absent), and the two Denies go.
--
-- Only statements still identical to the shipped ones are touched, so edits
-- made by admins are kept. The Denies are removed only from roles whose
-- RefineDrafts is still the shipped one (and so gets the replacement guard);
-- a role with an edited RefineDrafts keeps its Denies. Like every migration here this is one-way.

BEGIN;

UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}', COALESCE((
        SELECT jsonb_agg(
                 CASE
                   WHEN s.stmt = replace('{"sid":"RefineDrafts","effect":"Allow","actions":["tasks:write"],"resources":["project/PROJECT_ID/task/*"],"conditions":{"In":{"task.status_category":["refinement"]}}}', 'PROJECT_ID', r.project_id::text)::jsonb
                        THEN jsonb_set(s.stmt, '{conditions,StringNotLike}', '{"task.assignee_id":["*"],"task.sprint_id":["*"]}'::jsonb)
                   ELSE s.stmt
                 END ORDER BY s.ord)
          FROM jsonb_array_elements(r.policy->'statements') WITH ORDINALITY AS s(stmt, ord)
         WHERE s.stmt NOT IN (
                replace('{"sid":"LeaveDraftsUnassigned","effect":"Deny","actions":["tasks:write"],"resources":["project/PROJECT_ID/task/*"],"conditions":{"StringLike":{"task.assignee_id":["*"]}}}', 'PROJECT_ID', r.project_id::text)::jsonb,
                replace('{"sid":"LeaveDraftsUnplanned","effect":"Deny","actions":["tasks:write"],"resources":["project/PROJECT_ID/task/*"],"conditions":{"StringLike":{"task.sprint_id":["*"]}}}', 'PROJECT_ID', r.project_id::text)::jsonb)
       ), '[]'::jsonb))
 WHERE r.name = 'Analyst'
   AND r.project_id IS NOT NULL
   AND jsonb_typeof(r.policy->'statements') = 'array'
   AND EXISTS (
        SELECT 1 FROM jsonb_array_elements(r.policy->'statements') AS c(stmt)
         WHERE c.stmt = replace('{"sid":"RefineDrafts","effect":"Allow","actions":["tasks:write"],"resources":["project/PROJECT_ID/task/*"],"conditions":{"In":{"task.status_category":["refinement"]}}}', 'PROJECT_ID', r.project_id::text)::jsonb);

COMMIT;
