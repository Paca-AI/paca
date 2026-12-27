package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

// partSize is the size of each part of a large upload, fixed by the API.
const partSize = 5 << 20

// uploader takes the file's bytes to object storage, which the presigned URL
// points at. No Paca credential goes with them.
var uploader = &http.Client{Timeout: 30 * time.Minute}

type uploadSession struct {
	FileID      string `json:"file_id"`
	IsMultipart bool   `json:"is_multipart"`
	UploadURL   string `json:"upload_url"`
	Multipart   *struct {
		UploadID string `json:"upload_id"`
		Parts    []struct {
			PartNumber int    `json:"part_number"`
			UploadURL  string `json:"upload_url"`
		} `json:"parts"`
	} `json:"multipart"`
}

func contentType(name string, head []byte) string {
	if t := mime.TypeByExtension(filepath.Ext(name)); t != "" {
		return t
	}
	if strings.EqualFold(filepath.Ext(name), ".md") {
		return "text/markdown"
	}
	return http.DetectContentType(head)
}

// upload runs the three steps of an upload: reserve, send the bytes to
// storage, confirm.
func upload(ctx context.Context, c *client.Client, initiate, complete, path string, extra map[string]any) (*client.Response, error) {
	file, err := os.Open(path) // #nosec G304 -- a file the user named
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() || info.Size() == 0 {
		return nil, fmt.Errorf("%s is empty or not a file", path)
	}
	head := make([]byte, 512)
	n, err := file.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	kind := contentType(path, head[:n])

	body := map[string]any{"file_name": filepath.Base(path), "content_type": kind, "file_size": info.Size()}
	for k, v := range extra {
		body[k] = v
	}
	var session uploadSession
	if err := c.Call(ctx, client.Request{Method: http.MethodPost, Path: initiate, Body: body}, &session); err != nil {
		return nil, err
	}
	done := map[string]any{"file_id": session.FileID}
	if session.IsMultipart && session.Multipart != nil {
		var parts []map[string]any
		for _, p := range session.Multipart.Parts {
			offset := int64(p.PartNumber-1) * partSize
			size := min(int64(partSize), info.Size()-offset)
			etag, err := put(ctx, p.UploadURL, kind, io.NewSectionReader(file, offset, size), size)
			if err != nil {
				return nil, fmt.Errorf("part %d: %w", p.PartNumber, err)
			}
			if etag == "" {
				return nil, fmt.Errorf("part %d: the storage returned no ETag", p.PartNumber)
			}
			parts = append(parts, map[string]any{"part_number": p.PartNumber, "etag": etag})
		}
		done["upload_id"], done["parts"] = session.Multipart.UploadID, parts
	} else if _, err := put(ctx, session.UploadURL, kind, io.NewSectionReader(file, 0, info.Size()), info.Size()); err != nil {
		return nil, err
	}
	return c.Do(ctx, client.Request{Method: http.MethodPost, Path: complete, Body: done})
}

func put(ctx context.Context, url, kind string, body io.Reader, size int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, body)
	if err != nil {
		return "", errors.New("the server gave an unusable upload address")
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", kind)
	res, err := uploader.Do(req)
	if err != nil {
		// The error would quote the URL, which is a credential.
		return "", errors.New("could not reach the storage to upload the file")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		return "", fmt.Errorf("the storage refused the file: %s", res.Status)
	}
	return res.Header.Get("ETag"), nil
}

// uploadCommand is a command that uploads files under one API path.
type uploadCommand struct {
	cmd, short string
	// path is the API path without the step. {project} comes from --project;
	// every other {name} is an argument before the files.
	path string
	// one allows a single file only (a picture).
	one bool
}

var uploads = []uploadCommand{
	{cmd: "file upload", short: "Upload files to the project", path: "/projects/{project}/files/uploads"},
	{cmd: "workspace-file upload", short: "Upload files to the workspace", path: "/files/uploads"},
	{cmd: "task attach", short: "Attach files to a task", path: "/projects/{project}/tasks/{task}/attachments"},
	{cmd: "doc image upload", short: "Upload a file that belongs to a document", path: "/projects/{project}/docs/{doc}/files", one: true},
	{cmd: "profile avatar set", short: "Set your picture", path: "/users/me/avatar", one: true},
	{cmd: "project avatar set", short: "Set the project's picture", path: "/projects/{project}/avatar", one: true},
	{cmd: "agent avatar set", short: "Set an agent's picture", path: "/projects/{project}/agents/{agent}/avatar", one: true},
	{cmd: "admin agent avatar set", short: "Set a global agent's picture", path: "/admin/agents/{agent}/avatar", one: true},
	{cmd: "admin service-account avatar set", short: "Set a service account's picture", path: "/admin/service-accounts/{account}/avatar", one: true},
	{cmd: "admin settings logo set", short: "Set the workspace logo", path: "/admin/settings/logo/avatar", one: true},
	{cmd: "admin settings favicon set", short: "Set the workspace favicon", path: "/admin/settings/favicon/avatar", one: true},
}

