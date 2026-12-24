package docdom

import "github.com/google/uuid"

// Tree is what an operation on one documentation node reaches: a folder with
// everything below it (trashed contents included), or a single document. The
// route gates authorize folder operations against it.
type Tree struct {
	// Folders is the folder and its subfolders, the folder itself first; empty
	// when the node is a document.
	Folders []TreeFolder
	Docs    []TreeDocument
	// Above is the chain of folders the node sits in, nearest first.
	Above []uuid.UUID
	// ParentTrashed reports that the node's parent folder is in the trash, so a
	// restore puts the node at the top of Documentation.
	ParentTrashed bool
}

// TreeFolder is one folder of a Tree.
type TreeFolder struct {
	ID       uuid.UUID
	ParentID *uuid.UUID
}

// TreeDocument is one document of a Tree.
type TreeDocument struct {
	ID           uuid.UUID
	FolderID     *uuid.UUID
	Trashed      bool
	SourceLocked bool
	LockedBy     *uuid.UUID
}
