package atlassian

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	email   = "ana@example.com"
	token   = "secret-token"
	cloudID = "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
)

// fakeJira serves a site and the gateway in front of it from one server. The
// site accepts the token when classic is set; the gateway always does.
type fakeJira struct {
	*httptest.Server
	classic bool

	mu       sync.Mutex
	requests []string                                            // "METHOD path" of each request
	routes   map[string]func(http.ResponseWriter, *http.Request) // keyed by API path
}

func newFakeJira(t *testing.T, classic bool) *fakeJira {
	f := &fakeJira{classic: classic, routes: map[string]func(http.ResponseWriter, *http.Request){}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	f.route("GET /rest/api/3/myself", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"accountId":"acc-1","displayName":"Ana Pop","emailAddress":"`+email+`","active":true,"accountType":"atlassian"}`)
	})
	return f
}

func (f *fakeJira) route(pattern string, h func(http.ResponseWriter, *http.Request)) {
	f.routes[pattern] = h
}

func (f *fakeJira) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	f.mu.Unlock()

	path := r.URL.Path
	if path == "/site/_edge/tenant_info" {
		fmt.Fprint(w, `{"cloudId":"`+cloudID+`"}`)
		return
	}
	switch {
	case strings.HasPrefix(path, "/site/"):
		path = strings.TrimPrefix(path, "/site")
		if !f.classic {
			http.Error(w, `{"errorMessages":["Client must be authenticated to access this resource."]}`, http.StatusUnauthorized)
			return
		}
	case strings.HasPrefix(path, "/gateway/ex/jira/"+cloudID+"/"):
		path = strings.TrimPrefix(path, "/gateway/ex/jira/"+cloudID)
	default:
		http.NotFound(w, r)
		return
	}
	if user, pass, ok := r.BasicAuth(); !ok || user != email || pass != token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	h, ok := f.routes[r.Method+" "+path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h(w, r)
}

func (f *fakeJira) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// client returns a client for the fake, which records the delays it would
// have waited instead of waiting.
func (f *fakeJira) client(t *testing.T, pass string) (*Client, *[]time.Duration) {
	t.Helper()
	c, err := New(Credentials{Site: "acme", Email: email, Token: pass})
	if err != nil {
		t.Fatal(err)
	}
	c.http = &http.Client{CheckRedirect: c.http.CheckRedirect} // the fake is on loopback
	c.download = &http.Client{CheckRedirect: c.http.CheckRedirect}
	c.site, c.gateway = f.URL+"/site", f.URL+"/gateway"
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	return c, &waits
}

func connected(t *testing.T, f *fakeJira) (*Client, *[]time.Duration) {
	t.Helper()
	c, waits := f.client(t, token)
	if _, err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return c, waits
}

func TestNormalizeSite(t *testing.T) {
	for in, want := range map[string]string{
		"acme":                        "acme.atlassian.net",
		" Acme.Atlassian.net ":        "acme.atlassian.net",
		"https://acme.atlassian.net/": "acme.atlassian.net",
		"acme.atlassian.net/jira/software/projects/OPS/boards/1": "acme.atlassian.net",
		"https://my-team-2.atlassian.net?x=1":                    "my-team-2.atlassian.net",
		"localhost":                                              "localhost.atlassian.net", // a bare name always stays on atlassian.net
	} {
		if got, err := NormalizeSite(in); err != nil || got != want {
			t.Errorf("NormalizeSite(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "http://acme.atlassian.net", "https://acme.atlassian.net:8443", "https://u:p@acme.atlassian.net",
		"jira.acme.com", "acme.atlassian.net.evil.com", "a.b.atlassian.net", "-acme.atlassian.net",
		"127.0.0.1", "[::1]", "ftp://acme.atlassian.net",
	} {
		if got, err := NormalizeSite(in); !errors.Is(err, ErrInvalidSite) {
			t.Errorf("NormalizeSite(%q) = %q, %v; want ErrInvalidSite", in, got, err)
		}
	}
}

func TestNew_RequiresCredentials(t *testing.T) {
	if _, err := New(Credentials{Site: "acme", Email: " ", Token: token}); !errors.Is(err, ErrMissingCredentials) {
		t.Errorf("err = %v, want ErrMissingCredentials", err)
	}
	if _, err := New(Credentials{Site: "acme", Email: email}); !errors.Is(err, ErrMissingCredentials) {
		t.Errorf("err = %v, want ErrMissingCredentials", err)
	}
}

func TestConnect_ClassicToken(t *testing.T) {
	f := newFakeJira(t, true)
	c, _ := f.client(t, token)
	me, err := c.Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if me.AccountID != "acc-1" || me.DisplayName != "Ana Pop" || me.EmailAddress != email {
		t.Errorf("account = %+v", me)
	}
	if got := f.seen(); !reflect.DeepEqual(got, []string{"GET /site/rest/api/3/myself"}) {
		t.Errorf("requests = %v", got)
	}
}

func TestConnect_ScopedTokenUsesGateway(t *testing.T) {
	f := newFakeJira(t, false)
	c, _ := connected(t, f)
	if _, err := c.Fields(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Fields err = %v; the fake has no route, so a 404 from the gateway was expected", err)
	}
	want := []string{
		"GET /site/rest/api/3/myself",
		"GET /site/_edge/tenant_info",
		"GET /gateway/ex/jira/" + cloudID + "/rest/api/3/myself",
		"GET /gateway/ex/jira/" + cloudID + "/rest/api/3/field",
	}
	if got := f.seen(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v\nwant %v", got, want)
	}
}

func TestConnect_WrongToken(t *testing.T) {
	for _, classic := range []bool{true, false} {
		f := newFakeJira(t, classic)
		c, _ := f.client(t, "wrong")
		if _, err := c.Connect(context.Background()); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("classic=%v: err = %v, want ErrUnauthorized", classic, err)
		}
		if _, err := c.Myself(context.Background()); !errors.Is(err, ErrNotConnected) {
			t.Errorf("classic=%v: after a failed Connect, err = %v, want ErrNotConnected", classic, err)
		}
	}
}

func TestRequest_BeforeConnect(t *testing.T) {
	c, _ := newFakeJira(t, true).client(t, token)
	if _, err := c.Fields(context.Background()); !errors.Is(err, ErrNotConnected) {
		t.Errorf("err = %v, want ErrNotConnected", err)
	}
}

func TestRequest_RetriesWhenRateLimited(t *testing.T) {
	f := newFakeJira(t, true)
	calls := 0
	f.route("GET /rest/api/3/field", func(w http.ResponseWriter, _ *http.Request) {
		calls++
		switch calls {
		case 1:
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.Header().Set("Retry-After", "3600") // capped
			w.WriteHeader(http.StatusTooManyRequests)
		case 3:
			w.WriteHeader(http.StatusServiceUnavailable) // no header: backoff
		default:
			fmt.Fprint(w, `[{"id":"summary","name":"Summary"}]`)
		}
	})
	c, waits := connected(t, f)
	fields, err := c.Fields(context.Background())
	if err != nil || len(fields) != 1 {
		t.Fatalf("Fields = %v, %v", fields, err)
	}
	if len(*waits) != 3 || (*waits)[0] != 7*time.Second || (*waits)[1] != maxRetryWait ||
		(*waits)[2] < 4*time.Second || (*waits)[2] > 5*time.Second {
		t.Errorf("waits = %v, want [7s 1m0s 4s..5s]", *waits)
	}
}

func TestRequest_GivesUp(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/field", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})
	c, waits := connected(t, f)
	_, err := c.Fields(context.Background())
	var jerr *Error
	if !errors.As(err, &jerr) || jerr.Status != http.StatusTooManyRequests {
		t.Fatalf("err = %v, want a 429 *Error", err)
	}
	if len(*waits) != maxAttempts-1 {
		t.Errorf("waited %d times, want %d", len(*waits), maxAttempts-1)
	}
}

func TestRequest_StopsWhenCancelled(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/field", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	c, _ := connected(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	c.sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	if _, err := c.Fields(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestRequest_ErrorMessages(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/project/NOPE", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"errorMessages":["No project could be found with key 'NOPE'."],"errors":{"b":"two","a":"one"}}`)
	})
	c, _ := connected(t, f)
	_, err := c.Project(context.Background(), "NOPE")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	want := "atlassian: HTTP 404: No project could be found with key 'NOPE'.; a: one; b: two"
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestRequest_DoesNotFollowRedirects(t *testing.T) {
	elsewhere := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/field", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	})
	c, _ := connected(t, f)
	var jerr *Error
	if _, err := c.Fields(context.Background()); !errors.As(err, &jerr) || jerr.Status != http.StatusFound {
		t.Errorf("err = %v, want a 302 *Error", err)
	}
	if elsewhere != 0 {
		t.Error("the client followed the redirect, taking the credentials to another host")
	}
}

