// Command gitstandin is a Git provider plugin with no platform behind it, for
// apps/e2e/tests/cli/git.spec.ts. It answers every operation of the provider
// SPI from memory, so linking a repository and working with its pull requests,
// issues and checks can be tried on a test stack that reaches no Git host.
//
// What it is told is kept, so a later read shows it: a label added to an issue
// is on the issue, a resolved thread is resolved. Nothing survives a restart,
// and there is one instance (the manifest asks for no concurrency).
//
// Build it with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o backend.wasm ./test/e2e/testdata/gitstandin
package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unsafe"

	git "github.com/Paca-AI/api/internal/platform/gitprovider"
)

const host = "git.example.test"

// The arena is the module's memory for what the host passes in and reads back.
var (
	arena  [8 * 1024 * 1024]byte
	offset uint32
)

//go:wasmexport paca_malloc
func malloc(size uint32) uint32 {
	ptr := uint32(uintptr(unsafe.Pointer(&arena[0]))) + offset
	offset += size
	return ptr
}

//go:wasmexport ResetAllocator
func resetAllocator() { offset = 0 }

func bytesAt(ptr, length uint32) []byte {
	if length == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), int(length))
}

//go:wasmexport HandleRequest
func handleRequest(ptr, length uint32) uint64 {
	var req struct {
		Path string `json:"path"`
		Body []byte `json:"body"`
	}
	_ = json.Unmarshal(bytesAt(ptr, length), &req)

	envelope := git.Envelope{OK: true}
	result, err := answer(strings.TrimPrefix(req.Path, git.RoutePrefix+"/"), req.Body)
	if err == nil {
		envelope.Result, err = marshal(result)
	}
	if err != nil {
		envelope = git.Envelope{Error: err}
	}
	body, _ := json.Marshal(envelope)
	response, _ := json.Marshal(map[string]any{"status": 200, "body": body})

	out := malloc(uint32(len(response)))
	copy(bytesAt(out, uint32(len(response))), response)
	return uint64(out)<<32 | uint64(len(response))
}

func marshal(v any) (json.RawMessage, *git.Error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, git.Errorf(git.CodeInternal, "encode: %v", err)
	}
	return raw, nil
}

// What it has been told, keyed by repository and then by number or thread.
var (
	labels    = map[string][]string{}
	assignees = map[string][]string{}
	reviewers = map[string][]string{}
	comments  = map[string][]git.Comment{}
	replies   = map[string][]git.Comment{}
	resolved  = map[string]bool{}
	reviews   = map[string][]git.Review{}
	requests  = map[string]*git.ChangeRequest{}
	branches  = map[string]bool{}
	rerun     = map[string]bool{}
	opened    int
)

// on decodes the request and runs do on it.
func on[Req any](body []byte, do func(Req) (any, *git.Error)) (any, *git.Error) {
	var req Req
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, git.Errorf(git.CodeValidation, "unreadable request: %v", err)
	}
	return do(req)
}

func key(t git.Target, parts ...string) string {
	return t.Repo.FullPath + "#" + strings.Join(parts, "#")
}

func subject(t git.Target, s git.SubjectRef) string {
	return key(t, string(s.Kind), s.Number)
}

func changeRequest(t git.Target, number string) *git.ChangeRequest {
	k := key(t, number)
	if requests[k] == nil {
		requests[k] = &git.ChangeRequest{
			Number: number, Title: "Stand-in change " + number, State: git.CROpen, Author: "dev",
			Head: git.Branch{Ref: "feature", SHA: "abc1234"}, Base: git.Branch{Ref: "main"},
			URL: "https://" + host + "/" + t.Repo.FullPath + "/changes/" + number,
		}
	}
	cr := *requests[k]
	cr.Labels = labels[key(t, string(git.SubjectChangeRequest), number)]
	cr.Reviewers = reviewers[key(t, string(git.SubjectChangeRequest), number)]
	return &cr
}

func issue(t git.Target, number, state string) git.Issue {
	k := key(t, string(git.SubjectIssue), number)
	return git.Issue{
		Number: number, Title: "Stand-in issue " + number, State: state, Author: "dev",
		URL:    "https://" + host + "/" + t.Repo.FullPath + "/issues/" + number,
		Labels: labels[k], Assignees: assignees[k],
	}
}

