// hostscope.go holds the limits on what a plugin's host calls may claim.
//
// Plugins are trusted with data across projects (db_query is not scoped to
// one). What is limited here is narrower: a call made while serving a request
// in one project stays in that project, and an event or activity a plugin
// produces cannot pass for one of the core's or for another plugin's.
package plugin

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

var errOtherProject = errors.New("project_id is not the project of this request")

// requestProject is the project of the HTTP request being served, or "" when
// the call is not made for one (an event handler, a global route).
func requestProject(ctx context.Context) string {
	req, _ := ctx.Value(pluginRequestKey{}).(*HTTPRequest)
	if req == nil {
		return ""
	}
	return req.ProjectID
}

// checkRequestProject refuses a project other than the request's own.
func checkRequestProject(ctx context.Context, projectID uuid.UUID) error {
	scope := requestProject(ctx)
	if scope == "" {
		return nil
	}
	if own, err := uuid.Parse(scope); err != nil || own != projectID {
		return errOtherProject
	}
	return nil
}

// checkPayloadProject applies checkRequestProject to an event payload, whose
// project_id decides which project's automations and clients receive it. The
// key is matched without regard to case because encoding/json does the same
// when the automation consumer reads it.
func checkPayloadProject(ctx context.Context, payload any) error {
	fields, ok := payload.(map[string]any)
	if !ok || requestProject(ctx) == "" {
		return nil
	}
	for key, value := range fields {
		if !strings.EqualFold(key, "project_id") {
			continue
		}
		s, _ := value.(string)
		id, err := uuid.Parse(s)
		if err != nil {
			return errOtherProject
		}
		if err := checkRequestProject(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// coreTopicRoots are the first segments of the topics the core publishes.
// services/realtime and the workers route on them, so no plugin may use one.
var coreTopicRoots = []string{
	"agent", "annotation", "auth", "automation", "comment", "doc",
	"environment", "file", "git", "iam", "member", "notification", "project",
	"project_agent", "role", "sprint", "task", "user", "view", "workflow",
}

// mayEmitTopic reports whether topic belongs to the plugin: under its full ID
// ("com.paca.example.hello.created") or its short namespace
// ("time_logging.entry_created").
func mayEmitTopic(pluginID, topic string) bool {
	root, _, _ := strings.Cut(topic, ".")
	if slices.Contains(coreTopicRoots, root) {
		return false
	}
	for _, prefix := range []string{pluginID, plugindom.KeyNamespace(pluginID)} {
		if rest, ok := strings.CutPrefix(topic, prefix+"."); ok && rest != "" {
			return true
		}
	}
	return false
}

// coreTaskActivities are the second segments of the core's "task." activity
// types, which drive automations, auto-assign and autofill.
var coreTaskActivities = []string{
	"attachment", "auto_assign", "comment", "created", "deleted", "link", "updated",
}

// mayRecordActivity reports whether the plugin may record an activity of this
// type: a topic of its own, or a task activity the core does not use
// ("task.checklist.created").
func mayRecordActivity(pluginID, activityType string) bool {
	if mayEmitTopic(pluginID, activityType) {
		return true
	}
	segments := strings.Split(activityType, ".")
	return len(segments) > 1 && segments[0] == "task" && segments[1] != "" &&
		!slices.Contains(coreTaskActivities, segments[1])
}