func TestRequest_ResponseTooLarge(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/field", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[`+strings.Repeat(`{"id":"x"},`, 100)+`{"id":"x"}]`)
	})
	c, _ := connected(t, f)
	c.maxResponseBytes = 100
	if _, err := c.Fields(context.Background()); !errors.Is(err, ErrResponseTooLarge) {
		t.Errorf("err = %v, want ErrResponseTooLarge", err)
	}
}

func TestProjectAndSchema(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/project/OPS", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"id":"10000","key":"OPS","name":"Operations","simplified":true,"issueTypes":[
			{"id":"1","name":"Epic","hierarchyLevel":1},{"id":"2","name":"Task","hierarchyLevel":0},
			{"id":"3","name":"Subtask","subtask":true,"hierarchyLevel":-1}]}`)
	})
	f.route("GET /rest/api/3/project/OPS/statuses", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":"2","name":"Task","statuses":[{"id":"10","name":"To Do","statusCategory":{"key":"new"}},{"id":"11","name":"Done","statusCategory":{"key":"done"}}]}]`)
	})
	f.route("GET /rest/api/3/priority/search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("projectId") != "10000" {
			t.Errorf("priorities asked for project %q", r.URL.Query().Get("projectId"))
		}
		if r.URL.Query().Get("startAt") == "0" {
			fmt.Fprint(w, `{"values":[{"id":"1","name":"Highest"},{"id":"2","name":"High"}],"isLast":false}`)
			return
		}
		fmt.Fprint(w, `{"values":[{"id":"3","name":"Medium"}],"isLast":true}`)
	})
	f.route("GET /rest/api/3/field", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":"customfield_10020","name":"Sprint","custom":true,"schema":{"type":"array","items":"json","custom":"`+SprintFieldType+`"}}]`)
	})
	c, _ := connected(t, f)
	ctx := context.Background()

	p, err := c.Project(ctx, "OPS")
	if err != nil || p.ID != "10000" || !p.Simplified || len(p.IssueTypes) != 3 || p.IssueTypes[2].HierarchyLevel != -1 || !p.IssueTypes[2].Subtask {
		t.Errorf("Project = %+v, %v", p, err)
	}
	statuses, err := c.ProjectStatuses(ctx, "OPS")
	if err != nil || len(statuses) != 1 || statuses[0].Statuses[1].StatusCategory.Key != "done" {
		t.Errorf("ProjectStatuses = %+v, %v", statuses, err)
	}
	priorities, err := c.Priorities(ctx, p.ID)
	if err != nil || len(priorities) != 3 || priorities[2].Name != "Medium" {
		t.Errorf("Priorities = %+v, %v", priorities, err)
	}
	fields, err := c.Fields(ctx)
	if err != nil || len(fields) != 1 || fields[0].Schema.Custom != SprintFieldType {
		t.Errorf("Fields = %+v, %v", fields, err)
	}
}

