package iam

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Principal is who is asking: a user or an agent, identified by its
// lowercase UUID string.
type Principal struct {
	Type string // "user" | "agent" | "service_account" (accountdom.Kind)
	ID   string
}

func (p Principal) valid() bool {
	return p.ID != "" && (p.Type == PrincipalUser || p.Type == PrincipalAgent || p.Type == PrincipalServiceAccount)
}

// Store loads a principal's active role grants (parsed policies). A stored
// policy that does not parse must come back as a Grant with a nil Policy,
// which grants nothing, rather than as an error.
//
// Grants belong to the account p.ID names. An implementation must not filter on
// p.Type: the control check looks up another account by id alone, and an empty
// answer there would read as "holds no roles".
type Store interface {
	ListGrants(ctx context.Context, p Principal) ([]Grant, error)
}

// Invalidator is optionally implemented by a Store that caches parsed role
// policies; Authorizer.Invalidate delegates to it.
type Invalidator interface {
	Invalidate(roleIDs ...string)
}

// ErrResourceNotInProject is returned by a loader when the resource does not
// exist or does not belong to the project named in the resource string. The
// Authorizer turns exactly this error into a deny (never into empty
// attributes, which would satisfy negated conditions).
var ErrResourceNotInProject = errors.New("iam: resource not found in project")

// InvalidAttributeError wraps ErrResourceNotInProject to identify which
// caller-supplied attribute failed expansion (for example "task.status_id" or
// "doc.folder_id"). Callers can check errors.Is(err, ErrResourceNotInProject)
// as before, while AuthorizeChange/AuthorizeCreate/AuthorizeBulk expose the
// failing attribute on Result so HTTP middleware can return 400 instead of 403.
type InvalidAttributeError struct {
	Attribute string
	Value     string
}

func (e *InvalidAttributeError) Error() string {
	return fmt.Sprintf("iam: attribute %s not found in project", e.Attribute)
}

func (e *InvalidAttributeError) Unwrap() error { return ErrResourceNotInProject }

func invalidAttrResult(err error) Result {
	var ia *InvalidAttributeError
	if errors.As(err, &ia) {
		return Result{InvalidAttribute: ia.Attribute, InvalidValue: ia.Value}
	}
	return Result{}
}

// AttributeLoader loads condition attributes for one resource kind. Load
// returns values only for the requested keys. projectID is the project from
// the resource string ("" for platform-level resources, which skips the
// project check); a missing resource or one in another project must yield
// ErrResourceNotInProject.
type AttributeLoader interface {
	Kind() string
	Load(ctx context.Context, resourceID, projectID string, keys []string) (map[string][]string, error)
}

// AttributeExpander is optionally implemented by a loader whose attributes
// are derived from one another (a document's ancestor folders follow from its
// folder). AuthorizeChange passes the caller's new attributes through Expand
// so callers only supply the primary attribute. The result must include
// newAttrs' keys, with derived keys filled in.
type AttributeExpander interface {
	Expand(ctx context.Context, resourceID, projectID string, newAttrs map[string][]string) (map[string][]string, error)
}

// AuthzOption customises one Authorize call.
type AuthzOption func(*authzOptions)

type authzOptions struct {
	attrs map[string][]string
}

// WithAttrs supplies attribute values that OVERRIDE loaded ones for the same
// keys. Use it for creates, where the resource does not exist yet and the
// attributes come from the request.
func WithAttrs(attrs map[string][]string) AuthzOption {
	return func(o *authzOptions) { o.attrs = attrs }
}

// Authorizer answers "may principal do action on resource".
type Authorizer struct {
	store  Store
	reg    *Registry
	schema *AttributeSchema

	mu      sync.RWMutex
	loaders map[string]AttributeLoader
}

// NewAuthorizer returns an Authorizer over store.
func NewAuthorizer(store Store, reg *Registry, schema *AttributeSchema) *Authorizer {
	return &Authorizer{store: store, reg: reg, schema: schema, loaders: map[string]AttributeLoader{}}
}