func repository(path string) git.Repository {
	path = strings.TrimSuffix(strings.TrimPrefix(path, "https://"+host+"/"), ".git")
	return git.Repository{Ref: git.RepoRef{
		Host: host, FullPath: path, ExternalID: "ext-" + path, DefaultBranch: "main",
		CloneURL: "https://" + host + "/" + path + ".git",
	}, Private: true}
}

func info() git.Info {
	return git.Info{
		SPIVersion: git.SPIVersion, ID: "com.paca.e2e-git", DisplayName: "Stand-in Git",
		Hosts: []string{host},
		Terms: git.Terms{ChangeRequest: "Pull request", ChangeRequestPlural: "Pull requests", Repository: "Repository"},
		Capabilities: git.Capabilities{
			IdentityKinds: []git.IdentityKind{git.IdentityApp}, CredentialModel: git.CredentialEphemeral,
			WebhookScope: git.WebhookRepo, StatusKind: git.StatusComment, Triggers: git.AllTriggerKinds,
			MultipleIdentities: true, IssueList: true, ReviewList: true, ResolveThreads: true, FileRead: true,
			CodeSearch: true, Labels: true, ReviewerRequests: true, Assignees: true, Merge: true, RerunChecks: true,
			WebhookManagement: true, IdentityDeletion: true, IdentityDescription: true, Branches: true,
			AccessGrants: true, BatchReview: true, DraftChangeRequests: true,
		},
	}
}