func TestProjectKeyIsChecked(t *testing.T) {
	c, _ := connected(t, newFakeJira(t, true))
	for _, key := range []string{"", "ops", "OPS/../../admin", `OPS" OR project = "HR`, "1OPS"} {
		if _, err := c.Project(context.Background(), key); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("Project(%q) err = %v, want the key refused", key, err)
		}
		if _, err := c.ProjectIssueIDs(context.Background(), key, ""); err == nil {
			t.Errorf("ProjectIssueIDs(%q) was not refused", key)
		}
	}
}

func TestProjectIssueIDs(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("POST /rest/api/3/search/jql", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			JQL           string   `json:"jql"`
			Fields        []string `json:"fields"`
			NextPageToken string   `json:"nextPageToken"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.JQL != `project = "OPS" ORDER BY key ASC` || !reflect.DeepEqual(body.Fields, []string{"id"}) {
			t.Errorf("search body = %+v", body)
		}
		if body.NextPageToken == "" {
			fmt.Fprint(w, `{"issues":[{"id":"1","key":"OPS-1"},{"id":"2","key":"OPS-2"}],"nextPageToken":"p2","isLast":false}`)
			return
		}
		fmt.Fprint(w, `{"issues":[{"id":"3","key":"OPS-3"}],"nextPageToken":"p3","isLast":true}`)
	})
	c, _ := connected(t, f)
	var ids []IssueRef
	next := ""
	for page := 0; ; page++ {
		got, err := c.ProjectIssueIDs(context.Background(), "OPS", next)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, got.Issues...)
		if next = got.Next; next == "" {
			break
		}
		if page > 2 {
			t.Fatal("listing does not end")
		}
	}
	if !reflect.DeepEqual(ids, []IssueRef{{"1", "OPS-1"}, {"2", "OPS-2"}, {"3", "OPS-3"}}) {
		t.Errorf("ids = %v", ids)
	}
}

const issueJSON = `{"id":"%d","key":"OPS-%d","fields":{
	"summary":"Deploy fails",
	"description":{"type":"doc","version":1,"content":[]},
	"issuetype":{"id":"2","name":"Task","hierarchyLevel":0},
	"status":{"id":"11","name":"Done","statusCategory":{"key":"done"}},
	"priority":{"id":"2","name":"High"},
	"assignee":{"accountId":"acc-1","displayName":"Ana Pop"},
	"reporter":null,
	"parent":{"id":"9","key":"OPS-9"},
	"labels":["infra"],
	"created":"2025-03-04T10:20:30.123+0200",
	"updated":"2025-03-05T08:00:00.000+0000",
	"resolutiondate":null,
	"duedate":"2025-04-01",
	"issuelinks":[{"id":"5","type":{"name":"Blocks","inward":"is blocked by","outward":"blocks"},"outwardIssue":{"id":"7","key":"OPS-7"}}],
	"comment":{"comments":[{"id":"100","author":{"accountId":"acc-1"},"body":{"type":"doc","version":1,"content":[]},"created":"2025-03-04T11:00:00.000+0000","visibility":{"type":"role","value":"Developers"}}],"startAt":0,"maxResults":1,"total":2},
	"attachment":[{"id":"20","filename":"log.txt","mimeType":"text/plain","size":12}],
	"customfield_10020":[{"id":4,"boardId":1,"name":"Sprint 4","state":"closed","startDate":"2025-02-24T09:00:00.000Z","endDate":"2025-03-07T17:00:00.000Z","completeDate":"2025-03-07T16:00:00.000Z"}],
	"customfield_10016":3.5
}}`

func TestIssues(t *testing.T) {
	f := newFakeJira(t, true)
	var batches []int
	refused := map[string]bool{}
	f.route("POST /rest/api/3/issue/bulkfetch", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			IDs    []string `json:"issueIdsOrKeys"`
			Fields []string `json:"fields"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		batches = append(batches, len(body.IDs))
		var issues []string
		var failed []string
		for _, id := range body.IDs {
			switch {
			case id == "250": // deleted: Jira leaves it out of both lists
				continue
			case id == "120" && !refused[id]: // did not fit in the first response
				refused[id] = true
				failed = append(failed, `{"id":"120","errorMessage":"Payload too large"}`)
				continue
			case id == "121":
				failed = append(failed, `{"id":"121","errorMessage":"Try again"}`)
				continue
			}
			n, _ := strconv.Atoi(id)
			issues = append(issues, fmt.Sprintf(issueJSON, n, n))
		}
		fmt.Fprintf(w, `{"issues":[%s],"issueErrors":[%s]}`, strings.Join(issues, ","), strings.Join(failed, ","))
	})
	c, waits := connected(t, f)
	ids := make([]string, 250)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	issues, failed, err := c.Issues(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	// The two that failed are asked for again, then the one still failing on
	// its own, with a pause each time nothing came back.
	if want := []int{100, 100, 2, 1, 1, 1, 50}; !reflect.DeepEqual(batches, want) {
		t.Errorf("batches = %v, want %v", batches, want)
	}
	if len(*waits) != 2 {
		t.Errorf("waited %d times, want 2", len(*waits))
	}
	if len(issues) != 248 || !reflect.DeepEqual(failed, []IssueError{{ID: "121", Message: "Try again"}}) {
		t.Fatalf("got %d issues, failed %+v", len(issues), failed)
	}

	got := issues[0]
	fields := got.Fields
	if got.ID != "1" || got.Key != "OPS-1" || fields.Summary != "Deploy fails" || fields.IssueType.Name != "Task" ||
		fields.Status.StatusCategory.Key != "done" || fields.Priority.Name != "High" || fields.Assignee.AccountID != "acc-1" ||
		fields.Reporter != nil || fields.Parent.Key != "OPS-9" || !reflect.DeepEqual(fields.Labels, []string{"infra"}) {
		t.Errorf("fields = %+v", fields)
	}
	if want := time.Date(2025, 3, 4, 8, 20, 30, 123e6, time.UTC); !fields.Created.Equal(want) {
		t.Errorf("created = %v, want %v", fields.Created, want)
	}
	if !fields.Resolved.IsZero() || fields.DueDate.Format(time.DateOnly) != "2025-04-01" {
		t.Errorf("resolved = %v, due = %v", fields.Resolved, fields.DueDate)
	}
	if string(fields.Description) != `{"type":"doc","version":1,"content":[]}` {
		t.Errorf("description = %s", fields.Description)
	}
	if l := fields.IssueLinks[0]; l.Type.Outward != "blocks" || l.OutwardIssue.Key != "OPS-7" || l.InwardIssue != nil {
		t.Errorf("link = %+v", l)
	}
	if cm := fields.Comment; cm.Total != 2 || cm.Comments[0].Visibility.Value != "Developers" {
		t.Errorf("comments = %+v", cm)
	}
	if a := fields.Attachments[0]; a.Filename != "log.txt" || a.Size != 12 {
		t.Errorf("attachment = %+v", a)
	}

	if string(got.Raw["customfield_10016"]) != "3.5" {
		t.Errorf("raw story points = %s", got.Raw["customfield_10016"])
	}
	sprints, err := ParseSprints(got.Raw["customfield_10020"])
	if err != nil || len(sprints) != 1 || sprints[0].Name != "Sprint 4" || sprints[0].State != "closed" ||
		sprints[0].EndDate.Format(time.RFC3339) != "2025-03-07T17:00:00Z" {
		t.Errorf("sprints = %+v, %v", sprints, err)
	}
	if sprints, err := ParseSprints(nil); sprints != nil || err != nil {
		t.Errorf("ParseSprints(nil) = %v, %v", sprints, err)
	}
}