// refs are the arguments the command takes before its files.
func (u uploadCommand) refs() []string {
	var out []string
	for _, m := range paramPattern.FindAllStringSubmatch(u.path, -1) {
		if m[1] != "project" {
			out = append(out, m[1])
		}
	}
	return out
}

// steps are the paths that reserve and confirm an upload. The file areas name
// them differently from everything else.
func (u uploadCommand) steps() (initiate, complete string) {
	if u.folders() {
		return u.path + "/initiate", u.path + "/complete"
	}
	return u.path + "/initiate-upload", u.path + "/complete-upload"
}

// folders reports whether the files go into a folder the caller can name.
func (u uploadCommand) folders() bool { return strings.HasSuffix(u.path, "/files/uploads") }

func (a *App) addFiles(root *cobra.Command) {
	for _, u := range uploads {
		words := strings.Fields(u.cmd)
		use := words[len(words)-1]
		refs := u.refs()
		for _, ref := range refs {
			use += " <" + ref + ">"
		}
		args := cobra.MinimumNArgs(len(refs) + 1)
		if u.one {
			use += " <file>"
			args = cobra.ExactArgs(len(refs) + 1)
		} else {
			use += " <file>..."
		}
		var parent string
		cmd := &cobra.Command{
			Use:   use,
			Short: u.short,
			Args:  args,
			RunE: func(cmd *cobra.Command, got []string) error {
				ctx := cmd.Context()
				c, err := a.client()
				if err != nil {
					return err
				}
				r := &resolver{ctx: ctx, c: c, project: a.projectRef(), workspace: !strings.Contains(u.path, "{project}"), agents: agentList(u.path)}
				initiate, complete := u.steps()
				values := map[string]string{}
				for i, ref := range refs {
					if values[ref], err = r.resolve(ref, got[i]); err != nil {
						return err
					}
				}
				if strings.Contains(u.path, "{project}") {
					if values["project"], err = r.projectID(r.project); err != nil {
						return err
					}
				}
				for name, v := range values {
					initiate = strings.ReplaceAll(initiate, "{"+name+"}", url.PathEscape(v))
					complete = strings.ReplaceAll(complete, "{"+name+"}", url.PathEscape(v))
				}
				for _, path := range got[len(refs):] {
					extra := map[string]any{}
					if parent != "" {
						extra["parent_id"] = parent
					}
					res, err := upload(ctx, c, initiate, complete, path, extra)
					if err != nil {
						return fmt.Errorf("%s: %w", path, err)
					}
					if err := a.print(res, ""); err != nil {
						return err
					}
				}
				return nil
			},
		}
		if u.folders() {
			cmd.Flags().StringVar(&parent, "parent", "", "id of the folder to upload into")
		}
		group(root, words[:len(words)-1]...).AddCommand(cmd)
	}
	a.addAttachmentDownload(root)
	a.addFileDownload(root, "file", "/projects/{project}/files/nodes/")
	a.addFileDownload(root, "workspace-file", "/files/nodes/")
}

// addFileDownload saves a file of a file area.
func (a *App) addFileDownload(root *cobra.Command, area, nodes string) {
	group(root, area).AddCommand(&cobra.Command{
		Use:   "download <file>",
		Short: "Save a file (--output, else its name)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.client()
			if err != nil {
				return err
			}
			path := nodes
			if strings.Contains(path, "{project}") {
				r := &resolver{ctx: ctx, c: c, project: a.projectRef()}
				project, err := r.projectID(r.project)
				if err != nil {
					return err
				}
				path = strings.ReplaceAll(path, "{project}", project)
			}
			var link struct {
				URL  string `json:"url"`
				Name string `json:"name"`
			}
			query := url.Values{"download": {"true"}}
			if err := c.Get(ctx, path+url.PathEscape(args[0])+"/download-url", query, &link); err != nil {
				return err
			}
			// The link points at storage and is its own credential.
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.URL, nil)
			if err != nil {
				return errors.New("the server gave an unusable download address")
			}
			res, err := uploader.Do(req)
			if err != nil {
				return errors.New("could not reach the storage to download the file")
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode/100 != 2 {
				return fmt.Errorf("the storage refused the download: %s", res.Status)
			}
			return a.save(link.Name, "file-"+args[0], res.Body)
		},
	})
}

