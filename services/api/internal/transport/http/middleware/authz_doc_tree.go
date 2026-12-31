package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	docdom "github.com/Paca-AI/api/internal/domain/doc"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// DocTreeOp is what a request does to a documentation folder or document.
type DocTreeOp int

// The operations RequireDocTree authorizes.
const (
	// DocTreeMove is a docs API folder update; a body with a parent_id moves.
	DocTreeMove DocTreeOp = iota
	// DocTreeFileMove is a file manager node update; it moves when the body
	// sets move.
	DocTreeFileMove
	DocTreeTrash
	DocTreeRestore
	DocTreePurge
)

// DocTreeLookup reads what an operation on a documentation node reaches.
type DocTreeLookup interface {
	// DocTree is nil when id is no documentation folder or document of the project.
	DocTree(ctx context.Context, projectID, id uuid.UUID) (*docdom.Tree, error)
	// DocFolderAncestors is the folder and its parents, nearest first; empty
	// when folderID is not a documentation folder of the project.
	DocFolderAncestors(ctx context.Context, projectID, folderID uuid.UUID) ([]uuid.UUID, error)
}

// RequireDocTree authorizes an operation on the documentation folder or
// document named by the nodeParam URL parameter on everything it reaches, so a
// policy on documents cannot be sidestepped by acting on a folder above them.
// The route's action gates only check the project.
//
//   - docs:write, or docs:delete to trash or purge, on every document in the
//     node, and, for a folder, on each of its folders as a place documents are
//     in (so a Deny covers an empty one);
//   - for a move, or a restore to the top because the parent is in the trash,
//     the same again where the node ends up, as DocChange does for one document;
//   - to trash or purge a locked managed copy, what unlocking it takes: being
//     the account that locked it, or docs:lock on it. Moving stays allowed.
//
// A node that is not documentation of the project is left to the handler.
// Declare it after the route's action gate.
func RequireDocTree(a *iam.Authorizer, lookup DocTreeLookup, op DocTreeOp, projectParam, nodeParam string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			allowed, err := authorizeDocTree(r, a, lookup, op, projectParam, nodeParam)
			if proceedIfAllowed(w, r, allowed, err) {
				next.ServeHTTP(w, r)
			}
		})
	}
}

func authorizeDocTree(r *http.Request, a *iam.Authorizer, lookup DocTreeLookup, op DocTreeOp, projectParam, nodeParam string) (bool, error) {
	nodeID, err := uuid.Parse(chi.URLParam(r, nodeParam))
	if err != nil {
		return true, nil // the handler's own 400
	}
	var parent *uuid.UUID
	if op == DocTreeMove || op == DocTreeFileMove {
		var moves bool
		if parent, moves, err = requestMove(r, op); err != nil || !moves {
			return err == nil, err
		}
	}
	p, err := IAMPrincipalFrom(r)
	if err != nil {
		return false, err
	}
	pid, err := urlUUID(r, projectParam, "project")
	if err != nil {
		return false, err
	}
	if a == nil || lookup == nil {
		return false, apierr.New(apierr.CodeInternalError, "authorization not configured")
	}
	projectID := uuid.MustParse(pid)
	tree, err := lookup.DocTree(r.Context(), projectID, nodeID)
	if err != nil {
		return false, err
	}
	if tree == nil {
		return true, nil
	}

	action := iam.ActionDocsWrite
	if op == DocTreeTrash || op == DocTreePurge {
		action = iam.ActionDocsDelete
	}
	queries := docTreeQueries(pid, tree, action, tree.Above)
	switch {
	case op == DocTreeMove || op == DocTreeFileMove:
		var above []uuid.UUID
		if parent != nil {
			if above, err = lookup.DocFolderAncestors(r.Context(), projectID, *parent); err != nil {
				return false, err
			}
		}
		queries = append(queries, docTreeQueries(pid, tree, iam.ActionDocsWrite, above)...)
	case op == DocTreeRestore && tree.ParentTrashed:
		queries = append(queries, docTreeQueries(pid, atTop(tree), iam.ActionDocsWrite, nil)...)
	case op == DocTreeTrash || op == DocTreePurge:
		for _, d := range tree.Docs {
			// A copy already in the trash is not trashed again.
			if !d.SourceLocked || (op == DocTreeTrash && d.Trashed) || (d.LockedBy != nil && d.LockedBy.String() == p.ID) {
				continue
			}
			queries = append(queries, docQuery(pid, iam.ActionDocsLock, d, docFolderChain(tree, d.FolderID, tree.Above)))
		}
	}

	results, err := a.AuthorizeMany(r.Context(), p, queries)
	if err != nil {
		return false, err
	}
	for i, res := range results {
		if !res.Allowed {
			LogAuthzDeny(r.Context(), queries[i].Action, queries[i].Resource, p, res)
			return false, nil
		}
	}
	return true, nil
}

