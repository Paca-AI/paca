package importsvc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

func image(mediaID, name string) string {
	return `{"type":"mediaSingle","content":[{"type":"media","attrs":{"type":"file","id":"` + mediaID + `","collection":"","alt":"` + name + `"}}]}`
}

// withFiles gives the harness's OPS project just these issues, and somewhere
// to copy their attachments to.
func (h *harness) withFiles(contents map[string]string, issues ...atlassian.Issue) *fakeFiles {
	h.opsProject()
	h.jira.issues, h.jira.gone = issues, map[string]bool{}
	h.jira.files, h.jira.mediaIDs = contents, map[string]string{}
	files := &fakeFiles{objects: map[string]string{}}
	h.svc.WithFiles(files, "bucket")
	return files
}

func (h *harness) attachment(t *testing.T, name string) importdom.Attachment {
	t.Helper()
	for _, a := range h.store.attachments {
		if a.FileName == name {
			return a
		}
	}
	t.Fatalf("%s was not attached", name)
	return importdom.Attachment{}
}

func noteCount(r importdom.Report, code importdom.NoteCode) int {
	n := 0
	for _, note := range r.Notes {
		if note.Code == code {
			n += note.Count
		}
	}
	return n
}

func TestImportJira_Attachments(t *testing.T) {
	h := newHarness()
	anaID := h.store.addUser("Ana", "ana@example.com")
	files := h.withFiles(map[string]string{"1": "a log", "2": "a picture", "4": "x"},
		issue("101", "OPS-1", "3", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Attachments = []atlassian.Attachment{
				{ID: "1", Filename: "build log.txt", MimeType: "text/plain", Size: 5, Author: &ana, Created: jiraTime("2025-01-04T10:00:00.000+0000")},
				{ID: "2", Filename: "shot.png", MimeType: "image/png", Size: 9, Author: &bo},
				{ID: "3", Filename: "gone.pdf", Size: 3},
				{ID: "4", Filename: "disk.img", Size: MaxAttachmentSize + 1},
			}
			f.Description = doc(image("m-2", "shot.png"), image("m-3", "gone.pdf"))
			f.Comment = &atlassian.CommentPage{Total: 1, Comments: []atlassian.Comment{{ID: "c1", Author: &ana, Body: doc(image("m-2", "shot.png"))}}}
		}))
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	task := h.taskByNumber(t, 1)
	log, shot := h.attachment(t, "build log.txt"), h.attachment(t, "shot.png")
	if len(h.store.attachments) != 2 {
		t.Errorf("%d attachments, want 2", len(h.store.attachments))
	}
	if want := "tasks/" + task.ID.String() + "/" + log.FileID.String() + "/build_log.txt"; log.StorageKey != want {
		t.Errorf("key = %s, want %s", log.StorageKey, want)
	}
	if got := files.objects["bucket/"+log.StorageKey]; got != "a log" {
		t.Errorf("stored %q", got)
	}
	if log.TaskID != task.ID || log.Bucket != "bucket" || log.Size != 5 || log.ContentType != "text/plain" ||
		!log.CreatedAt.Equal(jiraTime("2025-01-04T10:00:00.000+0000").Time) {
		t.Errorf("attachment = %+v", log)
	}
	if log.AddedBy == nil || *log.AddedBy != anaID {
		t.Errorf("added by %v, want Ana", log.AddedBy)
	}
	if shot.AddedBy == nil || *shot.AddedBy != h.admin {
		t.Errorf("an unmatched author's file is added by %v, want who ran the import", shot.AddedBy)
	}

	url := "attachment://" + imp.ProjectID.String() + "/" + task.ID.String() + "/" + shot.ID.String()
	if d := string(task.Description); strings.Count(d, url) != 1 || !strings.Contains(d, "gone.pdf") {
		t.Errorf("description = %s", d)
	}
	if len(h.store.comments) != 1 || !strings.Contains(string(h.store.comments[0].Content), url) {
		t.Errorf("comments = %+v", h.store.comments)
	}

	got := h.mustGet(t, imp.ID)
	if got.Progress.Attachments != 2 {
		t.Errorf("progress = %+v", got.Progress)
	}
	if noteCount(got.Report, importdom.NoteAttachmentUnavailable) != 1 || noteCount(got.Report, importdom.NoteAttachmentTooLarge) != 1 ||
		noteCount(got.Report, importdom.NoteAttachmentsSkipped) != 0 {
		t.Errorf("notes = %+v", got.Report.Notes)
	}
}

