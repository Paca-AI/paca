package e2e_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// docTreeFx is a project with an owner (project admin) and a member whose role
// may read and write the project's documents and files, plus the extra actions,
// except the documents in or under the folders its Deny names.
type docTreeFx struct {
	docUser // the owner
	member  docUser
	projID  string
	files   string
}

func newDocTreeFx(t *testing.T, name string, deniedFolders func(owner docUser) []string, extra ...string) *docTreeFx {
	t.Helper()
	owner, projID := docFeedOwner(t, name+"-owner")
	f := &docTreeFx{docUser: owner, projID: projID, files: fmt.Sprintf("%s/api/v1/projects/%s/files", owner.env.base, projID)}

	policy := []any{map[string]any{
		"effect":    "Allow",
		"actions":   append([]string{"projects:read", "docs:read", "docs:write", "files:read", "files:write"}, extra...),
		"resources": []string{"project/" + projID, "project/" + projID + "/*"},
	}}
	if denied := deniedFolders(owner); len(denied) > 0 {
		policy = append(policy, map[string]any{
			"effect": "Deny", "actions": []string{"docs:read", "docs:write", "docs:delete"},
			"resources":  []string{"project/" + projID + "/doc/*"},
			"conditions": map[string]any{"In": map[string]any{"doc.ancestor_folder_ids": denied}},
		})
	}
	status, e, _, raw := docRequest(t, owner.env, owner.client, owner.token, http.MethodPost,
		fmt.Sprintf("%s/api/v1/projects/%s/roles", owner.env.base, projID),
		map[string]any{"name": "tree-" + uuid.NewString(), "policy": map[string]any{"version": "2026-10-01", "statements": policy}}, nil)
	if status != http.StatusCreated {
		t.Fatalf("create role: %d %s", status, raw)
	}
	roleID := assertDataMap(t, e)["id"].(string)

	username := name + "-member"
	seedUser(t, owner.env, username, "doctreepass1", username)
	user, err := owner.env.userRepo.FindByUsername(owner.env.ctx, username)
	if err != nil {
		t.Fatalf("find user %q: %v", username, err)
	}
	addMemberViaAPI(t, owner.env, owner.client, owner.token, projID, user.ID.String(), roleID)
	client, token := taskMemberLogin(t, owner.env, username, "doctreepass1")
	f.member = docUser{t: t, env: owner.env, client: client, token: token, docs: owner.docs}
	return f
}

// as sends a request as u and checks the status.
func (f *docTreeFx) as(u docUser, what, method, url string, body any, want int) {
	f.t.Helper()
	status, _, _, raw := docRequest(f.t, u.env, u.client, u.token, method, url, body, nil)
	if status != want {
		f.t.Errorf("%s: %s %s = %d, want %d (%s)", what, method, url, status, want, raw)
	}
}

func moveDocFolder(parent *string) map[string]any { return map[string]any{"parent_id": parent} }

func moveFileNode(parent *string) map[string]any {
	return map[string]any{"move": true, "parent_id": parent}
}

