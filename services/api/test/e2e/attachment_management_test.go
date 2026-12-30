package e2e_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/events"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func seedAttachmentUser(t *testing.T, env *e2eEnv, username, password string) {
	t.Helper()
	seedUser(t, env, username, password, "Attachment Member")
	roleName := "ATTACH_MEMBER_" + uuid.NewString()
	createPlatformRole(t, env, roleName, "projects:create", "projects:read", "projects:write")
	assignPlatformRole(t, env, username, roleName)
}

func attachmentUserLogin(t *testing.T, env *e2eEnv, username, password string) (*http.Client, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	resp := login(env.ctx, t, client, env.base, username, password)
	defer func() { _ = resp.Body.Close() }()
	token := cookieValue(resp, "access_token")
	return client, token
}

func createTaskForAttachmentsViaAPI(t *testing.T, env *e2eEnv, client *http.Client, token, projectID string) string {
	t.Helper()
	url := fmt.Sprintf("%s/api/v1/projects/%s/tasks", env.base, projectID)
	body := jsonBody(t, map[string]any{
		"title":      "attachment-test-task-" + uuid.NewString(),
		"importance": 1,
	})
	req := mustRequest(env.ctx, t, http.MethodPost, url, body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp := mustDo(t, client, req)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusCreated)
	var env2 envelope
	decodeJSON(t, resp, &env2)
	data := assertDataMap(t, env2)
	id, _ := data["id"].(string)
	return id
}

func attachmentPath(base, projectID, taskID, suffix string) string {
	return fmt.Sprintf("%s/api/v1/projects/%s/tasks/%s/attachments%s", base, projectID, taskID, suffix)
}

