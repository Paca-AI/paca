// Package filedom defines the Drive-style file manager aggregate: a folder and
// file hierarchy per scope (one project, or the general workspace scope) laid
// over the shared `files` table that already backs every other upload.
package filedom

import (
	"time"

	"github.com/google/uuid"
)

// Kind tells a folder node from a file node.
type Kind string

// Node kinds.
const (
	KindFolder Kind = "folder"
	KindFile   Kind = "file"
	// KindDoc is a document of the Documentation tree. The docs editor owns
	// it: the file manager lists it and opens it but never changes it.
	KindDoc Kind = "doc"
)

// System keys mark the default folders the product manages itself.
const (
	// SystemKeyTaskRoot is the per-project "Task attachments" folder.
	SystemKeyTaskRoot = "task_attachments"
	// SystemKeyTask is the per-task subfolder inside it.
	SystemKeyTask = "task"
	// SystemKeyDocs holds the files embedded in the project's documents.
	SystemKeyDocs = "docs"
	// SystemKeyAnnotations holds page-annotation screenshots.
	SystemKeyAnnotations = "annotations"
	// SystemKeyDocumentation is the per-project "Documentation" folder, the
	// root of the documentation folders.
	SystemKeyDocumentation = "documentation"
)

// File sources: which part of the product a file came from.
const (
	SourceUpload         = "upload"
	SourceTaskAttachment = "task_attachment"
	SourceDoc            = "doc"
	SourceAnnotation     = "annotation"
)

// MaxNameLength bounds a file or folder name, in bytes.
const MaxNameLength = 255

// Sort keys for listings.
const (
	SortName     = "name"
	SortModified = "modified"
	SortSize     = "size"
)

// Type filters for listings (the chips of the file browser).
const (
	TypeDocument     = "document"
	TypeSpreadsheet  = "spreadsheet"
	TypePresentation = "presentation"
	TypePDF          = "pdf"
	TypeImage        = "image"
	TypeVideo        = "video"
	TypeAudio        = "audio"
	TypeArchive      = "archive"
)

// Scope is where a node lives: one project, or the general scope (ProjectID
// nil). Every service call is made within a scope taken from the route, and a
// node outside it is reported as not found.
type Scope struct {
	ProjectID *uuid.UUID
}

// General reports whether the scope is the workspace-wide one.
func (s Scope) General() bool { return s.ProjectID == nil }

// Contains reports whether the node belongs to the scope.
func (s Scope) Contains(n *Node) bool {
	switch {
	case s.ProjectID == nil && n.ProjectID == nil:
		return true
	case s.ProjectID == nil || n.ProjectID == nil:
		return false
	default:
		return *s.ProjectID == *n.ProjectID
	}
}

// Key is the storage-key segment of the scope.
func (s Scope) Key() string {
	if s.ProjectID == nil {
		return "general"
	}
	return s.ProjectID.String()
}

// Node is one folder or file.
type Node struct {
	ID        uuid.UUID
	ProjectID *uuid.UUID
	ParentID  *uuid.UUID
	Kind      Kind
	Name      string
	SystemKey string
	// Area is "docs" for a folder in the Documentation subtree, which the
	// documentation feature manages; empty otherwise.
	// For a file or a document it is "docs" when it sits in that subtree.
	Area string
	// Source is where a file came from (Source* constants); empty for folders.
	Source     string
	CreatedBy  *uuid.UUID
	CreatedAt  time.Time
	UpdatedAt  time.Time
	DeletedAt  *time.Time
	DeletedBy  *uuid.UUID
	OwnerName  string
	StorageKey string
	Bucket     string

	// File details (file nodes only).
	ContentType string
	Size        int64

	// ParentSystemKey is the system key of the parent folder, if it is a
	// default folder.
	ParentSystemKey string

	// Per-caller state.
	Starred    bool
	AccessedAt *time.Time
}

// IsFolder reports whether the node is a folder.
func (n *Node) IsFolder() bool { return n.Kind == KindFolder }

// Locked reports whether the node belongs to the product-managed default
// folders and so cannot be renamed or moved: the default folders themselves
// and everything inside them, except in a task's folder, whose contents are
// ordinary files and folders. A locked file can still be downloaded, starred
// and deleted (see Service.Trash).
func (n *Node) Locked() bool {
	// A file inside the Documentation subtree can still be renamed and moved:
	// only the folders (and the documents) there are managed by docs.
	// A file directly in the Documentation folder is an ordinary file; the
	// folders and documents there belong to docs.
	managedParent := n.ParentSystemKey != "" && n.ParentSystemKey != SystemKeyDocumentation && n.ParentSystemKey != SystemKeyTask
	return n.SystemKey != "" || managedParent || n.Kind == KindDoc || (n.IsFolder() && n.Area != "")
}

// DeletedForGood reports whether deleting the item removes it permanently
// instead of moving it to the trash: the files other parts of the product
// reference (document files, annotation screenshots). A restorable trash entry
// would only postpone detaching them from their owner, silently, when the
// retention period ends. A task's attachment is not one of them: the task loses
// it at once, and has it back when it is restored.
func (n *Node) DeletedForGood() bool {
	if n.IsFolder() {
		return false
	}
	switch n.Source {
	case SourceDoc, SourceAnnotation:
		return true
	}
	return false
}

// TaskFolder is the folder that holds a task's attachments.
type TaskFolder struct {
	ID uuid.UUID
	// TaskID is uuid.Nil when the task's row is gone.
	TaskID uuid.UUID
	// Live is false when the task is deleted: its files stay, nobody sees them on it.
	Live bool
}

// TaskFolders is the folders a task's attachments are sorted into.
type TaskFolders struct {
	// RootID is the task's own folder; nil while the task has none.
	RootID *uuid.UUID
	// Folders are all folders below it, by name.
	Folders []TaskSubfolder
}

// TaskSubfolder is a folder inside a task's folder.
type TaskSubfolder struct {
	ID       uuid.UUID
	ParentID uuid.UUID
	Name     string
	// FileCount counts the files directly in it.
	FileCount int
}

// LiveTask is the folder's task, or nil when there is no folder or the task is
// deleted.
func (f *TaskFolder) LiveTask() *uuid.UUID {
	if f == nil || !f.Live {
		return nil
	}
	return &f.TaskID
}

// AttachmentChange is the files that a trash took off a task or a restore put
// back on it. Task is nil when they were in no (live) task's folder.
type AttachmentChange struct {
	Task  *uuid.UUID
	Files []*Node
}

// StorageObject names an object to delete from the object store.
type StorageObject struct {
	Bucket string
	Key    string
}

// Relations is where else a file is used: the task it is attached to and the
// documents that reference it.
type Relations struct {
	Task      *TaskRef
	Documents []DocRef
}

// TaskRef names a task.
type TaskRef struct {
	ID     uuid.UUID
	Key    string // e.g. PACA-12
	Title  string
	Number int64
}

// DocRef names a document.
type DocRef struct {
	ID    uuid.UUID
	Title string
}