// A Deny on the documents of a folder holds for the operations that act on a
// whole folder, from the docs API and from the file manager alike: moving,
// trashing, restoring and purging need every document in the folder.
func TestDocFolderDeny_HoldsForFolderOperations(t *testing.T) {
	t.Parallel()
	var outer, secret, sub, open, empty, classified string
	f := newDocTreeFx(t, "folder-deny", func(owner docUser) []string {
		outer = owner.createFolder("Outer", nil)
		secret = owner.createFolder("Secret", &outer)
		sub = owner.createFolder("Sub", &secret)
		open = owner.createFolder("Open", nil)
		classified = owner.createDoc("Classified", &secret, "s")
		owner.createDoc("Deeper", &sub, "d")
		owner.createDoc("Readme", &open, "r")
		return []string{secret}
	}, "docs:delete")
	empty = f.createFolder("Empty", &secret)
	docs, m := f.docs+"/folders/", f.member

	// Live folders: nothing that holds, or would receive, a denied document.
	f.as(m, "move a subfolder out of the denied folder", http.MethodPatch, docs+sub, moveDocFolder(nil), http.StatusForbidden)
	f.as(m, "move an empty subfolder out", http.MethodPatch, docs+empty, moveDocFolder(&open), http.StatusForbidden)
	f.as(m, "move the denied folder", http.MethodPatch, docs+secret, moveDocFolder(nil), http.StatusForbidden)
	f.as(m, "move a folder holding the denied one", http.MethodPatch, docs+outer, moveDocFolder(&open), http.StatusForbidden)
	f.as(m, "move a folder into the denied one", http.MethodPatch, docs+open, moveDocFolder(&secret), http.StatusForbidden)
	f.as(m, "trash the denied folder", http.MethodDelete, docs+secret, nil, http.StatusForbidden)
	f.as(m, "trash a folder holding the denied one", http.MethodDelete, docs+outer, nil, http.StatusForbidden)
	f.as(m, "move from Files", http.MethodPatch, f.files+"/nodes/"+sub, moveFileNode(&open), http.StatusForbidden)
	f.as(m, "move into the denied folder from Files", http.MethodPatch, f.files+"/nodes/"+open, moveFileNode(&secret), http.StatusForbidden)
	f.as(m, "trash from Files", http.MethodDelete, f.files+"/nodes/"+outer, nil, http.StatusForbidden)

	// The folder is in the trash: restoring and purging it need its documents
	// too.
	f.as(f.docUser, "owner trashes", http.MethodDelete, f.files+"/nodes/"+outer, nil, http.StatusNoContent)
	f.as(m, "restore", http.MethodPost, f.files+"/nodes/"+outer+"/restore", nil, http.StatusForbidden)
	f.as(m, "purge", http.MethodDelete, f.files+"/nodes/"+outer+"/permanent", nil, http.StatusForbidden)
	// A document inside a trashed folder is still in that folder.
	f.as(m, "read one denied document", http.MethodGet, f.files+"/nodes/"+classified, nil, http.StatusForbidden)
	f.as(m, "restore one denied document", http.MethodPost, f.files+"/nodes/"+classified+"/restore", nil, http.StatusForbidden)
	f.as(m, "purge one denied document", http.MethodDelete, f.files+"/nodes/"+classified+"/permanent", nil, http.StatusForbidden)
	f.as(f.docUser, "owner restores", http.MethodPost, f.files+"/nodes/"+outer+"/restore", nil, http.StatusOK)

	// Folders with no denied document stay the member's to manage.
	other := f.createFolder("Other", nil)
	f.as(m, "rename a folder holding the denied one", http.MethodPatch, docs+outer, map[string]any{"name": "Outer 2"}, http.StatusOK)
	f.as(m, "move an open folder", http.MethodPatch, docs+open, moveDocFolder(&other), http.StatusOK)
	f.as(m, "trash it from Files", http.MethodDelete, f.files+"/nodes/"+open, nil, http.StatusNoContent)
	f.as(m, "restore it", http.MethodPost, f.files+"/nodes/"+open+"/restore", nil, http.StatusOK)
	f.as(m, "trash it again", http.MethodDelete, f.files+"/nodes/"+open, nil, http.StatusNoContent)
	f.as(m, "purge it", http.MethodDelete, f.files+"/nodes/"+open+"/permanent", nil, http.StatusNoContent)
	f.as(m, "trash an open folder through docs", http.MethodDelete, docs+other, nil, http.StatusNoContent)
}