func TestComments(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/issue/1/comment", func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
		if r.URL.Query().Get("orderBy") != "created" {
			t.Error("comments are not asked for oldest first")
		}
		var page []string
		for i := start; i < min(start+2, 5); i++ {
			page = append(page, fmt.Sprintf(`{"id":"%d","created":"2025-01-0%dT00:00:00.000+0000"}`, i, i+1))
		}
		fmt.Fprintf(w, `{"comments":[%s],"startAt":%d,"maxResults":2,"total":5}`, strings.Join(page, ","), start)
	})
	c, _ := connected(t, f)
	comments, err := c.Comments(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, cm := range comments {
		got = append(got, cm.ID)
	}
	if !reflect.DeepEqual(got, []string{"0", "1", "2", "3", "4"}) {
		t.Errorf("comment ids = %v", got)
	}
}

func TestUser(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/user", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("accountId") != "acc 2" {
			t.Errorf("accountId = %q", r.URL.Query().Get("accountId"))
		}
		fmt.Fprint(w, `{"accountId":"acc 2","displayName":"Bo","emailAddress":"bo@example.com"}`)
	})
	c, _ := connected(t, f)
	u, err := c.User(context.Background(), "acc 2")
	if err != nil || u.DisplayName != "Bo" || u.EmailAddress != "bo@example.com" {
		t.Errorf("User = %+v, %v", u, err)
	}
}

