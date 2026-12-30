-- 000124_project_access_requests.sql
-- People asking to be let into a project they cannot open. A row is a pending
-- request: it goes away when somebody adds the person to the project or
-- declines, so one person has at most one per project.
CREATE TABLE IF NOT EXISTS project_access_requests (
    project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    account_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    message    TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id, account_id)
);

-- The three notifications around a request. Whoever asks is not a member, and
-- whoever decides may not be one either, so these name the actor by account.
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS actor_account_id UUID REFERENCES accounts(id) ON DELETE SET NULL;

ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_type_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_type_check
    CHECK (type IN ('assigned', 'mentioned', 'question', 'automation',
                    'access_requested', 'access_approved', 'access_declined'));

ALTER TABLE notification_preferences DROP CONSTRAINT IF EXISTS notification_preferences_type_check;
ALTER TABLE notification_preferences
    ADD CONSTRAINT notification_preferences_type_check
    CHECK (type IN ('assigned', 'mentioned', 'question', 'automation',
                    'access_requested', 'access_approved', 'access_declined'));
