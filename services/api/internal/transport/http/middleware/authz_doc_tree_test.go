package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

type fakeDocTrees struct {
	trees     map[uuid.UUID]*docdom.Tree
	ancestors map[uuid.UUID][]uuid.UUID
}

func (f fakeDocTrees) DocTree(_ context.Context, _, id uuid.UUID) (*docdom.Tree, error) {
	return f.trees[id], nil
}

func (f fakeDocTrees) DocFolderAncestors(_ context.Context, _, id uuid.UUID) ([]uuid.UUID, error) {
	return f.ancestors[id], nil
}

// An operation on a documentation folder is authorized on everything in it,
// where it is and where it ends up.
func TestRequireDocTree(t *testing.T) {
	project, user, other := uuid.New(), uuid.New(), uuid.New()
	secret, shared, child, open := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	doc, lockedDoc := uuid.New(), uuid.New()

	// shared/child/doc; secret and open are elsewhere at the top.
	folderTree := func(docs ...docdom.TreeDocument) *docdom.Tree {
		return &docdom.Tree{
			Folders: []docdom.TreeFolder{{ID: shared}, {ID: child, ParentID: &shared}},
			Docs:    docs,
		}
	}
	plain := docdom.TreeDocument{ID: doc, FolderID: &child}
	locked := docdom.TreeDocument{ID: lockedDoc, FolderID: &child, SourceLocked: true, LockedBy: &other}
	mine := docdom.TreeDocument{ID: lockedDoc, FolderID: &child, SourceLocked: true, LockedBy: &user}
	lockedInTrash := locked
	lockedInTrash.Trashed = true

	changeDocs := []string{"docs:write", "docs:delete"}
	allow := iam.Statement{Effect: iam.EffectAllow, Actions: changeDocs, Resources: []string{"project/" + project.String() + "/*"}}
	allowOnly := func(action string) iam.Statement {
		return iam.Statement{Effect: iam.EffectAllow, Actions: []string{action}, Resources: allow.Resources}
	}
	allowLock := iam.Statement{Effect: iam.EffectAllow, Actions: []string{"docs:lock"}, Resources: []string{"project/" + project.String() + "/*"}}
	denyUnder := func(folder uuid.UUID) iam.Statement {
		return iam.Statement{
			Effect: iam.EffectDeny, Actions: changeDocs, Resources: []string{"project/" + project.String() + "/doc/*"},
			Conditions: iam.Conditions{"In": {"doc.ancestor_folder_ids": {folder.String()}}},
		}
	}
	denyDoc := iam.Statement{Effect: iam.EffectDeny, Actions: changeDocs, Resources: []string{"project/" + project.String() + "/doc/" + doc.String()}}
	// docs:write only on documents that are in the shared folder or below it.
	onlyShared := iam.Statement{
		Effect: iam.EffectDeny, Actions: changeDocs, Resources: []string{"project/" + project.String() + "/doc/*"},
		Conditions: iam.Conditions{"NotIn": {"doc.ancestor_folder_ids": {shared.String()}}},
	}

	ancestors := map[uuid.UUID][]uuid.UUID{secret: {secret}, open: {open}}
	to := func(parent uuid.UUID) string { return `{"parent_id":"` + parent.String() + `"}` }

	cases := []struct {
		name       string
		statements []iam.Statement
		tree       *docdom.Tree
		op         DocTreeOp
		body       string
		want       int
	}{
		{"trash with nothing denied", []iam.Statement{allow}, folderTree(plain), DocTreeTrash, "", 204},
		{"trash holding a document denied by id", []iam.Statement{allow, denyDoc}, folderTree(plain), DocTreeTrash, "", 403},
		{"purge holding a document denied by folder", []iam.Statement{allow, denyUnder(child)}, folderTree(plain), DocTreePurge, "", 403},
		{"an empty denied folder", []iam.Statement{allow, denyUnder(child)}, folderTree(), DocTreeTrash, "", 403},
		{"move into a denied folder", []iam.Statement{allow, denyUnder(secret)}, folderTree(plain), DocTreeMove, to(secret), 403},
		{"move elsewhere", []iam.Statement{allow, denyUnder(secret)}, folderTree(plain), DocTreeMove, to(open), 204},
		{"move to the top stays within the subtree", []iam.Statement{allow, onlyShared}, folderTree(plain), DocTreeMove, `{"parent_id":null}`, 204},
		{"update that moves nothing", []iam.Statement{allow, denyDoc}, folderTree(plain), DocTreeMove, `{"name":"x"}`, 204},
		{"file rename", []iam.Statement{allow, denyDoc}, folderTree(plain), DocTreeFileMove, `{"name":"x"}`, 204},
		{"file move", []iam.Statement{allow, denyDoc}, folderTree(plain), DocTreeFileMove, `{"Move":true,"parent_id":null}`, 403},
		{"a second JSON value", []iam.Statement{allow}, folderTree(plain), DocTreeMove, `{} ` + to(secret), 400},
		{"restore under a trashed parent goes to the top", []iam.Statement{allow, {
			Effect: iam.EffectDeny, Actions: changeDocs, Resources: []string{"project/" + project.String() + "/doc/*"},
			Conditions: iam.Conditions{"NotIn": {"doc.ancestor_folder_ids": {open.String()}}},
		}}, &docdom.Tree{Docs: []docdom.TreeDocument{{ID: doc, FolderID: &open, Trashed: true}}, Above: []uuid.UUID{open}, ParentTrashed: true}, DocTreeRestore, "", 403},
		{"trash another's locked copy", []iam.Statement{allow}, folderTree(locked), DocTreeTrash, "", 403},
		{"purge another's locked copy in the trash", []iam.Statement{allow}, folderTree(lockedInTrash), DocTreePurge, "", 403},
		{"a locked copy already in the trash is not trashed again", []iam.Statement{allow}, folderTree(lockedInTrash), DocTreeTrash, "", 204},
		{"trash another's locked copy with docs:lock", []iam.Statement{allow, allowLock}, folderTree(locked), DocTreeTrash, "", 204},
		{"the locker purges it", []iam.Statement{allow}, folderTree(mine), DocTreePurge, "", 204},
		{"move a locked copy", []iam.Statement{allow}, folderTree(locked), DocTreeMove, to(open), 204},
		{"restore a locked copy", []iam.Statement{allow}, folderTree(lockedInTrash), DocTreeRestore, "", 204},
		{"trash with docs:write only", []iam.Statement{allowOnly("docs:write")}, folderTree(plain), DocTreeTrash, "", 403},
		{"purge with docs:write only", []iam.Statement{allowOnly("docs:write")}, folderTree(plain), DocTreePurge, "", 403},
		{"trash an empty folder with docs:write only", []iam.Statement{allowOnly("docs:write")}, folderTree(), DocTreeTrash, "", 403},
		{"trash with docs:delete only", []iam.Statement{allowOnly("docs:delete")}, folderTree(plain), DocTreeTrash, "", 204},
		{"move with docs:write only", []iam.Statement{allowOnly("docs:write")}, folderTree(plain), DocTreeMove, to(open), 204},
		{"move with docs:delete only", []iam.Statement{allowOnly("docs:delete")}, folderTree(plain), DocTreeMove, to(open), 403},
		{"restore with docs:write only", []iam.Statement{allowOnly("docs:write")}, folderTree(plain), DocTreeRestore, "", 204},
		{"not documentation", nil, nil, DocTreeTrash, "", 204},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grants := map[iam.Principal][]iam.Grant{{Type: "user", ID: user.String()}: {projectGrant(project.String(), tc.statements...)}}
			lookup := fakeDocTrees{trees: map[uuid.UUID]*docdom.Tree{shared: tc.tree}, ancestors: ancestors}
			r := chi.NewRouter()
			r.With(asCaller(user, uuid.Nil), RequireDocTree(newFakeIAM(&fakeIAMStore{grants: grants}), lookup, tc.op, "projectId", "folderId")).
				Patch("/projects/{projectId}/folders/{folderId}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
				"/projects/"+project.String()+"/folders/"+shared.String(), strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