// Trashing or purging a locked managed copy, alone or with its folder, needs
// what unlocking it needs: being the account that locked it, or docs:lock.
// Moving it stays allowed.
func TestDocSourceLock_HoldsForTrashAndPurge(t *testing.T) {
	t.Parallel()
	f := newDocTreeFx(t, "lock-trash", func(docUser) []string { return nil }, "docs:delete")
	push := pushBody("Managed/Copy", "b", "from the repository", map[string]any{"repository": "github.com/x/y", "path": "docs/copy.md"})
	push["lock"] = true
	created := f.must(http.StatusCreated, http.MethodPut, "/by-path", push)
	doc, managed := created["id"].(string), created["folder_id"].(string)
	m := f.member

	f.as(m, "trash the document", http.MethodDelete, f.docs+"/"+doc, nil, http.StatusForbidden)
	f.as(m, "trash the document from Files", http.MethodDelete, f.files+"/nodes/"+doc, nil, http.StatusForbidden)
	f.as(m, "trash its folder", http.MethodDelete, f.docs+"/folders/"+managed, nil, http.StatusForbidden)
	f.as(m, "trash its folder from Files", http.MethodDelete, f.files+"/nodes/"+managed, nil, http.StatusForbidden)

	f.as(f.docUser, "owner trashes", http.MethodDelete, f.files+"/nodes/"+managed, nil, http.StatusNoContent)
	f.as(m, "purge its folder", http.MethodDelete, f.files+"/nodes/"+managed+"/permanent", nil, http.StatusForbidden)
	f.as(m, "purge the document", http.MethodDelete, f.files+"/nodes/"+doc+"/permanent", nil, http.StatusForbidden)
	f.as(m, "restoring destroys nothing", http.MethodPost, f.files+"/nodes/"+managed+"/restore", nil, http.StatusOK)

	other := f.createFolder("Other", nil)
	f.as(m, "move its folder", http.MethodPatch, f.docs+"/folders/"+managed, moveDocFolder(&other), http.StatusOK)
	f.as(f.docUser, "the locker trashes it", http.MethodDelete, f.docs+"/"+doc, nil, http.StatusNoContent)
}

// Changing documents does not include deleting them: without docs:delete a
// member can edit, move and restore, but not trash or purge, from the docs API
// or the file manager. Ordinary files in Documentation stay theirs to delete.
func TestDocDelete_NeedsItsOwnAction(t *testing.T) {
	t.Parallel()
	f := newDocTreeFx(t, "doc-delete", func(docUser) []string { return nil })
	folder := f.createFolder("Guides", nil)
	inside := f.createDoc("Inside", &folder, "i")
	doc := f.createDoc("Plan", nil, "p")
	m := f.member

	f.as(m, "edit", http.MethodPatch, f.docs+"/"+doc, map[string]any{"title": "Plan 2"}, http.StatusOK)
	f.as(m, "move", http.MethodPatch, f.docs+"/"+doc, map[string]any{"folder_id": folder}, http.StatusOK)
	f.as(m, "trash a document", http.MethodDelete, f.docs+"/"+doc, nil, http.StatusForbidden)
	f.as(m, "trash a folder", http.MethodDelete, f.docs+"/folders/"+folder, nil, http.StatusForbidden)
	f.as(m, "trash a document from Files", http.MethodDelete, f.files+"/nodes/"+inside, nil, http.StatusForbidden)
	f.as(m, "trash a folder from Files", http.MethodDelete, f.files+"/nodes/"+folder, nil, http.StatusForbidden)

	f.as(f.docUser, "the admin trashes it", http.MethodDelete, f.docs+"/"+doc, nil, http.StatusNoContent)
	f.as(m, "purge", http.MethodDelete, f.files+"/nodes/"+doc+"/permanent", nil, http.StatusForbidden)
	f.as(m, "restore", http.MethodPost, f.files+"/nodes/"+doc+"/restore", nil, http.StatusOK)
	f.as(f.docUser, "the admin trashes it again", http.MethodDelete, f.docs+"/"+doc, nil, http.StatusNoContent)
	f.as(f.docUser, "the admin purges it", http.MethodDelete, f.files+"/nodes/"+doc+"/permanent", nil, http.StatusNoContent)
}
