package filesvc

import (
	"context"

	"github.com/google/uuid"

	filedom "github.com/Paca-AI/api/internal/domain/file"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// WithTaskActivity sets where a task's activity log learns that one of its files
// was deleted or restored here. Without it nothing is recorded.
func (s *Service) WithTaskActivity(rec taskdom.ActivityRecorder) *Service {
	s.activity = rec
	return s
}

// attachedTask returns the task the file is attached to, or nil. A failed lookup
// counts as none: it must not stop the user from deleting or restoring the file.
func (s *Service) attachedTask(ctx context.Context, n *filedom.Node) *uuid.UUID {
	if s.activity == nil || n.Kind != filedom.KindFile || n.ProjectID == nil {
		return nil
	}
	task, err := s.repo.AttachedTask(ctx, *n.ProjectID, n.ID)
	if err != nil {
		return nil
	}
	return task
}

// recordAttachment adds an entry to the task's activity log (best-effort), the
// same one the task's own attachment endpoints add. It also starts "attachment
// added" automations and refreshes open clients.
func (s *Service) recordAttachment(ctx context.Context, activity taskdom.ActivityType, task *uuid.UUID, actor uuid.UUID, n *filedom.Node) {
	if task == nil {
		return
	}
	_ = s.activity.RecordActivity(ctx, taskdom.RecordActivityInput{
		TaskID:       *task,
		ProjectID:    *n.ProjectID,
		ActorID:      &actor,
		ActivityType: activity,
		Content:      taskdom.AttachmentContent(n.Name, n.Size),
	})
}