// attachFileViaAPI uploads a small file to a task the way the web app does and
// returns the attachment id. folderID, if given, is a folder in the task's folder.
func attachFileViaAPI(t *testing.T, env *e2eEnv, client *http.Client, token, projectID, taskID, fileName, content string, folderID ...string) string {
	t.Helper()
	path := fmt.Sprintf("/api/v1/projects/%s/tasks/%s/attachments", projectID, taskID)
	body := map[string]any{"file_name": fileName, "content_type": "text/plain", "file_size": len(content)}
	if len(folderID) > 0 {
		body["folder_id"] = folderID[0]
	}
	session := apiJSON(t, env, client, token, http.MethodPost, path+"/initiate-upload", body, http.StatusCreated)
	uploadURL, _ := session["upload_url"].(string)
	req := mustRequest(env.ctx, t, http.MethodPut, uploadURL, bytes.NewBufferString(content))
	req.Header.Set("Content-Type", "text/plain")
	resp := mustDo(t, &http.Client{Timeout: 30 * time.Second}, req)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)
	attachment := apiJSON(t, env, client, token, http.MethodPost, path+"/complete-upload",
		map[string]any{"file_id": session["file_id"]}, http.StatusCreated)
	id, _ := attachment["id"].(string)
	return id
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestE2EAttachmentManagement_CRUD(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	if env.attachmentSvc == nil {
		t.Skip("attachment service not available (RustFS container did not start)")
	}

	seedAttachmentUser(t, env, "attach-crud-user", "attachpass1!")
	client, token := attachmentUserLogin(t, env, "attach-crud-user", "attachpass1!")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	taskID := createTaskForAttachmentsViaAPI(t, env, client, token, projID)

	fileContent := "hello attachment world"
	fileSize := int64(len(fileContent))

	var fileID, uploadURL, attachmentID string

	t.Run("initiate_upload", func(t *testing.T) {
		body := jsonBody(t, map[string]any{
			"file_name":    "hello.txt",
			"content_type": "text/plain",
			"file_size":    fileSize,
		})
		req := mustRequest(env.ctx, t, http.MethodPost, attachmentPath(env.base, projID, taskID, "/initiate-upload"), body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusCreated)

		var env2 envelope
		decodeJSON(t, resp, &env2)
		data := assertDataMap(t, env2)

		fileID, _ = data["file_id"].(string)
		if fileID == "" {
			t.Fatal("expected non-empty file_id in initiate-upload response")
		}
		if data["is_multipart"] == true {
			t.Fatal("expected single-part upload for small file")
		}
		uploadURL, _ = data["upload_url"].(string)
		if uploadURL == "" {
			t.Fatal("expected non-empty upload_url for single-part upload")
		}
	})

	t.Run("put_to_presigned_url", func(t *testing.T) {
		if uploadURL == "" {
			t.Skip("upload_url not available (previous subtest failed)")
		}
		putReq, err := http.NewRequestWithContext(env.ctx, http.MethodPut, uploadURL, strings.NewReader(fileContent))
		if err != nil {
			t.Fatalf("build PUT request: %v", err)
		}
		putReq.Header.Set("Content-Type", "text/plain")
		putReq.ContentLength = fileSize

		// Use a plain client — no cookies for external object-store URLs.
		plainClient := &http.Client{Timeout: 30 * time.Second}
		putResp, err := plainClient.Do(putReq)
		if err != nil {
			t.Fatalf("PUT to presigned URL: %v", err)
		}
		defer func() { _ = putResp.Body.Close() }()
		if putResp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(putResp.Body)
			t.Fatalf("PUT to presigned URL returned %d: %s", putResp.StatusCode, body)
		}
	})

	t.Run("complete_upload", func(t *testing.T) {
		if fileID == "" {
			t.Skip("file_id not available (previous subtest failed)")
		}
		body := jsonBody(t, map[string]any{
			"file_id": fileID,
		})
		req := mustRequest(env.ctx, t, http.MethodPost, attachmentPath(env.base, projID, taskID, "/complete-upload"), body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusCreated)

		var env2 envelope
		decodeJSON(t, resp, &env2)
		data := assertDataMap(t, env2)

		attachmentID, _ = data["id"].(string)
		if attachmentID == "" {
			t.Fatal("expected non-empty attachment id in complete-upload response")
		}
		if tid, _ := data["task_id"].(string); tid != taskID {
			t.Errorf("expected task_id %q, got %q", taskID, tid)
		}
	})

	t.Run("list_attachments", func(t *testing.T) {
		req := mustRequest(env.ctx, t, http.MethodGet, attachmentPath(env.base, projID, taskID, ""), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)

		var env2 envelope
		decodeJSON(t, resp, &env2)
		data := assertDataMap(t, env2)
		items, _ := data["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("expected 1 attachment, got %d", len(items))
		}
		item, _ := items[0].(map[string]any)
		if id, _ := item["id"].(string); id != attachmentID {
			t.Errorf("listed attachment id %q doesn't match created %q", id, attachmentID)
		}
		// Embedded file metadata present.
		if item["file"] == nil {
			t.Error("expected embedded file metadata in list response")
		}
	})

	t.Run("get_attachment_content", func(t *testing.T) {
		if attachmentID == "" {
			t.Skip("attachment_id not available (previous subtest failed)")
		}
		path := attachmentPath(env.base, projID, taskID, "/"+attachmentID+"/content")
		req := mustRequest(env.ctx, t, http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)

		if ct := resp.Header.Get("Content-Type"); ct != "text/plain" {
			t.Errorf("expected Content-Type text/plain, got %q", ct)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read response body: %v", err)
		}
		if string(body) != fileContent {
			t.Errorf("expected content %q, got %q", fileContent, string(body))
		}
	})

	t.Run("get_download_url_inline", func(t *testing.T) {
		if attachmentID == "" {
			t.Skip("attachment_id not available (previous subtest failed)")
		}
		path := attachmentPath(env.base, projID, taskID, "/"+attachmentID+"/download-url")
		req := mustRequest(env.ctx, t, http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)

		var env2 envelope
		decodeJSON(t, resp, &env2)
		data := assertDataMap(t, env2)
		dlURL, _ := data["url"].(string)
		if dlURL == "" {
			t.Fatal("expected non-empty url in download-url response")
		}
		if strings.Contains(strings.ToLower(dlURL), "response-content-disposition") {
			t.Errorf("inline preview URL should not contain content-disposition param, got %q", dlURL)
		}
	})

	t.Run("get_download_url_force_download", func(t *testing.T) {
		if attachmentID == "" {
			t.Skip("attachment_id not available (previous subtest failed)")
		}
		path := attachmentPath(env.base, projID, taskID, "/"+attachmentID+"/download-url?download=true")
		req := mustRequest(env.ctx, t, http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)

		var env2 envelope
		decodeJSON(t, resp, &env2)
		data := assertDataMap(t, env2)
		dlURL, _ := data["url"].(string)
		if dlURL == "" {
			t.Fatal("expected non-empty url in download-url response")
		}
		if !strings.Contains(strings.ToLower(dlURL), "response-content-disposition") {
			t.Errorf("force-download URL should contain response-content-disposition param, got %q", dlURL)
		}
	})

	t.Run("delete_attachment", func(t *testing.T) {
		if attachmentID == "" {
			t.Skip("attachment_id not available (previous subtest failed)")
		}
		path := attachmentPath(env.base, projID, taskID, "/"+attachmentID)
		req := mustRequest(env.ctx, t, http.MethodDelete, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusNoContent)
	})

	t.Run("list_attachments_after_delete", func(t *testing.T) {
		req := mustRequest(env.ctx, t, http.MethodGet, attachmentPath(env.base, projID, taskID, ""), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)

		var env2 envelope
		decodeJSON(t, resp, &env2)
		data := assertDataMap(t, env2)
		items, _ := data["items"].([]any)
		if len(items) != 0 {
			t.Fatalf("expected 0 attachments after delete, got %d", len(items))
		}
	})
}

