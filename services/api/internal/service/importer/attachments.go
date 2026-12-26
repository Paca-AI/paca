package importsvc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	filedom "github.com/Paca-AI/api/internal/domain/file"
	importdom "github.com/Paca-AI/api/internal/domain/importer"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/pkg/adf"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

// MaxAttachmentSize is the largest attachment an import copies: the most the
// file manager accepts.
const MaxAttachmentSize = filedom.MaxFileSize

// defaultBatchBytes is how much a batch copies before it is written, so that a batch
// of issues with large attachments still records progress regularly and a
// failure repeats little.
const defaultBatchBytes = 256 << 20

// issueFiles are an issue's copied attachments, which its description and
// comments show.
type issueFiles struct {
	files []*copiedFile
	// names counts the issue's attachments by file name, with those that
	// were not copied: a name is only unambiguous when it counts one.
	names map[string]int
	// resolved: the media ids have been asked for.
	resolved bool
}

type copiedFile struct {
	jiraID  string
	mediaID string
	name    string
	file    adf.File
}

// copyAttachments copies an issue's attachments to the task, adding them to
// the batch. An attachment Jira will not give out, or one too large, is left
// out and noted. The object of each is stored under a key derived from the
// import and the attachment, so a batch that runs again replaces what it
// stored before instead of adding to it.
func (r *run) copyAttachments(ctx context.Context, b *importdom.Batch, task *taskdom.Task, attachments []atlassian.Attachment) (*issueFiles, error) {
	out := &issueFiles{names: map[string]int{}}
	for _, a := range attachments {
		out.names[a.Filename]++
	}
	if len(attachments) == 0 {
		return out, nil
	}
	if r.s.files == nil {
		r.notes.add(importdom.NoteAttachmentsSkipped, "", len(attachments))
		return out, nil
	}
	for _, a := range attachments {
		if a.Size > MaxAttachmentSize {
			r.notes.add(importdom.NoteAttachmentTooLarge, "", 1)
			continue
		}
		fileID := uuid.NewSHA1(r.imp.ID, []byte("jira-attachment-file:"+a.ID))
		key := fmt.Sprintf("tasks/%s/%s/%s", task.ID, fileID, objectName(a.Filename))
		contentType := strings.TrimSpace(a.MimeType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		size, err := r.store(ctx, a.ID, key, contentType)
		switch {
		case atlassian.IsMissing(err):
			r.notes.add(importdom.NoteAttachmentUnavailable, "", 1)
			continue
		case errors.Is(err, errTooLarge):
			r.notes.add(importdom.NoteAttachmentTooLarge, "", 1)
			continue
		case err != nil:
			return nil, fmt.Errorf("attachment %s: %w", a.ID, err)
		}
		addedBy, err := r.attacher(ctx, a.Author)
		if err != nil {
			return nil, err
		}
		created := a.Created.Time
		if created.IsZero() {
			created = r.s.now()
		}
		att := importdom.Attachment{
			ID: uuid.NewSHA1(r.imp.ID, []byte("jira-attachment:"+a.ID)), FileID: fileID, TaskID: task.ID,
			StorageKey: key, Bucket: r.s.bucket, FileName: fileName(a.Filename), ContentType: contentType,
			Size: size, AddedBy: addedBy, CreatedAt: created,
		}
		b.Attachments = append(b.Attachments, att)
		r.copied += size
		r.progress.Attachments++
		out.files = append(out.files, &copiedFile{
			jiraID: a.ID,
			name:   a.Filename,
			file: adf.File{
				URL:  fmt.Sprintf("attachment://%s/%s/%s", r.imp.ProjectID, task.ID, att.ID),
				Name: att.FileName, ContentType: contentType,
			},
		})
	}
	return out, nil
}

var errTooLarge = errors.New("import: attachment too large")

// store copies an attachment's file to key and returns its size.
func (r *run) store(ctx context.Context, id, key, contentType string) (int64, error) {
	body, err := r.jira.AttachmentContent(ctx, id)
	if err != nil {
		return 0, err
	}
	defer func() { _ = body.Close() }()
	size, err := r.s.files.PutObjectStream(ctx, r.s.bucket, key, contentType, io.LimitReader(body, MaxAttachmentSize+1))
	if err != nil {
		return 0, err
	}
	if size > MaxAttachmentSize {
		// Jira said it was smaller.
		if derr := r.s.files.DeleteObject(context.WithoutCancel(ctx), r.s.bucket, key); derr != nil {
			r.s.log.Warn("project import: delete oversized attachment", "import_id", r.imp.ID, "key", key, "err", derr)
		}
		return 0, errTooLarge
	}
	return size, nil
}

// attacher is the user an attachment is shown as added by: its author's, else
// whoever started the import.
func (r *run) attacher(ctx context.Context, author *atlassian.User) (*uuid.UUID, error) {
	if author != nil && author.AccountID != "" {
		p, err := r.person(ctx, *author)
		if err != nil {
			return nil, err
		}
		if p.user != nil {
			return p.user, nil
		}
	}
	return r.imp.RequestedBy, nil
}

// media finds the copy of an attachment that rich text shows. Rich text names
// an attachment by its media id and usually its file name: a name only one of
// the issue's attachments has is enough, otherwise the media ids are asked
// for, once per issue.
func (r *run) media(ctx context.Context, files *issueFiles) func(adf.MediaRef) (adf.File, bool) {
	return func(ref adf.MediaRef) (adf.File, bool) {
		if r.err != nil || files == nil || len(files.files) == 0 {
			return adf.File{}, false
		}
		if f := files.byMediaID(ref.ID); f != nil {
			return f.file, true
		}
		if ref.Name != "" && files.names[ref.Name] == 1 {
			for _, f := range files.files {
				if f.name == ref.Name {
					return f.file, true
				}
			}
		}
		if ref.ID == "" || files.resolved {
			return adf.File{}, false
		}
		files.resolved = true
		for _, f := range files.files {
			id, err := r.jira.AttachmentMediaID(ctx, f.jiraID)
			if atlassian.IsMissing(err) {
				continue
			}
			if err != nil {
				r.err = err
				return adf.File{}, false
			}
			f.mediaID = id
		}
		if f := files.byMediaID(ref.ID); f != nil {
			return f.file, true
		}
		return adf.File{}, false
	}
}

func (f *issueFiles) byMediaID(id string) *copiedFile {
	if id == "" {
		return nil
	}
	for _, c := range f.files {
		if c.mediaID != "" && strings.EqualFold(c.mediaID, id) {
			return c
		}
	}
	return nil
}

// maxObjectName bounds the file name part of a storage key, in bytes.
const maxObjectName = 200

// objectName makes a file name safe as the last part of a storage key, as the
// attachment service does for uploads.
func objectName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		switch {
		case r == ' ' || r == '\t':
			return '_'
		case r < 0x20 || r == 0x7f:
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." || name == "/" {
		return "file"
	}
	return truncate(name, maxObjectName)
}

// fileName is the name a copied attachment is shown with.
func fileName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "file"
	}
	return truncate(name, filedom.MaxNameLength)
}

// truncate cuts s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
