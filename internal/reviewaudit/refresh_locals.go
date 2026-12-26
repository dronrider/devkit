package reviewaudit

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"strings"
)

func (d *reviewTreeDelta) addLocalGoals(rule *Rule, decisions *AuditRefresh) {
	head := d.pairs[false]
	for _, file := range rule.Files {
		if !d.head[file.Path] || !goTargetPath(file.Path) || !regularTreeFile(d.trees[head.to][file.Path]) {
			continue
		}
		if err := d.addFileLocalGoals(rule, head, file.Path); err != nil {
			decisions.Checks = append(decisions.Checks, AuditRefreshCheck{
				Rule: rule.ID, Object: file.Path, Result: "recheck",
				Reason: "нужна сверка локальных объявлений: " + oneLine(err.Error()),
			})
		}
	}
}

func regularTreeFile(entry string) bool {
	return strings.HasPrefix(entry, "100644 blob ") || strings.HasPrefix(entry, "100755 blob ")
}

func (d *reviewTreeDelta) addFileLocalGoals(rule *Rule, head reviewTreePair, name string) error {
	load := func(sha string) ([]localGoal, error) {
		if !regularTreeFile(d.trees[sha][name]) {
			return nil, nil
		}
		body, err := gitRaw(d.root, "--no-replace-objects", "cat-file", "blob", sha+":"+name)
		if err != nil {
			return nil, err
		}
		return goLocalGoals(name, body)
	}
	old, err := load(head.from)
	if err != nil {
		return err
	}
	fresh, err := load(head.to)
	if err != nil {
		return err
	}
	counts := make(map[[3]string]int)
	for _, goal := range old {
		counts[goal.declaration]++
	}
	for _, goal := range fresh {
		if counts[goal.declaration] > 0 {
			counts[goal.declaration]--
			continue
		}
		if !slices.Contains(rule.Objects, goal.object) {
			rule.Objects = append(rule.Objects, goal.object)
			addFileObject(rule.Files, name, goal.object)
		}
	}
	return nil
}

type localGoal struct {
	declaration [3]string
	object      string
}

func goLocalGoals(name, source string) ([]localGoal, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, source, parser.ParseComments)
	if err != nil || ast.IsGenerated(file) {
		return nil, err
	}
	var goals []localGoal
	for _, declaration := range file.Decls {
		fn, ok := declaration.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		scope := functionKey(fn)
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			var identifiers []*ast.Ident
			switch decl := node.(type) {
			case *ast.AssignStmt:
				if decl.Tok != token.DEFINE {
					return true
				}
				for _, expr := range decl.Lhs {
					if name, ok := expr.(*ast.Ident); ok && name.Obj != nil && name.Obj.Decl == decl {
						identifiers = append(identifiers, name)
					}
				}
			case *ast.ValueSpec:
				identifiers = decl.Names
			default:
				return true
			}
			var formatted bytes.Buffer
			if err := format.Node(&formatted, fset, node); err != nil {
				return true
			}
			for _, ident := range identifiers {
				if ident.Name == "_" {
					continue
				}
				goals = append(goals, localGoal{
					declaration: [3]string{scope, ident.Name, formatted.String()},
					object:      fmt.Sprintf("%s:%d#%s", name, fset.PositionFor(ident.Pos(), false).Line, ident.Name),
				})
			}
			return true
		})
	}
	return goals, nil
}