// docTreeQueries asks action on every folder of the tree, as a place documents
// are in, and on every document, with the tree sitting under above.
func docTreeQueries(projectID string, tree *docdom.Tree, action iam.Action, above []uuid.UUID) []iam.Query {
	queries := make([]iam.Query, 0, len(tree.Folders)+len(tree.Docs))
	for _, f := range tree.Folders {
		queries = append(queries, iam.Query{
			Action: string(action), Resource: "project/" + projectID + "/doc/*",
			Attrs: docFolderAttrs(&f.ID, docFolderChain(tree, &f.ID, above)),
		})
	}
	for _, d := range tree.Docs {
		queries = append(queries, docQuery(projectID, action, d, docFolderChain(tree, d.FolderID, above)))
	}
	return queries
}

func docQuery(projectID string, action iam.Action, d docdom.TreeDocument, chain []uuid.UUID) iam.Query {
	return iam.Query{
		Action: string(action), Resource: "project/" + projectID + "/doc/" + d.ID.String(),
		Attrs: docFolderAttrs(d.FolderID, chain),
	}
}

// docFolderAttrs states both folder attributes, so the authorizer reads neither
// from the database; nil ones are absent, as for a document in no folder.
func docFolderAttrs(folderID *uuid.UUID, chain []uuid.UUID) map[string][]string {
	attrs := map[string][]string{"doc.folder_id": nil, "doc.ancestor_folder_ids": nil}
	if folderID != nil {
		attrs["doc.folder_id"] = []string{folderID.String()}
	}
	for _, id := range chain {
		attrs["doc.ancestor_folder_ids"] = append(attrs["doc.ancestor_folder_ids"], id.String())
	}
	return attrs
}

// docFolderChain is folderID and its parents: those inside the tree, then
// above, which is where the tree sits (or would).
func docFolderChain(tree *docdom.Tree, folderID *uuid.UUID, above []uuid.UUID) []uuid.UUID {
	if folderID == nil {
		return nil
	}
	if len(tree.Folders) == 0 {
		return above // a document: above is its folder and that folder's parents
	}
	parents := make(map[uuid.UUID]*uuid.UUID, len(tree.Folders))
	for _, f := range tree.Folders {
		parents[f.ID] = f.ParentID
	}
	root := tree.Folders[0].ID
	chain := []uuid.UUID{*folderID}
	for id := *folderID; id != root && len(chain) <= len(tree.Folders); {
		parent := parents[id]
		if parent == nil {
			break
		}
		id = *parent
		chain = append(chain, id)
	}
	return append(chain, above...)
}

// atTop is the tree as a restore leaves it when the parent is in the trash: a
// document moves to no folder, a folder keeps its contents.
func atTop(tree *docdom.Tree) *docdom.Tree {
	if len(tree.Folders) > 0 {
		return tree
	}
	out := &docdom.Tree{Docs: make([]docdom.TreeDocument, len(tree.Docs))}
	for i, d := range tree.Docs {
		d.FolderID = nil
		out.Docs[i] = d
	}
	return out
}

// requestMove reads where a node update moves the node, the way the handler's
// struct decoding does. moves is false for an update that does not move, and
// for a body the handler refuses with its own 400; data after the body's JSON
// value is refused here, as a handler reading only the first value would act on
// a move this gate never saw.
func requestMove(r *http.Request, op DocTreeOp) (parent *uuid.UUID, moves bool, err error) {
	buf, err := peekBodyLimit(r, maxAttrPeekBody)
	if err != nil {
		return nil, false, err
	}
	var body map[string]json.RawMessage
	switch err := decodeSingleJSON(bytes.NewReader(buf), &body); {
	case errors.Is(err, errTrailingJSON):
		return nil, false, apierr.New(apierr.CodeBadRequest, err.Error())
	case err != nil:
		return nil, false, nil
	}
	if body, err = foldBodyKeys(body); err != nil {
		return nil, false, err
	}
	raw, present := body["parent_id"]
	if op == DocTreeFileMove {
		var move bool
		if m, ok := body["move"]; !ok || json.Unmarshal(m, &move) != nil || !move {
			return nil, false, nil
		}
	} else if !present {
		return nil, false, nil
	}
	if !present || string(bytes.TrimSpace(raw)) == "null" {
		return nil, true, nil
	}
	var id uuid.UUID
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil, false, nil
	}
	return &id, true, nil
}