// RegisterLoader registers (or replaces) the loader for l.Kind().
func (a *Authorizer) RegisterLoader(l AttributeLoader) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.loaders[l.Kind()] = l
}

// Invalidate drops cached policies of the given roles (when the store caches).
// Call it after the role update has committed, otherwise a concurrent request
// may re-cache the pre-commit policy.
func (a *Authorizer) Invalidate(roleIDs ...string) {
	if inv, ok := a.store.(Invalidator); ok {
		inv.Invalidate(roleIDs...)
	}
}

// Authorize evaluates one request. An error means the answer is unknown and
// the caller MUST deny. WithAttrs overrides only attributes of the resource's
// own kind (never principal.* or resource.id).
func (a *Authorizer) Authorize(ctx context.Context, p Principal, action, resource string, opts ...AuthzOption) (Result, error) {
	var o authzOptions
	for _, opt := range opts {
		opt(&o)
	}
	if !p.valid() {
		return Result{}, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return Result{}, fmt.Errorf("iam: list grants: %w", err)
	}
	return a.evaluate(ctx, grants, p, action, resource, o.attrs)
}

// AuthorizeThrough is Authorize for a request that also reaches another
// resource: a role that allows resource still does not if one of its Deny
// statements covers through. No Allow on through is needed.
func (a *Authorizer) AuthorizeThrough(ctx context.Context, p Principal, action, resource, through string) (Result, error) {
	if !p.valid() {
		return Result{}, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return Result{}, fmt.Errorf("iam: list grants: %w", err)
	}
	return a.evaluateThrough(ctx, grants, p, action, resource, through, nil)
}

// Query is one action-on-resource question for AuthorizeMany.
type Query struct {
	Action, Resource string
	// Attrs overrides attributes of the resource's own kind, as WithAttrs does.
	Attrs map[string][]string
	// Through names a resource also reached, as AuthorizeThrough does; "" for
	// none.
	Through string
}