func answer(op string, body []byte) (any, *git.Error) {
	switch op {
	case "describe":
		return info(), nil

	case "begin_identity_setup":
		return on(body, func(r git.BeginSetupRequest) (any, *git.Error) {
			// The webhook URL ends in a key of this setup only.
			state := "setup-" + r.WebhookURL[strings.LastIndex(r.WebhookURL, "/")+1:]
			return git.SetupStep{Kind: git.StepRedirect, State: state, URL: "https://" + host + "/setup?for=" + r.AgentName}, nil
		})
	case "complete_identity_setup":
		return on(body, func(r git.CompleteSetupRequest) (any, *git.Error) {
			return git.Identity{
				Ref:  git.IdentityRef{ID: "identity-" + r.State, Handle: "stand-in-bot"},
				Host: r.Host, Kind: git.IdentityApp, DisplayName: r.Params["name"],
			}, nil
		})
	case "describe_identity":
		return on(body, func(r git.DescribeIdentityRequest) (any, *git.Error) {
			return git.Identity{Ref: r.Identity, Host: host, Kind: git.IdentityApp, DisplayName: "Stand-in"}, nil
		})
	case "delete_identity", "remove_webhook", "react":
		return git.Empty{}, nil
	case "begin_access_grant":
		return on(body, func(r git.BeginAccessRequest) (any, *git.Error) {
			return git.SetupStep{
				Kind: git.StepRedirect, State: "access-" + r.Identity.ID + "-" + r.Owner,
				URL: "https://" + host + "/grant?owner=" + r.Owner,
			}, nil
		})
	case "complete_access_grant":
		return on(body, func(r git.CompleteAccessRequest) (any, *git.Error) {
			return git.AccessGrant{Owner: r.Params["owner"]}, nil
		})

	case "list_repositories":
		return on(body, func(r git.ListReposRequest) (any, *git.Error) {
			name := r.Query
			if name == "" {
				name = "widgets"
			}
			return git.RepositoryPage{Items: []git.Repository{repository("stand-in/" + name)}}, nil
		})
	case "resolve_repository":
		return on(body, func(r git.ResolveRepoRequest) (any, *git.Error) {
			return git.ResolvedRepository{Repository: repository(r.PathOrURL), Identity: r.Candidates[0]}, nil
		})
	case "mint_credential":
		return on(body, func(r git.MintRequest) (any, *git.Error) {
			return git.Credential{Username: "stand-in", Secret: "secret-to-" + string(r.Access)}, nil
		})
	case "get_actor_permission":
		return git.PermissionAdmin, nil
	case "get_branch_protection":
		return git.BranchProtection{}, nil
	case "ensure_webhook":
		return git.WebhookRef{ID: "hook"}, nil
	case "verify_and_parse_webhook":
		return []git.Event{}, nil
	case "set_status":
		return git.StatusResult{StatusRef: "status"}, nil

	case "get_branch":
		return on(body, func(r git.GetBranchRequest) (any, *git.Error) {
			if r.Name != "main" && !branches[key(r.Target, r.Name)] {
				return nil, git.Errorf(git.CodeNotFound, "no branch %s", r.Name)
			}
			return git.BranchInfo{Name: r.Name, SHA: "abc1234"}, nil
		})
	case "create_branch":
		return on(body, func(r git.CreateBranchRequest) (any, *git.Error) {
			branches[key(r.Target, r.Name)] = true
			return git.BranchInfo{Name: r.Name, SHA: "abc1234"}, nil
		})

	case "open_change_request":
		return on(body, func(r git.OpenCRRequest) (any, *git.Error) {
			opened++
			number := fmt.Sprint(100 + opened)
			cr := changeRequest(r.Target, number)
			cr.Title, cr.Body, cr.Draft = r.Title, r.Body, r.Draft
			cr.Head.Ref, cr.Base.Ref = r.Head, r.Base
			requests[key(r.Target, number)] = cr
			labels[key(r.Target, string(git.SubjectChangeRequest), number)] = r.Labels
			reviewers[key(r.Target, string(git.SubjectChangeRequest), number)] = r.Reviewers
			return *changeRequest(r.Target, number), nil
		})
	case "get_change_request":
		return on(body, func(r git.CRRequest) (any, *git.Error) {
			return *changeRequest(r.Target, r.Number), nil
		})
	case "update_change_request":
		return on(body, func(r git.UpdateCRRequest) (any, *git.Error) {
			cr := changeRequest(r.Target, r.Number)
			if r.Title != nil {
				cr.Title = *r.Title
			}
			if r.Body != nil {
				cr.Body = *r.Body
			}
			if r.Draft != nil {
				cr.Draft = *r.Draft
			}
			if r.State != nil {
				cr.State = *r.State
			}
			requests[key(r.Target, r.Number)] = cr
			return *cr, nil
		})
	case "merge_change_request":
		return on(body, func(r git.MergeRequest) (any, *git.Error) {
			cr := changeRequest(r.Target, r.Number)
			if r.ExpectedHeadSHA != cr.Head.SHA {
				return nil, git.Errorf(git.CodeConflict, "the head moved")
			}
			cr.State = git.CRMerged
			requests[key(r.Target, r.Number)] = cr
			return git.MergeResult{SHA: "merged-by-" + r.Method}, nil
		})
	case "list_changed_files":
		return on(body, func(r git.PagedCRRequest) (any, *git.Error) {
			return git.ChangedFilePage{Items: []git.ChangedFile{{Path: "src/main.go", Status: "modified", Additions: 2, Deletions: 1}}}, nil
		})
	case "get_diff":
		return on(body, func(r git.DiffRequest) (any, *git.Error) {
			path := r.Path
			if path == "" {
				path = "src/main.go"
			}
			return git.Diff{Text: "diff --git a/" + path + " b/" + path + "\n+stand-in\n"}, nil
		})
	case "list_threads":
		return on(body, func(r git.PagedCRRequest) (any, *git.Error) {
			thread := key(r.Target, r.Number, "thread-1")
			first := git.Comment{ID: "thread-1-comment", Author: "dev", AuthorKind: git.ActorUser, Body: "Why this?"}
			return git.ThreadPage{Items: []git.Thread{{
				ID: "thread-1", Path: "src/main.go", Line: 3, Resolved: resolved[thread],
				Comments: append([]git.Comment{first}, replies[thread]...),
			}}}, nil
		})
	case "reply_thread":
		return on(body, func(r git.ReplyThreadRequest) (any, *git.Error) {
			thread := key(r.Target, r.Number, r.ThreadID)
			id := fmt.Sprintf("reply-%d", len(replies[thread])+1)
			replies[thread] = append(replies[thread], git.Comment{ID: id, Author: "stand-in-bot", AuthorKind: git.ActorBot, Body: r.Body})
			return git.CommentResult{ID: id}, nil
		})
	case "resolve_thread":
		return on(body, func(r git.ResolveThreadRequest) (any, *git.Error) {
			resolved[key(r.Target, r.Number, r.ThreadID)] = r.Resolved
			return git.Empty{}, nil
		})
	case "list_reviews":
		return on(body, func(r git.PagedCRRequest) (any, *git.Error) {
			return git.ReviewPage{Items: slices.Clone(reviews[key(r.Target, r.Number)])}, nil
		})
	case "submit_review":
		return on(body, func(r git.SubmitReviewRequest) (any, *git.Error) {
			k := key(r.Target, r.Number)
			id := fmt.Sprintf("review-%d", len(reviews[k])+1)
			reviews[k] = append(reviews[k], git.Review{
				ID: id, Author: "stand-in-bot", AuthorKind: git.ActorBot, State: string(r.Verdict),
				Body: r.Summary, CommitSHA: r.HeadSHA,
			})
			return git.ReviewResult{ID: id, Posted: len(r.Comments)}, nil
		})

	case "list_comments":
		return on(body, func(r git.ListCommentsRequest) (any, *git.Error) {
			return git.CommentPage{Items: slices.Clone(comments[subject(r.Target, r.Subject)])}, nil
		})
	case "comment":
		return on(body, func(r git.CommentRequest) (any, *git.Error) {
			k := subject(r.Target, r.Subject)
			id := fmt.Sprintf("comment-%d", len(comments[k])+1)
			comments[k] = append(comments[k], git.Comment{ID: id, Author: "stand-in-bot", AuthorKind: git.ActorBot, Body: r.Body})
			return git.CommentResult{ID: id}, nil
		})
	case "add_labels":
		return on(body, func(r git.LabelsRequest) (any, *git.Error) {
			k := subject(r.Target, r.Subject)
			labels[k] = append(labels[k], r.Labels...)
			return git.Empty{}, nil
		})
	case "set_assignees":
		return on(body, func(r git.PeopleRequest) (any, *git.Error) {
			assignees[subject(r.Target, r.Subject)] = r.Logins
			return git.Empty{}, nil
		})
	case "request_reviewers":
		return on(body, func(r git.PeopleRequest) (any, *git.Error) {
			reviewers[subject(r.Target, r.Subject)] = r.Logins
			return git.Empty{}, nil
		})

	case "list_issues":
		return on(body, func(r git.ListIssuesRequest) (any, *git.Error) {
			if r.State == "closed" {
				return git.IssuePage{Items: []git.Issue{issue(r.Target, "2", "closed")}}, nil
			}
			return git.IssuePage{Items: []git.Issue{issue(r.Target, "1", "open")}}, nil
		})
	case "get_issue":
		return on(body, func(r git.IssueRequest) (any, *git.Error) {
			return issue(r.Target, r.Number, "open"), nil
		})

	case "get_checks":
		return on(body, func(r git.ChecksRequest) (any, *git.Error) {
			state := git.CheckFailure
			if rerun[key(r.Target)] {
				state = git.CheckPending
			}
			return []git.Check{{ID: "check-1", Name: "build", State: state, Required: true}}, nil
		})
	case "get_check_logs":
		return on(body, func(r git.CheckLogsRequest) (any, *git.Error) {
			return git.Logs{Text: "the log of " + r.CheckID}, nil
		})
	case "rerun_checks":
		return on(body, func(r git.RerunRequest) (any, *git.Error) {
			rerun[key(r.Target)] = true
			return git.Empty{}, nil
		})

	case "get_file":
		return on(body, func(r git.FileRequest) (any, *git.Error) {
			return git.File{Path: r.Path, Content: []byte("contents of " + r.Path + " at " + r.Ref), SHA: "abc1234"}, nil
		})
	case "search_code":
		return on(body, func(r git.CodeSearchRequest) (any, *git.Error) {
			return git.CodeHits{Items: []git.CodeHit{{Path: "src/main.go", Line: 1, Snippet: r.Query}}}, nil
		})
	}
	return nil, git.Errorf(git.CodeUnsupported, "the stand-in has no %s", op)
}

func main() {}