// attachmentActivity returns the attachment entries of the task's activity log,
// oldest first, and expects username's account to be the actor of each.
func attachmentActivity(t *testing.T, env *e2eEnv, taskID, username string) []string {
	t.Helper()
	user, err := env.userRepo.FindByUsername(env.ctx, username)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := env.redisClient.XRange(env.ctx, events.StreamActivities, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		topic := fmt.Sprint(entry.Values["type"])
		if entry.Values["entity_id"] != taskID || !strings.HasPrefix(topic, "task.attachment.") {
			continue
		}
		var payload struct {
			Content string `json:"content"`
		}
		var content struct {
			FileName string `json:"file_name"`
		}
		if err := json.Unmarshal([]byte(fmt.Sprint(entry.Values["payload"])), &payload); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(payload.Content), &content); err != nil {
			t.Fatal(err)
		}
		got = append(got, topic+" "+content.FileName)
		if entry.Values["actor_id"] != user.ID.String() {
			t.Errorf("%s: actor = %v, want the account %s", topic, entry.Values["actor_id"], user.ID)
		}
	}
	return got
}

// TestE2EAttachmentManagement_Subfolders sorts a task's files into a folder,
// through the Files area and the task, as somebody who may change the task and
// as somebody who may only change the project's files.
func TestE2EAttachmentManagement_Subfolders(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	if env.attachmentSvc == nil {
		t.Skip("attachment service not available (RustFS container did not start)")
	}
	seedAttachmentUser(t, env, "folder-user", "attachpass1!")
	client, token := attachmentUserLogin(t, env, "folder-user", "attachpass1!")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	taskID, otherID := createTaskForAttachmentsViaAPI(t, env, client, token, projID), createTaskForAttachmentsViaAPI(t, env, client, token, projID)
	project := "/api/v1/projects/" + projID
	nodes, folders := project+"/files/nodes/", project+"/files/folders"
	send := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		status, e, _, raw := docRequest(t, env, client, token, method, env.base+path, body, nil)
		if status != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, status, want, raw)
		}
		data, _ := e.Data.(map[string]any)
		if e.ErrorCode != "" {
			return map[string]any{"error_code": e.ErrorCode}
		}
		return data
	}
	// attached lists the task's files, each with the names of the folders it is in.
	attached := func(taskID string) (list string, folderID string) {
		t.Helper()
		for _, it := range send(http.MethodGet, project+"/tasks/"+taskID+"/attachments", nil, http.StatusOK)["items"].([]any) {
			item := it.(map[string]any)
			for _, dir := range item["folder_path"].([]any) {
				list += dir.(map[string]any)["name"].(string) + "/"
			}
			list += item["file"].(map[string]any)["file_name"].(string) + " "
			folderID = item["folder_id"].(string)
		}
		return list, folderID
	}

	top := attachFileViaAPI(t, env, client, token, projID, taskID, "top.txt", "one")
	attachFileViaAPI(t, env, client, token, projID, otherID, "other.txt", "two")
	_, folder := attached(taskID)
	_, otherFolder := attached(otherID)
	sub := send(http.MethodPost, folders, map[string]any{"parent_id": folder, "name": "Designs"}, http.StatusCreated)["id"].(string)
	attachFileViaAPI(t, env, client, token, projID, taskID, "sub.txt", "three", sub)
	if got, _ := attached(taskID); got != "top.txt Designs/sub.txt " {
		t.Fatalf("attachments = %q", got)
	}
	send(http.MethodPost, project+"/tasks/"+taskID+"/attachments/initiate-upload",
		map[string]any{"file_name": "x.txt", "content_type": "text/plain", "file_size": 1, "folder_id": otherFolder}, http.StatusNotFound)

	addMember(t, env, client, projID, newUser(t, env, "files-only"),
		createProjectRoleViaAPI(t, env, client, token, projID, "Files only", "files:read", "files:write", "tasks:read"))
	filesOnly := newLoggedInClient(t, env, "files-only", rulesPassword)
	plain := createdID(t, mustDoJSON(t, env, filesOnly, http.MethodPost, folders, map[string]any{"name": "Mine"}, http.StatusCreated))
	into := map[string]any{"move": true, "parent_id": sub}
	expectStatus(t, env, filesOnly, http.MethodPatch, nodes+top, map[string]any{"name": "x.txt"}, http.StatusForbidden)
	expectStatus(t, env, filesOnly, http.MethodPatch, nodes+top, into, http.StatusForbidden)
	expectStatus(t, env, filesOnly, http.MethodPatch, nodes+plain, into, http.StatusConflict)
	expectStatus(t, env, filesOnly, http.MethodDelete, nodes+top, nil, http.StatusForbidden)
	expectStatus(t, env, filesOnly, http.MethodDelete, nodes+sub+"?force=true", nil, http.StatusForbidden)
	expectStatus(t, env, filesOnly, http.MethodPost, folders, map[string]any{"name": "x", "parent_id": folder}, http.StatusForbidden)
	expectStatus(t, env, filesOnly, http.MethodPost, project+"/files/uploads/initiate",
		map[string]any{"file_name": "x.txt", "file_size": 1, "parent_id": sub}, http.StatusForbidden)

	// What is in the task's folder moves between its own folders only.
	mine := send(http.MethodPost, folders, map[string]any{"name": "Project folder"}, http.StatusCreated)["id"].(string)
	for what, move := range map[string][2]any{
		"a file off the task":      {top, mine},
		"a file to the root":       {top, nil},
		"a file to another task":   {top, otherFolder},
		"a folder onto the task":   {mine, sub},
		"a folder to another task": {sub, otherFolder},
	} {
		if e := send(http.MethodPatch, nodes+move[0].(string), map[string]any{"name": "moved", "move": true, "parent_id": move[1]}, http.StatusConflict); e["error_code"] != "FILE_NODE_LOCKED" {
			t.Errorf("%s = %v, want FILE_NODE_LOCKED", what, e)
		}
	}
	if got, _ := attached(taskID); got != "top.txt Designs/sub.txt " {
		t.Fatalf("after the refused moves = %q", got)
	}
	send(http.MethodPatch, nodes+top, into, http.StatusOK)

	if e := send(http.MethodDelete, nodes+sub, nil, http.StatusConflict); e["error_code"] != "FILE_FOLDER_NOT_EMPTY" {
		t.Fatalf("delete a folder with files = %v", e)
	}
	send(http.MethodDelete, nodes+sub+"?force=true", nil, http.StatusNoContent)
	if got, _ := attached(taskID); got != "" {
		t.Fatalf("after the forced delete = %q", got)
	}
	expectStatus(t, env, filesOnly, http.MethodPost, nodes+sub+"/restore", nil, http.StatusForbidden)
	send(http.MethodPost, nodes+sub+"/restore", nil, http.StatusOK)
	if got, _ := attached(taskID); got != "Designs/top.txt Designs/sub.txt " {
		t.Fatalf("after the restore = %q", got)
	}

	got := attachmentActivity(t, env, taskID, "folder-user")
	// A folder's files come in no particular order.
	for _, pair := range [][]string{got[max(0, len(got)-4) : len(got)-2], got[max(0, len(got)-2):]} {
		slices.Sort(pair)
	}
	want := []string{
		"task.attachment.added top.txt", "task.attachment.added sub.txt",
		"task.attachment.removed sub.txt", "task.attachment.removed top.txt",
		"task.attachment.added sub.txt", "task.attachment.added top.txt",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("activity = %q, want %q", got, want)
	}
}

