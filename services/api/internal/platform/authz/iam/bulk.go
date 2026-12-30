package iam

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// BatchAttributeLoader is optionally implemented by a loader that can read
// many resources at once. A resource that does not exist, or is not in
// projectID, has no entry in the result (where Load returns
// ErrResourceNotInProject).
type BatchAttributeLoader interface {
	LoadMany(ctx context.Context, resourceIDs []string, projectID string, keys []string) (map[string]map[string][]string, error)
}

// BulkChange is the change one request applies to every resource of a bulk
// update. Set replaces attributes; Append adds values to what each resource
// currently has (adding assignees rather than replacing them). The zero value
// changes nothing.
type BulkChange struct {
	Set    map[string][]string
	Append map[string][]string
}

func (c BulkChange) empty() bool { return len(c.Set) == 0 && len(c.Append) == 0 }

// AuthorizeBulk reports whether p may do action on every one of ids, resources
// of kind in projectID. It answers as Authorize does for each, or, with a
// change, as AuthorizeChange does (allowed both as it is and as it will be),
// but reads the grants once and the attributes in one load. An error means the
// answer is unknown and the caller MUST deny.
func (a *Authorizer) AuthorizeBulk(ctx context.Context, p Principal, action, projectID, kind string, ids []string, change BulkChange) (Result, error) {
	if !p.valid() {
		return Result{}, nil
	}
	if len(ids) == 0 {
		return Result{Allowed: true}, nil
	}
	grants, err := a.store.ListGrants(ctx, p)
	if err != nil {
		return Result{}, fmt.Errorf("iam: list grants: %w", err)
	}

	var need []string
	for key := range ReferencedConditionKeys(grants) {
		if def, ok := a.schema.Lookup(key); ok && def.ResourceKind == kind {
			need = append(need, key)
		}
	}
	for key := range change.Append {
		if !slices.Contains(need, key) {
			need = append(need, key)
		}
	}
	slices.Sort(need)

	var loaded map[string]map[string][]string
	set := change.Set
	l, hasLoader := a.loader(kind)
	if len(need) > 0 {
		if !hasLoader {
			return Result{}, fmt.Errorf("iam: no attribute loader registered for kind %q", kind)
		}
		if loaded, err = loadMany(ctx, l, ids, projectID, need); err != nil {
			return Result{}, fmt.Errorf("iam: load %s attributes: %w", kind, err)
		}
	}
	// A new value's derived attributes do not depend on which resource gets it.
	if ex, ok := l.(AttributeExpander); ok && !change.empty() {
		if !PossiblyAllowed(grants, action, "project/"+projectID+"/"+kind+"/*") {
			return Result{}, nil
		}
		set, err = ex.Expand(ctx, ids[0], projectID, change.Set)
		if errors.Is(err, ErrResourceNotInProject) {
			return invalidAttrResult(err), nil
		}
		if err != nil {
			return Result{}, fmt.Errorf("iam: expand %s attributes: %w", kind, err)
		}
	}

	var res Result
	for _, id := range ids {
		var current map[string][]string
		if len(need) > 0 {
			var found bool
			if current, found = loaded[id]; !found {
				return Result{}, nil // deny, not an error
			}
		}
		attrs := map[string][]string{
			"principal.id":   {p.ID},
			"principal.type": {p.Type},
			"resource.id":    {id},
		}
		for _, k := range need {
			if v, ok := current[k]; ok {
				attrs[k] = v
			}
		}
		req := Request{Action: action, Resource: "project/" + projectID + "/" + kind + "/" + id, Attrs: attrs}
		if res = Evaluate(grants, req); !res.Allowed {
			return res, nil
		}
		if change.empty() {
			continue
		}
		after := maps.Clone(attrs)
		over := maps.Clone(set)
		if over == nil {
			over = map[string][]string{}
		}
		for k, added := range change.Append {
			values := slices.Clone(current[k])
			for _, v := range added {
				if !slices.Contains(values, v) {
					values = append(values, v)
				}
			}
			over[k] = values
		}
		for k, v := range over {
			if def, ok := a.schema.Lookup(k); ok && def.ResourceKind == kind {
				after[k] = v
			}
		}
		req.Attrs = after
		if res = Evaluate(grants, req); !res.Allowed {
			return res, nil
		}
	}
	return res, nil
}

// loadMany reads the attributes of ids, one by one when l cannot batch.
func loadMany(ctx context.Context, l AttributeLoader, ids []string, projectID string, keys []string) (map[string]map[string][]string, error) {
	if b, ok := l.(BatchAttributeLoader); ok {
		return b.LoadMany(ctx, ids, projectID, keys)
	}
	out := make(map[string]map[string][]string, len(ids))
	for _, id := range ids {
		attrs, err := l.Load(ctx, id, projectID, keys)
		if errors.Is(err, ErrResourceNotInProject) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = attrs
	}
	return out, nil
}