// AuthorizeMany answers several Authorize questions for one principal,
// fetching the principal's grants once. The results are in query order. As
// with Authorize, an error means the answers are unknown and the caller MUST
// deny.
func (a *Authorizer) AuthorizeMany(ctx context.Context, p Principal, queries []Query) ([]Result, error) {
	out := make([]Result, len(queries))
	if !p.valid() {
		return out, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("iam: list grants: %w", err)
	}
	for i, q := range queries {
		if q.Through != "" {
			out[i], err = a.evaluateThrough(ctx, grants, p, q.Action, q.Resource, q.Through, q.Attrs)
		} else {
			out[i], err = a.evaluate(ctx, grants, p, q.Action, q.Resource, q.Attrs)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AuthorizeChange authorizes an update that may change attributes: it must be
// allowed against the current (loaded) state AND against the state with
// newAttrs overlaid. If the kind's loader implements AttributeExpander, newAttrs
// is expanded first (e.g. doc.folder_id -> doc.ancestor_folder_ids). Grants are
// fetched once for both evaluations.
func (a *Authorizer) AuthorizeChange(ctx context.Context, p Principal, action, resource string, newAttrs map[string][]string) (Result, error) {
	if !p.valid() {
		return Result{}, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return Result{}, fmt.Errorf("iam: list grants: %w", err)
	}
	old, err := a.evaluate(ctx, grants, p, action, resource, nil)
	if err != nil || !old.Allowed {
		return old, err
	}
	if kind, id, proj := ParseResource(resource); kind != "" && id != "" && id != "*" {
		if l, ok := a.loader(kind); ok {
			if ex, ok := l.(AttributeExpander); ok {
				newAttrs, err = ex.Expand(ctx, id, proj, newAttrs)
				if errors.Is(err, ErrResourceNotInProject) {
					return invalidAttrResult(err), nil
				}
				if err != nil {
					return Result{}, fmt.Errorf("iam: expand %s attributes: %w", kind, err)
				}
			}
		}
	}
	return a.evaluate(ctx, grants, p, action, resource, newAttrs)
}

// AuthorizeCreate authorizes creating a resource: resource names the kind's
// collection ("project/<P>/task/*"), because the resource does not exist yet,
// and attrs are the attributes the request would give it. Derived attributes
// (a document's ancestor folders) are filled in through the kind's loader.
// An attribute the request leaves out is absent, so a role limited to
// "tasks in Sprint 5" cannot create a task that is in no sprint.
func (a *Authorizer) AuthorizeCreate(ctx context.Context, p Principal, action, resource string, attrs map[string][]string) (Result, error) {
	if !p.valid() {
		return Result{}, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return Result{}, fmt.Errorf("iam: list grants: %w", err)
	}
	if !PossiblyAllowed(grants, action, resource) {
		return Result{}, nil
	}
	if kind, _, proj := ParseResource(resource); kind != "" {
		if l, ok := a.loader(kind); ok {
			if ex, ok := l.(AttributeExpander); ok {
				attrs, err = ex.Expand(ctx, "", proj, attrs)
				if errors.Is(err, ErrResourceNotInProject) {
					return invalidAttrResult(err), nil
				}
				if err != nil {
					return Result{}, fmt.Errorf("iam: expand %s attributes: %w", kind, err)
				}
			}
		}
	}
	return a.evaluate(ctx, grants, p, action, resource, attrs)
}

// ResourceAttributes loads the named attributes of one existing resource
// through its kind's loader. A request that changes an attribute relative to
// its current value (adding assignees rather than replacing them) reads it here
// to state the value after the change for AuthorizeChange. A resource outside
// its project is ErrResourceNotInProject.
func (a *Authorizer) ResourceAttributes(ctx context.Context, resource string, keys ...string) (map[string][]string, error) {
	kind, id, projectID := ParseResource(resource)
	if kind == "" || id == "" || id == "*" {
		return nil, fmt.Errorf("iam: %q names no single resource", resource)
	}
	l, ok := a.loader(kind)
	if !ok {
		return nil, fmt.Errorf("iam: no attribute loader registered for kind %q", kind)
	}
	return l.Load(ctx, id, projectID, keys)
}

func (a *Authorizer) loader(kind string) (AttributeLoader, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	l, ok := a.loaders[kind]
	return l, ok
}

// evaluate runs Evaluate over already-fetched grants.
func (a *Authorizer) evaluate(ctx context.Context, grants []Grant, p Principal, action, resource string, over map[string][]string) (Result, error) {
	req, found, err := a.request(ctx, grants, p, action, resource, over)
	if err != nil || !found {
		return Result{}, err // a resource not found is a deny, not an error
	}
	return Evaluate(grants, req), nil
}

// evaluateThrough is evaluate for a request that also reaches through.
func (a *Authorizer) evaluateThrough(ctx context.Context, grants []Grant, p Principal, action, resource, through string, over map[string][]string) (Result, error) {
	req, found, err := a.request(ctx, grants, p, action, resource, over)
	if err != nil || !found {
		return Result{}, err
	}
	other, found, err := a.request(ctx, grants, p, action, through, nil)
	if err != nil || !found {
		return Result{}, err
	}
	req.Through = &Through{Resource: through, Attrs: other.Attrs}
	return Evaluate(grants, req), nil
}

// request builds the question about resource, loading exactly the referenced
// attributes of its kind that are not overridden. found is false when the
// loader reports ErrResourceNotInProject.
func (a *Authorizer) request(ctx context.Context, grants []Grant, p Principal, action, resource string, over map[string][]string) (req Request, found bool, err error) {
	kind, id, projectID := ParseResource(resource)
	attrs := map[string][]string{
		"principal.id":   {p.ID},
		"principal.type": {p.Type},
	}
	loadable := id != "" && id != "*"
	if loadable {
		attrs["resource.id"] = []string{id}
	}
	if kind != "" && loadable {
		var need []string
		for key := range ReferencedConditionKeys(grants) {
			def, ok := a.schema.Lookup(key)
			if !ok || def.ResourceKind == "" || def.ResourceKind != kind {
				continue
			}
			if _, overridden := over[key]; overridden {
				continue // (an override only ever applies to own-kind keys, as need is)
			}
			need = append(need, key)
		}
		if len(need) > 0 {
			l, ok := a.loader(kind)
			if !ok {
				return Request{}, false, fmt.Errorf("iam: no attribute loader registered for kind %q", kind)
			}
			loaded, err := l.Load(ctx, id, projectID, need)
			if errors.Is(err, ErrResourceNotInProject) {
				return Request{}, false, nil
			}
			if err != nil {
				return Request{}, false, fmt.Errorf("iam: load %s attributes: %w", kind, err)
			}
			for _, k := range need {
				if v, ok := loaded[k]; ok {
					attrs[k] = v
				}
			}
		}
	}
	for k, v := range over {
		// Only the resource's own kind's attributes may be overridden; a
		// forwarded request map must never set principal.* or resource.id.
		if def, ok := a.schema.Lookup(k); ok && def.ResourceKind != "" && def.ResourceKind == kind {
			attrs[k] = v
		}
	}
	return Request{Action: action, Resource: resource, Attrs: attrs}, true, nil
}

// ListScope compiles the principal's grants into a predicate over the
// resources of kind in projectID that action is allowed on. The repository
// applies it inside the list query, so filtering happens before pagination,
// counts and sums rather than after. An error means the scope is unknown and
// the caller MUST deny.
func (a *Authorizer) ListScope(ctx context.Context, p Principal, action, projectID, kind string) (*Node, error) {
	if !p.valid() {
		return False(), nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("iam: list grants: %w", err)
	}
	return CompileScope(grants, p, action, projectID, kind, a.schema), nil
}

// ListScopeThrough is ListScope for resources that each reach one of another
// kind, as AuthorizeThrough judges them (see CompileScopeThrough).
func (a *Authorizer) ListScopeThrough(ctx context.Context, p Principal, action, projectID, kind, through string, keys map[string]string) (*Node, error) {
	if !p.valid() {
		return False(), nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("iam: list grants: %w", err)
	}
	return CompileScopeThrough(grants, p, action, projectID, kind, through, keys, a.schema), nil
}

// ListPlatformScope is ListScope for the platform resources "<kind>/<id>",
// which belong to no project.
func (a *Authorizer) ListPlatformScope(ctx context.Context, p Principal, action, kind string) (*Node, error) {
	if !p.valid() {
		return False(), nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("iam: list grants: %w", err)
	}
	return CompilePlatformScope(grants, p, action, kind, a.schema), nil
}

// ListScopes is ListScope for a list that spans projects: one scope per entry
// of projectIDs, compiled from a single fetch of the principal's grants. An
// error means the scopes are unknown and the caller MUST deny.
func (a *Authorizer) ListScopes(ctx context.Context, p Principal, action string, projectIDs []string, kind string) (map[string]*Node, error) {
	out := make(map[string]*Node, len(projectIDs))
	if !p.valid() {
		for _, id := range projectIDs {
			out[id] = False()
		}
		return out, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("iam: list grants: %w", err)
	}
	for _, id := range projectIDs {
		out[id] = CompileScope(grants, p, action, id, kind, a.schema)
	}
	return out, nil
}

// EffectiveActions returns the registered actions the principal may perform
// on project/<projectID>, or, when projectID is "", the platform actions
// (those with a PlatformRootFor) on their platform root resource and each
// plugin's own actions on plugin/<pluginID>.
func (a *Authorizer) EffectiveActions(ctx context.Context, p Principal, projectID string) ([]string, error) {
	if !p.valid() {
		return nil, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("iam: list grants: %w", err)
	}
	var out []string
	for _, action := range a.reg.Actions() {
		resource := "project/" + projectID
		if projectID == "" {
			if resource = PlatformRootFor(action); resource == "" {
				// A plugin's own action has no platform root; a global check
				// of it targets the plugin's resource (as requireActions and
				// permission_check do), so a "*" holder is not left out.
				owner := a.reg.PluginOwner(action)
				if owner == "" {
					continue
				}
				resource = "plugin/" + owner
			}
		}
		r, err := a.evaluate(ctx, grants, p, action, resource, nil)
		if err != nil {
			return nil, err
		}
		if r.Allowed || (projectID != "" && possiblyAllowedOnChild(grants, action, projectID)) {
			out = append(out, action)
		}
	}
	return out, nil
}

// PlatformRootFor maps an action to the platform-level resource a
// collection-level check of it targets, or "" when the action is not a
// platform action (project-scoped domains, plugin actions).
func PlatformRootFor(action string) string {
	domain, _, _ := strings.Cut(action, ":")
	switch domain {
	case "users":
		return "user/*"
	case "service_accounts":
		return "service_account/*"
	case "roles":
		return "role/*"
	case "plugins":
		return "plugin/*"
	case "settings":
		return "settings"
	case "settings.sso", "settings.security":
		return "sso"
	case "agents", "conversations": // conversations: chat with a global agent
		return "agent/*"
	case "projects":
		return "project"
	case "git.identities":
		return "git_identity/*"
	case "files":
		return "file/*"
	case "initiatives":
		return "initiative/*"
	case "project_groups":
		return "project_group/*"
	}
	return ""
}

var projectChildKinds = []string{"task", "sprint", "doc", "view", "workflow", "annotation", "agent", "environment", "conversation", "role", "plugin"}

func possiblyAllowedOnChild(grants []Grant, action, projectID string) bool {
	for _, k := range projectChildKinds {
		if PossiblyAllowed(grants, action, "project/"+projectID+"/"+k+"/*") {
			return true
		}
	}
	return false
}

// PossiblyAllowed reports whether some role has an Allow statement matching
// action and resource, IGNORING its conditions (a conditional Allow counts as
// possible), that no UNCONDITIONAL Deny of the same role covers.
// Project-scoped grants apply only inside their project. Pass a placeholder id
// ("*") for "some resource of this kind"; an Allow on a specific child id under
// the wildcard pattern (e.g., "project/P/role/R1" when checking
// "project/P/role/*") also counts as possibly allowed. Used to decide whether to
// show UI for an action, never to authorize.
func PossiblyAllowed(grants []Grant, action, resource string) bool {
	return slices.ContainsFunc(grants, func(g Grant) bool {
		if g.Policy == nil || (g.ProjectID != "" && !inProject(g.ProjectID, resource)) {
			return false
		}
		return policyPossiblyAllows(g.Policy, action, resource)
	})
}

// PossiblyAllowedOn answers PossiblyAllowed for p's grants and each of resources.
func (a *Authorizer) PossiblyAllowedOn(ctx context.Context, p Principal, action Action, resources []string) ([]bool, error) {
	out := make([]bool, len(resources))
	if !p.valid() {
		return out, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("iam: list grants: %w", err)
	}
	for i, resource := range resources {
		out[i] = PossiblyAllowed(grants, string(action), resource)
	}
	return out, nil
}

func policyPossiblyAllows(policy *Policy, action, resource string) bool {
	wildcardAllow := false
	var allowedChildren []string
	var deniedPatterns []string
	for _, st := range policy.Statements {
		if !anyMatch(st.Actions, action, MatchAction) {
			continue
		}
		switch st.Effect {
		case EffectDeny:
			if len(st.Conditions) != 0 {
				continue
			}
			if anyMatch(st.Resources, resource, MatchResource) {
				return false
			}
			deniedPatterns = append(deniedPatterns, st.Resources...)
		case EffectAllow:
			for _, policyRes := range st.Resources {
				if MatchResource(policyRes, resource) {
					wildcardAllow = true
					break
				}
				// For hint purposes: if checking a wildcard and the policy names
				// a specific child under it, count as possible unless that child
				// is unconditionally denied.
				if MatchesUnderWildcard(policyRes, resource) {
					allowedChildren = append(allowedChildren, policyRes)
				}
			}
		}
	}
	if wildcardAllow {
		return true
	}
	for _, child := range allowedChildren {
		if !anyMatch(deniedPatterns, child, MatchResource) {
			return true
		}
	}
	return false
}