// Files that share a name are told apart by media id, also when one of them
// was not copied.
func TestImportJira_AttachmentsWithTheSameName(t *testing.T) {
	h := newHarness()
	attach := func(ids ...string) (out []atlassian.Attachment) {
		for _, id := range ids {
			out = append(out, atlassian.Attachment{ID: id, Filename: "image.png", MimeType: "image/png"})
		}
		return out
	}
	h.withFiles(map[string]string{"1": "one", "2": "two", "4": "four"},
		issue("101", "OPS-1", "3", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Attachments = attach("1", "2")
			f.Description = doc(image("M-2", "image.png"), image("m-1", "image.png"), image("m-9", "image.png"))
		}),
		issue("102", "OPS-2", "3", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Attachments = attach("3", "4") // 3 is gone
			f.Description = doc(image("m-3", "image.png"))
		}))
	h.jira.mediaIDs = map[string]string{"1": "m-1", "2": "m-2", "4": "m-4"}
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	id := func(jira string) string { return uuid.NewSHA1(imp.ID, []byte("jira-attachment:"+jira)).String() }
	d := string(h.taskByNumber(t, 1).Description)
	first, second := strings.Index(d, id("2")), strings.Index(d, id("1"))
	if first < 0 || second < first {
		t.Errorf("images are not the files their media ids name: %s", d)
	}
	if d := string(h.taskByNumber(t, 2).Description); strings.Contains(d, "attachment://") {
		t.Errorf("a missing image became another file: %s", d)
	}
	if h.jira.mediaCalls != 3 {
		t.Errorf("%d media id lookups, want one per copied file", h.jira.mediaCalls)
	}
}

func TestImportJira_AttachmentsResume(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(*harness, *fakeFiles)
	}{
		{"storage fails", func(_ *harness, f *fakeFiles) { f.failPut = 2 }},
		{"the batch is not written", func(h *harness, _ *fakeFiles) { h.store.failBatch = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness()
			files := h.withFiles(map[string]string{"1": "one", "2": "two"},
				issue("101", "OPS-1", "3", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
					f.Attachments = []atlassian.Attachment{{ID: "1", Filename: "1.txt"}, {ID: "2", Filename: "2.txt"}}
				}))
			tc.fail(h, files)
			imp := h.start(t, importdom.Options{})
			if err := h.svc.Execute(context.Background(), imp.ID); err == nil {
				t.Fatal("Execute did not fail")
			}
			if len(h.store.attachments) != 0 {
				t.Fatal("attachments were recorded for a batch that failed")
			}
			if _, err := h.svc.Retry(context.Background(), imp.ProjectID, imp.ID); err != nil {
				t.Fatalf("Retry: %v", err)
			}
			if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
				t.Fatalf("Execute again: %v", err)
			}
			if len(h.store.attachments) != 2 || len(files.objects) != 2 {
				t.Errorf("%d attachments, %d objects, want 2 of each", len(h.store.attachments), len(files.objects))
			}
			if got := h.mustGet(t, imp.ID).Progress.Attachments; got != 2 {
				t.Errorf("counted %d attachments", got)
			}
		})
	}
}

// A batch is written early once it has copied enough.
func TestImportJira_AttachmentsSplitBatches(t *testing.T) {
	h := newHarness()
	var issues []atlassian.Issue
	for _, n := range []string{"1", "2", "3"} {
		issues = append(issues, issue("10"+n, "OPS-"+n, "3", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Attachments = []atlassian.Attachment{{ID: n, Filename: n + ".txt"}}
		}))
	}
	h.withFiles(map[string]string{"1": "0123456789", "2": "0123456789", "3": "0123456789"}, issues...)
	h.svc.batchBytes = 15
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	p := h.mustGet(t, imp.ID).Progress
	if h.store.batches != 2 || len(h.store.tasks) != 3 || p.IssuesDone != 3 || p.Attachments != 3 {
		t.Errorf("%d batches, %d tasks, progress %+v", h.store.batches, len(h.store.tasks), p)
	}
}

func TestObjectName(t *testing.T) {
	for in, want := range map[string]string{
		"a b.txt": "a_b.txt", "../../etc/passwd": "passwd", `C:\tmp\x.doc`: "x.doc", "": "file", "..": "file", "a\nb": "ab", "é.png": "é.png",
	} {
		if got := objectName(in); got != want {
			t.Errorf("objectName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := objectName("x" + strings.Repeat("é", 300)); len(got) > maxObjectName || !utf8.ValidString(got) {
		t.Errorf("long name: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}
