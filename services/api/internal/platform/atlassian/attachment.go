package atlassian

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// defaultDownloadIdle is how long a download may go without receiving
// anything before it is stopped.
const defaultDownloadIdle = 2 * time.Minute

var attachmentIDPattern = regexp.MustCompile(`^[0-9]{1,19}$`)

func checkAttachmentID(id string) error {
	if !attachmentIDPattern.MatchString(id) {
		return fmt.Errorf("atlassian: invalid attachment id %q", id)
	}
	return nil
}

// AttachmentContent opens an attachment's file for reading. Jira sends it
// itself rather than redirecting to its media service, so the credentials
// never leave the site. The caller closes the reader. A download that receives
// nothing for two minutes fails.
func (c *Client) AttachmentContent(ctx context.Context, id string) (io.ReadCloser, error) {
	if c.base == "" {
		return nil, ErrNotConnected
	}
	if err := checkAttachmentID(id); err != nil {
		return nil, err
	}
	target := c.base + "/rest/api/3/attachment/content/" + id + "?redirect=false"
	// The body is read under ctx: cancelling it is how a stalled read ends.
	ctx, cancel := context.WithCancel(ctx)
	resp, err := c.send(ctx, c.download, http.MethodGet, target, nil, "*/*", true) //nolint:bodyclose // statusError or the returned reader closes it
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		cancel()
		return nil, statusError(resp)
	}
	return &idleReader{body: resp.Body, idle: time.AfterFunc(c.downloadIdle, cancel), wait: c.downloadIdle, cancel: cancel}, nil
}

// idleReader stops a download that stalls: each read that receives something
// pushes the deadline back.
type idleReader struct {
	body   io.ReadCloser
	idle   *time.Timer
	wait   time.Duration
	cancel context.CancelFunc
	once   sync.Once
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	if n > 0 {
		r.idle.Reset(r.wait)
	}
	return n, err
}

func (r *idleReader) Close() error {
	err := r.body.Close()
	r.once.Do(func() {
		r.idle.Stop()
		r.cancel()
	})
	return err
}

var mediaFilePath = regexp.MustCompile(`/file/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})(/|$)`)

// AttachmentMediaID returns the id Atlassian's media service knows an
// attachment by, which is what rich text names it by. Jira gives it only in
// the address it redirects a download to; the redirect is read, not followed.
// It returns "" when Jira answers without one.
func (c *Client) AttachmentMediaID(ctx context.Context, id string) (string, error) {
	if c.base == "" {
		return "", ErrNotConnected
	}
	if err := checkAttachmentID(id); err != nil {
		return "", err
	}
	resp, err := c.send(ctx, c.http, http.MethodGet, c.base+"/rest/api/3/attachment/content/"+id, nil, "*/*", true)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", statusError(resp)
	}
	_ = resp.Body.Close()
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || loc.Path == "" {
		return "", nil
	}
	m := mediaFilePath.FindStringSubmatch(loc.Path)
	if m == nil {
		return "", nil
	}
	return strings.ToLower(m[1]), nil
}

// IsMissing reports whether err means Jira will not give out something: it
// is gone, or the account may not see it.
func IsMissing(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden)
}
