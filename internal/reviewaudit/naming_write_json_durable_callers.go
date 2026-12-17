package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/types"
	"path"
	"slices"
	"strings"
)

// В доказательстве помощника каждый переход указывает вызывающую функцию.
func (g *queryGoSource) checkNameDurableCallers(e Evidence, writer queryFunc) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	if len(w.Calls) == 0 || w.File.Role != "content" || w.File.Path != w.Target || len(w.File.Removals) != 0 {
		return fmt.Errorf("durable JSON: перечислите все вызовы помощника и их аргументы")
	}
	scope, err := g.nameStateSource(writer)
	if err != nil {
		return err
	}
	names := g.source.names
	if writer.base {
		out, err := gitRaw(g.source.root, "ls-tree", "-r", "-z", "--name-only", g.source.base)
		if err != nil {
			return err
		}
		names = pathSet(out)
	}
	current, err := g.parseFile(writer.file, writer.base)
	if err != nil {
		return err
	}
	addedTests := false
	for file := range names {
		if path.Dir(file) != path.Dir(writer.file) || !strings.HasSuffix(file, "_test.go") {
			continue
		}
		tree, err := g.parseFile(file, writer.base)
		if err != nil {
			return err
		}
		if tree.Name.Name == current.Name.Name && scope.files[queryFunc{file: file, base: writer.base}] == nil {
			scope.files[queryFunc{file: file, base: writer.base}] = tree
			addedTests = true
		}
	}
	if addedTests {
		scope.Info = types.Info{Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object),
			Types: make(map[ast.Expr]types.TypeAndValue), Selections: make(map[*ast.SelectorExpr]*types.Selection)}
		var trees []*ast.File
		for _, tree := range scope.files {
			trees = append(trees, tree)
		}
		slices.SortFunc(trees, func(a, b *ast.File) int { return int(a.Pos() - b.Pos()) })
		config := types.Config{Importer: nameStateImports{}, Error: func(error) {}}
		_, _ = config.Check(path.Dir(writer.file), g.fset, trees, &scope.Info)
	}
	writerObject := scope.Defs[writer.node.Name]
	if writerObject == nil {
		return fmt.Errorf("durable JSON: не удалось определить объект помощника")
	}
	seen := make(map[string]bool)
	var issue error
	for file := range names {
		if path.Dir(file) != path.Dir(writer.file) || !strings.HasSuffix(file, ".go") {
			continue
		}
		tree, err := g.parseFile(file, writer.base)
		if err != nil {
			return err
		}
		if tree.Name.Name != current.Name.Name {
			continue
		}
		ast.PreorderStack(tree, nil, func(node ast.Node, parents []ast.Node) bool {
			id, ok := node.(*ast.Ident)
			if !ok || id.Name != writer.node.Name.Name || id == writer.node.Name {
				return true
			}
			if issue != nil || len(parents) == 0 {
				return false
			}
			object := scope.object(id)
			if object != nil && object != writerObject {
				return true
			}
			call, ok := parents[len(parents)-1].(*ast.CallExpr)
			if !ok || call.Fun != id || object != writerObject {
				issue = fmt.Errorf("durable JSON: непроверенный вызов или использование помощника как значения в %s", file)
				return false
			}
			var caller *ast.FuncDecl
			for _, parent := range parents {
				switch n := parent.(type) {
				case *ast.FuncDecl:
					caller = n
				case *ast.FuncLit:
					issue = fmt.Errorf("durable JSON: вызов помощника из замыкания не подтверждён")
					return false
				}
			}
			if caller == nil || caller.Body == nil || len(caller.Body.List) != 3 || nameFileReturn(caller.Body.List[2]) != call {
				issue = fmt.Errorf("durable JSON: вызов помощника должен возвращать ошибку напрямую")
				return false
			}
			from := queryFunc{file: file, base: writer.base, node: caller}
			at := nameRef(from, g.fset.Position(call.Pos()).Line)
			decl := nameRef(from, g.fset.Position(caller.Pos()).Line)
			var hop *NameWriteCall
			for i := range w.Calls {
				if w.Calls[i].At == at && w.Calls[i].Declaration == decl {
					if hop != nil || seen[at] {
						issue = fmt.Errorf("durable JSON: вызов %s указан повторно", at)
						return false
					}
					hop = &w.Calls[i]
				}
			}
			words := identifierWords(caller.Name.Name)
			if hop == nil || len(words) < 2 {
				issue = fmt.Errorf("durable JSON: вызов %s отсутствует в свидетельстве", at)
				return false
			}
			copyEvidence, copyWrite, copyPair := e, *w, *pair
			copyPair.Expected, copyPair.Proof = words[1:], nil
			copyWrite.Calls = []NameWriteCall{{At: at, Declaration: nameRef(writer, g.fset.Position(writer.node.Pos()).Line), Bindings: hop.Bindings, ReceiverAt: hop.ReceiverAt}}
			copyEvidence.WriteEvidence, copyEvidence.ObjectComparison = &copyWrite, &copyPair
			if err := g.checkNameDurableJSON(copyEvidence, from); err != nil {
				issue = fmt.Errorf("durable JSON: вызов %s: %w", at, err)
				return false
			}
			seen[at] = true
			return false
		})
		if issue != nil {
			return issue
		}
	}
	if len(seen) == 0 || len(seen) != len(w.Calls) {
		return fmt.Errorf("durable JSON: свидетельство должно перечислять все вызовы помощника")
	}
	if pair.Proof != nil {
		marshal, _, err := g.call(writer, w.File.EncodeAt, func(expr ast.Expr) bool {
			return g.namePackageSelector(writer, expr, "encoding/json", "Marshal")
		})
		if err != nil || !sameNameExpression(marshal, pair.Proof.Expression) {
			return fmt.Errorf("durable JSON: укажите подтверждённый вызов json.Marshal")
		}
		return checkNameFileProofOperations(pair.Proof, map[string][]ast.Node{w.File.EncodeAt: {marshal}})
	}
	return nil
}
