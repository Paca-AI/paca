package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// groupAccessWrite matches SQL that changes who may be where: a membership, the
// people of a group, the group of a project, or an agent's allow-list.
var groupAccessWrite = regexp.MustCompile(`(?is)\b(?:` +
	`(?:insert\s+into|update|delete\s+from)\s+(?:only\s+)?"?(?:project_members|project_group_members)\b` +
	`|(?:insert\s+into|update)\s+projects\b[^;]*\bproject_group_id\b` +
	`|(?:insert\s+into|update)\s+agents\b[^;]*\ballowed_project_ids\b)`)

// groupAccessSync are the functions one of which such a writer has to call.
var groupAccessSync = map[string]bool{"changeGroupAccessTx": true, "lockProjectMembersTx": true, "leaveGroupsTx": true}

// groupAccessExempt are the writers that need none of them, as "file: function",
// and why.
var groupAccessExempt = map[string]string{
	"project_group_sync.go: changeGroupAccessTx":              "is the sync",
	"project_group_sync.go: leaveGroupsTx":                    "locks the groups itself, and its callers end every membership",
	"project_group_member_repository.go: replaceGroupRolesTx": "SetMember calls it inside changeGroupAccessTx",
	"project_group_repository.go: deleteOnce":                 "takes projects out of a group that has no members",
	"project_repository.go: UpdateMemberDescription":          "starts and ends no membership",
	"agent_repository.go: insertAgentTx":                      "a new agent is in no group",
	"agent_repository.go: CreateAgentWithMembership":          "an agent of one project cannot be in a group",
	"agent_repository.go: importAgentsTx":                     "an agent of one project cannot be in a group",
	"agent_repository.go: SoftDeleteAgentWithMembership":      "the service calls it only for an agent of one project, which cannot be in a group",
}

// Somebody who adds a writer without the sync would leave people in projects
// they no longer have access to, and nothing else would notice.
func TestGroupAccessWriters(t *testing.T) {
	seen := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir("../../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		constants := map[string]bool{}
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok {
				for _, spec := range gen.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok && writesGroupAccess(v, nil) {
						for _, name := range v.Names {
							constants[name.Name] = true
						}
					}
				}
			}
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !writesGroupAccess(fn, constants) {
				continue
			}
			writer := d.Name() + ": " + fn.Name.Name
			if _, exempt := groupAccessExempt[writer]; exempt {
				seen[writer] = true
			} else if !callsGroupAccessSync(fn) {
				t.Errorf("%s: %s changes who has access to a project, but neither changeGroupAccessTx nor lockProjectMembersTx is called (see project_group_sync.go)",
					fset.Position(fn.Pos()), fn.Name.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range groupAccessExempt {
		if !seen[name] {
			t.Errorf("groupAccessExempt names %s, which writes nothing any more", name)
		}
	}
}

func writesGroupAccess(n ast.Node, constants map[string]bool) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				text, err := strconv.Unquote(n.Value)
				found = found || (err == nil && groupAccessWrite.MatchString(text))
			}
		case *ast.Ident:
			found = found || constants[n.Name]
		}
		return !found
	})
	return found
}

func callsGroupAccessSync(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok {
				found = found || groupAccessSync[id.Name]
			}
		}
		return !found
	})
	return found
}