func TestProjectUsers(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/user/assignable/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("project") != "OPS" || q.Get("maxResults") != "100" {
			t.Errorf("query = %v", q)
		}
		start, _ := strconv.Atoi(q.Get("startAt"))
		// Short pages, as Jira sends when it filters people out.
		var page []string
		for i := start; i < min(start+3, 7); i++ {
			page = append(page, fmt.Sprintf(`{"accountId":"a%d","displayName":"P%d"}`, i, i))
		}
		fmt.Fprintf(w, `[%s]`, strings.Join(page, ","))
	})
	c, _ := connected(t, f)
	users, err := c.ProjectUsers(context.Background(), "OPS")
	if err != nil || len(users) != 7 || users[6].AccountID != "a6" {
		t.Fatalf("ProjectUsers = %+v, %v", users, err)
	}
	if _, err := c.ProjectUsers(context.Background(), "OPS&x=1"); err == nil {
		t.Error("a bad key was sent")
	}
}

func TestTime(t *testing.T) {
	for in, want := range map[string]string{
		`"2025-03-04T10:20:30.123+0200"`: "2025-03-04T08:20:30.123Z",
		`"2025-03-04T10:20:30+0200"`:     "2025-03-04T08:20:30Z",
		`"2025-03-04T10:20:30.5Z"`:       "2025-03-04T10:20:30.5Z",
		`"2025-03-04"`:                   "2025-03-04T00:00:00Z",
		`null`:                           "0001-01-01T00:00:00Z",
		`""`:                             "0001-01-01T00:00:00Z",
	} {
		var tm Time
		if err := json.Unmarshal([]byte(in), &tm); err != nil || tm.UTC().Format(time.RFC3339Nano) != want {
			t.Errorf("Time(%s) = %v, %v; want %s", in, tm, err, want)
		}
	}
	var tm Time
	if err := json.Unmarshal([]byte(`"yesterday"`), &tm); err == nil {
		t.Error("an unknown layout was accepted")
	}
}

func TestBackoff(t *testing.T) {
	for attempt, base := range map[int]time.Duration{1: time.Second, 3: 4 * time.Second, 9: 30 * time.Second} {
		if d := backoff(attempt); d < base || d > base+base/4 {
			t.Errorf("backoff(%d) = %v, want %v..%v", attempt, d, base, base+base/4)
		}
	}
}

func TestRequest_Unreachable(t *testing.T) {
	f := newFakeJira(t, true)
	c, waits := connected(t, f)
	f.Close()
	_, err := c.Comments(context.Background(), "1")
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
	if err != nil && strings.Contains(err.Error(), "?") {
		t.Errorf("err = %v, want no query string", err)
	}
	if len(*waits) != maxAttempts-1 {
		t.Errorf("waited %d times, want %d", len(*waits), maxAttempts-1)
	}
}
