package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"
)

type NameFileRemoval struct {
	Call            string `json:"call"`
	Declaration     string `json:"declaration"`
	WriteAt         string `json:"write_at"`
	PathDeclaration string `json:"path_declaration"`
}

func (g *queryGoSource) checkNameJoinedRemovals(e Evidence, entry queryFunc) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	f := w.File
	if f.Role != "destination" || f.Path != "" || f.EncodeAt != "" || f.PayloadAt != "" ||
		pair.Proof == nil || pair.Actual != w.Target || pair.ActualAt != w.WriteAt {
		return fmt.Errorf("write_evidence.file.removals: укажите логический ключ назначения и полный вызов errors.Join")
	}
	fn, operations, err := g.nameFileWriteChain(entry, w.Calls)
	if err != nil {
		return err
	}
	join, parents, err := g.call(fn, w.WriteAt, func(x ast.Expr) bool { return g.namePackageSelector(fn, x, "errors", "Join") })
	if err != nil || len(parents) == 0 || !sameNameExpression(join, w.Value) ||
		!sameNameExpression(join, pair.Proof.Expression) || !g.nameOperationReachable(fn, join) {
		return fmt.Errorf("write_evidence.file.removals: укажите достижимый возврат errors.Join")
	}
	ret, ok := parents[len(parents)-1].(*ast.ReturnStmt)
	if !ok || nameFileReturn(ret) != join {
		return fmt.Errorf("write_evidence.file.removals: укажите прямой возврат errors.Join")
	}
	if len(f.Removals) < 2 || len(join.Args) != len(f.Removals) || join.Ellipsis.IsValid() {
		return fmt.Errorf("write_evidence.file.removals: число удалений должно совпадать с числом аргументов errors.Join")
	}

	operations[w.WriteAt] = append(operations[w.WriteAt], join)
	dirs := make(map[string]bool)
	var root *ast.Object
	var suffix string
	for i, site := range f.Removals {
		call, ok := join.Args[i].(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !sameNameExpression(call, site.Call) {
			return fmt.Errorf("write_evidence.file.removals[%d]: укажите фактический аргумент errors.Join", i)
		}
		remove, err := g.declaration(site.Declaration)
		if err != nil || !g.nameLocalFileCall(fn, remove, call) {
			return fmt.Errorf("write_evidence.file.removals[%d].declaration: укажите вызываемую функцию удаления", i)
		}
		removed := g.nameFileRemoval(remove, site.WriteAt)
		if removed == nil {
			return fmt.Errorf("write_evidence.file.removals[%d].write_at: укажите фактическое удаление того же пути", i)
		}
		pathCall, ok := call.Args[0].(*ast.CallExpr)
		pathFn, err := g.declaration(site.PathDeclaration)
		if !ok || err != nil || !g.nameLocalFileCall(fn, pathFn, pathCall) || len(pathCall.Args) != 2 {
			return fmt.Errorf("write_evidence.file.removals[%d].path_declaration: укажите вызываемый построитель пути", i)
		}
		argRoot := nameFileParameter(fn, pathCall.Args[0])
		if argRoot == nil || !nameFileParameterStable(fn, argRoot, join) || root != nil && root != argRoot {
			return fmt.Errorf("write_evidence.file.removals[%d]: укажите общий корень каталогов", i)
		}
		root = argRoot
		key := nameFileParameter(fn, pathCall.Args[1])
		if key == nil || key == root || !sameNameExpression(pathCall.Args[1], pair.Actual) || !nameFileParameterStable(fn, key, join) {
			return fmt.Errorf("write_evidence.file.removals[%d]: путь должен использовать тот же логический ключ", i)
		}
		path, directory, extension := g.nameFileRemovalPath(pathFn)
		if path == nil || suffix != "" && suffix != extension {
			return fmt.Errorf("write_evidence.file.removals[%d].path_declaration: построитель пути должен соединять корень, каталог и имя по ключу", i)
		}
		directory = strings.ToLower(directory)
		if dirs[directory] {
			return fmt.Errorf("write_evidence.file.removals[%d]: укажите разные каталоги удаляемых записей", i)
		}
		dirs[directory] = true
		suffix = extension
		pathAt := nameRef(pathFn, g.fset.Position(path.Pos()).Line)
		operations[site.WriteAt] = append(operations[site.WriteAt], removed)
		operations[pathAt] = append(operations[pathAt], path)
	}
	if !g.nameRemovalPrefix(fn, ret) {
		return fmt.Errorf("write_evidence.file.removals: до удаления допустимы проверки ошибок доступа к файлам")
	}
	if err := checkNameFileProofOperations(pair.Proof, operations); err != nil {
		return err
	}
	return checkNamePromisedWrite(e, entry)
}