// save writes a download to --output, or to a new file called name in the
// current directory. The name is someone else's: only its last part is kept.
func (a *App) save(name, fallback string, body io.Reader) error {
	target, flags := a.outputFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC
	if target == "" {
		target = filepath.Base(filepath.Clean("/" + name))
		if target == "/" || strings.HasPrefix(target, ".") {
			target = filepath.Base(filepath.Clean("/" + fallback))
		}
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	file, err := os.OpenFile(target, flags, 0o600) // #nosec G304 -- the user's --output, or a bare file name
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s exists; choose another name with --output", target)
	}
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, body)
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}
	_, _ = fmt.Fprintln(a.Err, "Wrote", target)
	return nil
}

// addAttachmentDownload saves an attachment under its own name.
func (a *App) addAttachmentDownload(root *cobra.Command) {
	group(root, "task", "attachment").AddCommand(&cobra.Command{
		Use:   "download <task> <attachment>",
		Short: "Save a task attachment to a file (--output, else its name)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.client()
			if err != nil {
				return err
			}
			r := &resolver{ctx: ctx, c: c, project: a.projectRef()}
			task, err := r.taskID(args[0])
			if err != nil {
				return err
			}
			base, err := r.projectPath()
			if err != nil {
				return err
			}
			path := base + "/tasks/" + task + "/attachments/" + args[1]
			var info struct {
				File struct {
					FileName string `json:"file_name"`
				} `json:"file"`
			}
			if err := c.Get(ctx, path, nil, &info); err != nil {
				return err
			}
			res, err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: path + "/content"})
			if err != nil {
				return err
			}
			return a.save(info.File.FileName, "attachment-"+args[1], bytes.NewReader(res.Raw))
		},
	})
}

func (a *App) addBundles(root *cobra.Command) {
	parent := group(root, "bundle")
	parent.Short = "Export and import agents and automations"

	var agents, automations []string
	export := &cobra.Command{
		Use:   "export",
		Short: "Export agents and automations as a configuration bundle",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(agents)+len(automations) == 0 {
				return errors.New("name what to export with --agent-id or --automation-id")
			}
			c, base, err := a.inCurrentProject(cmd.Context())
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), client.Request{Method: http.MethodPost, Path: base + "/config-bundles/export", Body: map[string]any{
				"agent_ids": append([]string{}, agents...), "automation_ids": append([]string{}, automations...),
			}})
			if err != nil {
				return err
			}
			// A bundle is a document to keep, so it is always JSON.
			a.jsonOut = true
			return a.print(res, "")
		},
	}
	export.Flags().StringSliceVar(&agents, "agent-id", nil, "agents to export")
	export.Flags().StringSliceVar(&automations, "automation-id", nil, "automations to export")
	parent.AddCommand(export)

	for _, step := range []struct{ name, short string }{
		{"preview", "Show what importing a bundle would do"},
		{"apply", "Import a bundle into the project"},
	} {
		var handles, roles []string
		var environment string
		cmd := &cobra.Command{
			Use:   step.name + " <file>",
			Short: step.short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				raw, err := a.readValue("@" + args[0])
				if err != nil {
					return err
				}
				body := map[string]any{"bundle": raw}
				overrides := map[string]string{}
				for _, h := range handles {
					from, to, ok := strings.Cut(h, "=")
					if !ok {
						return fmt.Errorf("--handle takes old=new, got %q", h)
					}
					overrides[from] = to
				}
				if len(overrides) > 0 {
					body["handle_overrides"] = overrides
				}
				if len(roles) > 0 {
					body["role_ids"] = roles
				}
				if environment != "" {
					body["default_environment_id"] = environment
				}
				c, base, err := a.inCurrentProject(cmd.Context())
				if err != nil {
					return err
				}
				res, err := c.Do(cmd.Context(), client.Request{Method: http.MethodPost, Path: base + "/config-bundles/" + step.name, Body: body})
				if err != nil {
					return err
				}
				return a.print(res, "")
			},
		}
		cmd.Flags().StringSliceVar(&handles, "handle", nil, "rename an agent handle: old=new")
		cmd.Flags().StringSliceVar(&roles, "role-id", nil, "project roles to give the imported agents")
		cmd.Flags().StringVar(&environment, "environment-id", "", "default environment of the imported agents")
		parent.AddCommand(cmd)
	}
}

func (a *App) inCurrentProject(ctx context.Context) (*client.Client, string, error) {
	c, err := a.client()
	if err != nil {
		return nil, "", err
	}
	r := &resolver{ctx: ctx, c: c, project: a.projectRef()}
	base, err := r.projectPath()
	if err != nil {
		return nil, "", err
	}
	return c, base, nil
}