// TestE2EAttachmentManagement_FoldersOnTheTask makes and lists a task's folders
// as somebody who may change tasks but has no access to the project's files.
func TestE2EAttachmentManagement_FoldersOnTheTask(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	if env.attachmentSvc == nil {
		t.Skip("attachment service not available (RustFS container did not start)")
	}
	owner := newOwner(t, env)
	projID := createProject(t, env, owner, "Task folders")
	project := "/api/v1/projects/" + projID
	addMember(t, env, owner, projID, newUser(t, env, "tasks-only"), createRole(t, env, owner, project+"/roles", "Tasks only",
		projectRolePolicy(projID, "projects:read", "tasks:read", "tasks:write")))
	addMember(t, env, owner, projID, newUser(t, env, "reader"), createRole(t, env, owner, project+"/roles", "Reader",
		projectRolePolicy(projID, "projects:read", "tasks:read")))
	client, reader := newLoggedInClient(t, env, "tasks-only", rulesPassword), newLoggedInClient(t, env, "reader", rulesPassword)
	newTask := func(title string) (path string) {
		t.Helper()
		return project + "/tasks/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, project+"/tasks", map[string]any{"title": title}, http.StatusCreated)) + "/attachments"
	}
	task, other := newTask("a"), newTask("b")
	list := func(c *http.Client, path string) (root any, folders []any) {
		t.Helper()
		data := assertDataMap(t, mustDoJSON(t, env, c, http.MethodGet, path+"/folders", nil, http.StatusOK))
		folders, ok := data["folders"].([]any)
		if !ok {
			t.Fatalf("folders = %v, want a list", data["folders"])
		}
		return data["root_id"], folders
	}
	refused := func(c *http.Client, method, path string, body any, status int, code string) {
		t.Helper()
		if got, e := doJSON(t, env, c, method, path, body); got != status || (code != "" && e.ErrorCode != code) {
			t.Errorf("%s %s %v = %d %s, want %d %s", method, path, body, got, e.ErrorCode, status, code)
		}
	}

	if root, folders := list(client, task); root != nil || len(folders) != 0 {
		t.Fatalf("a task nobody attached anything to = %v %v, want null and an empty list", root, folders)
	}
	designs := assertDataMap(t, mustDoJSON(t, env, client, http.MethodPost, task+"/folders", map[string]any{"name": "Designs"}, http.StatusCreated))
	root, folders := list(reader, task)
	if root == nil || designs["parent_id"] != root || designs["name"] != "Designs" || designs["file_count"] != float64(0) || len(folders) != 1 || !maps.Equal(folders[0].(map[string]any), designs) {
		t.Fatalf("made %v; the list says root %v and %v", designs, root, folders)
	}
	sub := createdID(t, mustDoJSON(t, env, client, http.MethodPost, task+"/folders", map[string]any{"name": "Old", "parent_id": designs["id"]}, http.StatusCreated))

	foreign := createdID(t, mustDoJSON(t, env, client, http.MethodPost, other+"/folders", map[string]any{"name": "Theirs"}, http.StatusCreated))
	refused(client, http.MethodPost, task+"/folders", map[string]any{"name": "x", "parent_id": foreign}, http.StatusNotFound, "FILE_NODE_NOT_FOUND")
	refused(client, http.MethodGet, task+"?folder_id="+foreign, nil, http.StatusNotFound, "FILE_NODE_NOT_FOUND")
	refused(client, http.MethodGet, task+"?folder_id=nope", nil, http.StatusBadRequest, "")
	refused(client, http.MethodPost, task+"/folders", map[string]any{"name": "a/b"}, http.StatusBadRequest, "FILE_NAME_INVALID")
	refused(reader, http.MethodPost, task+"/folders", map[string]any{"name": "x"}, http.StatusForbidden, "")
	refused(client, http.MethodGet, project+"/tasks/"+uuid.NewString()+"/attachments/folders", nil, http.StatusNotFound, "TASK_NOT_FOUND")

	for _, folder := range []any{designs["id"], sub} {
		session := assertDataMap(t, mustDoJSON(t, env, client, http.MethodPost, task+"/initiate-upload",
			map[string]any{"file_name": "a.txt", "content_type": "text/plain", "file_size": 1, "folder_id": folder}, http.StatusCreated))
		mustDoJSON(t, env, client, http.MethodPost, task+"/complete-upload", map[string]any{"file_id": session["file_id"]}, http.StatusCreated)
	}
	for path, want := range map[string]float64{task: 2, task + "?folder_id=" + sub: 1, task + "?folder_id=" + root.(string): 0} {
		if data := assertDataMap(t, mustDoJSON(t, env, reader, http.MethodGet, path, nil, http.StatusOK)); data["total_count"] != want || float64(len(data["items"].([]any))) != want {
			t.Errorf("%s: %v files, total %v; want %v", path, len(data["items"].([]any)), data["total_count"], want)
		}
	}
	if _, folders := list(reader, task); len(folders) != 2 || folders[0].(map[string]any)["file_count"] != float64(1) {
		t.Errorf("folders = %v, want two with one file each", folders)
	}
}