// Recognize error-only exits in the straight-line prefix so a predicate on the
// key cannot make the joined removal unreachable or restrict it to one alias.
func (g *queryGoSource) nameRemovalPrefix(fn queryFunc, ret *ast.ReturnStmt) bool {
	var previous *ast.Object
	for _, stmt := range fn.node.Body.List {
		if stmt == ret {
			return true
		}
		switch node := stmt.(type) {
		case *ast.AssignStmt:
			if node.Tok != token.DEFINE || len(node.Lhs) != 2 || len(node.Rhs) != 1 {
				return false
			}
			if _, ok := node.Rhs[0].(*ast.CallExpr); !ok {
				return false
			}
			id, ok := node.Lhs[1].(*ast.Ident)
			if !ok || id.Obj == nil {
				return false
			}
			previous = id.Obj
		case *ast.IfStmt:
			if previous != nil && g.nameFileErrorExit(fn, node, nil, previous) {
				previous = nil
				continue
			}
			init, ok := node.Init.(*ast.AssignStmt)
			if !ok || len(init.Lhs) != 2 || len(init.Rhs) != 1 || init.Tok != token.DEFINE || node.Else != nil || len(node.Body.List) != 1 {
				return false
			}
			status, ok := init.Rhs[0].(*ast.CallExpr)
			id, bound := init.Lhs[1].(*ast.Ident)
			check, checked := node.Cond.(*ast.CallExpr)
			if !ok || !bound || !checked || id.Obj == nil || !g.namePackageSelector(fn, status.Fun, "os", "Stat") ||
				len(status.Args) != 1 || nameFileParameter(fn, status.Args[0]) == nil ||
				!g.namePackageSelector(fn, check.Fun, "errors", "Is") || len(check.Args) != 2 ||
				!nameUsesObject(check.Args[0], id.Obj) || !g.namePackageSelector(fn, check.Args[1], "os", "ErrNotExist") ||
				!g.namePointerBuiltin(fn, nameFileReturn(node.Body.List[0]), "nil") {
				return false
			}
		case *ast.DeferStmt:
			sel, ok := node.Call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Close" || len(node.Call.Args) != 0 {
				return false
			}
		default:
			return false
		}
	}
	return false
}

func (g *queryGoSource) nameFileRemoval(fn queryFunc, at string) *ast.CallExpr {
	body := fn.node.Body.List
	params := fn.node.Type.Params.List
	if len(params) != 1 || len(params[0].Names) != 1 {
		return nil
	}
	remove, err := g.nameTopLevelFileCall(fn, at, body, 0, "os", "Remove")
	if err != nil || len(remove.Args) != 1 || !nameUsesObject(remove.Args[0], params[0].Names[0].Obj) {
		return nil
	}
	if len(body) == 1 && nameFileReturn(body[0]) == remove {
		return remove
	}
	if len(body) != 3 {
		return nil
	}
	assign, ok := body[0].(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 || assign.Rhs[0] != remove {
		return nil
	}
	binding, ok := assign.Lhs[0].(*ast.Ident)
	if !ok || binding.Obj == nil || !nameUsesObject(nameFileReturn(body[2]), binding.Obj) {
		return nil
	}
	branch, ok := body[1].(*ast.IfStmt)
	if !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 ||
		!g.namePointerBuiltin(fn, nameFileReturn(branch.Body.List[0]), "nil") {
		return nil
	}
	is, ok := branch.Cond.(*ast.CallExpr)
	if !ok || len(is.Args) != 2 || !g.namePackageSelector(fn, is.Fun, "errors", "Is") ||
		!nameUsesObject(is.Args[0], binding.Obj) || !g.namePackageSelector(fn, is.Args[1], "os", "ErrNotExist") {
		return nil
	}
	return remove
}

func (g *queryGoSource) nameFileRemovalPath(fn queryFunc) (*ast.CallExpr, string, string) {
	body := fn.node.Body.List
	if len(body) != 1 {
		return nil, "", ""
	}
	var params []*ast.Ident
	for _, field := range fn.node.Type.Params.List {
		params = append(params, field.Names...)
	}
	joined, ok := nameFileReturn(body[0]).(*ast.CallExpr)
	if len(params) != 2 || !ok || len(joined.Args) != 3 ||
		!g.namePackageSelector(fn, joined.Fun, "path/filepath", "Join") || !nameUsesObject(joined.Args[0], params[0].Obj) {
		return nil, "", ""
	}
	dir := nameSettingKey(joined.Args[1])
	file, ok := joined.Args[2].(*ast.BinaryExpr)
	if !ok || file.Op != token.ADD || !nameUsesObject(file.X, params[1].Obj) ||
		dir == "" || dir == "." || dir == ".." || strings.ContainsAny(dir, "/\\") {
		return nil, "", ""
	}
	suffix := nameSettingKey(file.Y)
	if suffix == "" || strings.ContainsAny(suffix, "/\\") {
		return nil, "", ""
	}
	return joined, dir, suffix
}

func nameFileParameterStable(fn queryFunc, parameter *ast.Object, until ast.Node) bool {
	stable := true
	ast.Inspect(fn.node.Body, func(n ast.Node) bool {
		if n == nil || !stable || n.Pos() >= until.Pos() {
			return false
		}
		switch node := n.(type) {
		case *ast.AssignStmt:
			for _, left := range node.Lhs {
				stable = stable && !nameUsesObject(left, parameter)
			}
		case *ast.RangeStmt:
			stable = !nameUsesObject(node.Key, parameter) && !nameUsesObject(node.Value, parameter)
		case *ast.UnaryExpr:
			stable = node.Op != token.AND || !nameUsesObject(node.X, parameter)
		}
		return stable
	})
	return stable
}

func checkNameFileProofOperations(proof *NameObjectProof, operations map[string][]ast.Node) error {
	if proof == nil {
		return nil
	}
	for _, word := range proof.Words {
		matches := false
		for _, operation := range operations[word.Fact.Location] {
			if nameExprIn(operation, word.Fact.Value) {
				matches = true
				break
			}
		}
		if !matches {
			return fmt.Errorf("proof.words %s: укажите выражение из подтверждённой файловой операции", word.Word)
		}
	}
	return nil
}
