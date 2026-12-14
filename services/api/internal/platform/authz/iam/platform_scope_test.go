package iam

import (
	"math/rand"
	"testing"
)

// The list scope of a platform resource agrees with Evaluate on each of them.
func TestCompilePlatformScopeMatchesEvaluate(t *testing.T) {
	schema := NewAttributeSchema()
	rng := rand.New(rand.NewSource(1))
	pick := func(xs ...string) string { return xs[rng.Intn(len(xs))] }

	ids := []string{"i1", "i2", "i3"}
	patterns := []string{
		"*", "initiative/*", "initiative/i1", "initiative/i2", "initiative/i3/*", "initiative",
		"initiative/i1/x", "initiative/*/*", "*/i2", "project/*", "project/p1/initiative/*", "user/*",
	}
	conds := func() Conditions {
		switch rng.Intn(6) {
		case 0:
			return nil
		case 1:
			return Conditions{"StringEquals": {"resource.id": {pick(ids...)}}}
		case 2:
			return Conditions{"NotIn": {"principal.id": {"u1"}}}
		case 3:
			return Conditions{"StringEquals": {"task.sprint_id": {"s1"}}}
		case 4:
			return Conditions{"StringNotEquals": {"task.sprint_id": {"s1"}}}
		default:
			return Conditions{"Bogus": {"resource.id": {"i1"}}}
		}
	}

	for iter := 0; iter < 3000; iter++ {
		var grants []Grant
		for g := 0; g < 1+rng.Intn(3); g++ {
			var sts []Statement
			for s := 0; s < 1+rng.Intn(3); s++ {
				sts = append(sts, Statement{
					Effect:     Effect(pick("Allow", "Allow", "Deny")),
					Actions:    []string{pick("initiatives:read", "initiatives:*", "*", "users:read")},
					Resources:  []string{pick(patterns...), pick(patterns...)},
					Conditions: conds(),
				})
			}
			gr := Grant{RoleID: "r", Policy: &Policy{Statements: sts}}
			if rng.Intn(4) == 0 {
				gr.ProjectID = "p1" // a project role never reaches a platform resource
			}
			grants = append(grants, gr)
		}
		p := Principal{Type: "user", ID: pick("u1", "u2")}
		node := CompilePlatformScope(grants, p, "initiatives:read", "initiative", schema)

		for _, id := range ids {
			attrs := map[string][]string{"principal.id": {p.ID}, "principal.type": {p.Type}, "resource.id": {id}}
			want := Evaluate(grants, Request{Action: "initiatives:read", Resource: "initiative/" + id, Attrs: attrs}).Allowed
			if got := node.Eval(attrs); got != want {
				t.Fatalf("iter %d, %s: scope = %v, Evaluate = %v, grants = %+v", iter, id, got, want, grants)
			}
		}
	}
}