// TestE2EAttachmentManagement_FilesAreaActivity deletes and restores a task's
// files through the project's Files area, and expects the task's activity log to
// say so with the person who did it.
func TestE2EAttachmentManagement_FilesAreaActivity(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	if env.attachmentSvc == nil {
		t.Skip("attachment service not available (RustFS container did not start)")
	}
	seedAttachmentUser(t, env, "attach-files-user", "attachpass1!")
	client, token := attachmentUserLogin(t, env, "attach-files-user", "attachpass1!")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	taskID := createTaskForAttachmentsViaAPI(t, env, client, token, projID)
	deleted := attachFileViaAPI(t, env, client, token, projID, taskID, "deleted.txt", "one")
	restored := attachFileViaAPI(t, env, client, token, projID, taskID, "restored.txt", "two")

	// An attachment is a file, so it has the same id in the Files area.
	send := func(method, path string, want int) {
		t.Helper()
		req := mustRequest(env.ctx, t, method, env.base+"/api/v1/projects/"+projID+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, want)
	}
	send(http.MethodDelete, "/files/nodes/"+deleted, http.StatusNoContent)
	send(http.MethodDelete, "/tasks/"+taskID+"/attachments/"+restored, http.StatusNoContent)
	send(http.MethodPost, "/files/nodes/"+restored+"/restore", http.StatusOK)

	got := attachmentActivity(t, env, taskID, "attach-files-user")
	want := []string{
		"task.attachment.added deleted.txt",
		"task.attachment.added restored.txt",
		"task.attachment.removed deleted.txt",
		"task.attachment.removed restored.txt",
		"task.attachment.added restored.txt",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("activity = %q, want %q", got, want)
	}
}

func TestE2EAttachmentManagement_Unauthenticated(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	if env.attachmentSvc == nil {
		t.Skip("attachment service not available (RustFS container did not start)")
	}

	projID := uuid.NewString()
	taskID := uuid.NewString()

	t.Run("initiate_upload_requires_auth", func(t *testing.T) {
		body := jsonBody(t, map[string]any{
			"file_name":    "x.txt",
			"content_type": "text/plain",
			"file_size":    1,
		})
		req := mustRequest(env.ctx, t, http.MethodPost, attachmentPath(env.base, projID, taskID, "/initiate-upload"), body)
		req.Header.Set("Content-Type", "application/json")
		// No Authorization header.
		resp := mustDo(t, env.client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusUnauthorized)
	})

	t.Run("list_attachments_requires_auth", func(t *testing.T) {
		req := mustRequest(env.ctx, t, http.MethodGet, attachmentPath(env.base, projID, taskID, ""), nil)
		// No Authorization header.
		resp := mustDo(t, env.client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}
