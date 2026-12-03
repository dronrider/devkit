package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
)

// Each directory must be created on the successful path and creation errors must reach the caller.
func (g *queryGoSource) checkNameDirectories(e Evidence, fn queryFunc) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	f := w.File
	if f.Role != "directory_set" || len(f.Directories) == 0 || f.PayloadAt != "" || f.EncodeAt != "" ||
		len(w.Calls) != 0 || pair.Proof == nil || pair.EquivalentAt != "" || pair.EquivalentFlow != nil {
		return fmt.Errorf("directory_set: укажите самостоятельную проверку функции и непустой список каталогов")
	}
	body := fn.node.Body
	if body == nil || len(body.List) != 2 {
		return fmt.Errorf("directory_set: нужен цикл создания каталогов с последующим возвратом nil")
	}
	loop, ok := body.List[0].(*ast.RangeStmt)
	ret, returns := body.List[1].(*ast.ReturnStmt)
	if !ok || !returns || len(ret.Results) != 1 || !sameDirectoryBuiltin(ret.Results[0], "nil") || loop.Tok != token.DEFINE ||
		nameIdentifier(loop.Key) != "_" || len(loop.Body.List) != 1 {
		return fmt.Errorf("directory_set: требуется полный проход по списку с положительным исходом")
	}
	elem, bound := loop.Value.(*ast.Ident)
	list, literal := loop.X.(*ast.CompositeLit)
	if !bound || elem.Obj == nil || !literal {
		return fmt.Errorf("directory_set: покажите буквальный список имён и переменную цикла")
	}
	array, sequence := list.Type.(*ast.ArrayType)
	if !sequence || array.Len != nil || !sameDirectoryBuiltin(array.Elt, "string") || len(list.Elts) != len(f.Directories) {
		return fmt.Errorf("directory_set: список каталогов должен совпадать с литералом []string")
	}
	for i, expr := range list.Elts {
		name := nameString(expr)
		if name == "" || name == "." || name == ".." || filepath.Base(name) != name ||
			name != f.Directories[i] || slices.Contains(f.Directories[:i], name) {
			return fmt.Errorf("directory_set: имя каталога в позиции %d не совпало с исходным списком", i+1)
		}
	}
	branch, guarded := loop.Body.List[0].(*ast.IfStmt)
	if !guarded || branch.Else != nil || len(branch.Body.List) != 1 {
		return fmt.Errorf("directory_set: требуется обработка ошибки каждого MkdirAll")
	}
	init, assigned := branch.Init.(*ast.AssignStmt)
	if !assigned || init.Tok != token.DEFINE || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
		return fmt.Errorf("directory_set: покажите присваивание результата MkdirAll")
	}
	call, called := init.Rhs[0].(*ast.CallExpr)
	if !called || len(call.Args) != 2 || !g.namePackageSelector(fn, call.Fun, "os", "MkdirAll") ||
		w.WriteAt != nameRef(fn, g.fset.Position(call.Pos()).Line) || pair.ActualAt != w.WriteAt ||
		!sameNameExpression(call, w.Value) || !sameNameExpression(call, pair.Proof.Expression) {
		return fmt.Errorf("directory_set: свяжите запись с полным вызовом os.MkdirAll и его режимом")
	}
	if mode, ok := call.Args[1].(*ast.BasicLit); !ok || mode.Kind != token.INT {
		return fmt.Errorf("directory_set: требуется числовой литерал прав доступа")
	}
	join, joined := call.Args[0].(*ast.CallExpr)
	if !joined || len(join.Args) != 2 || !g.namePackageSelector(fn, join.Fun, "path/filepath", "Join") ||
		!sameNameExpression(join, f.Path) || f.Path != w.Target || w.Target != pair.Actual {
		return fmt.Errorf("directory_set: укажите путь filepath.Join корня и имени каталога")
	}
	leaf, ident := join.Args[1].(*ast.Ident)
	if !ident || leaf.Obj != elem.Obj || !directoryRootParameter(fn, join.Args[0]) {
		return fmt.Errorf("directory_set: путь должен опираться на параметр функции и текущий элемент списка")
	}
	errName, variable := init.Lhs[0].(*ast.Ident)
	cond, comparison := branch.Cond.(*ast.BinaryExpr)
	failure, propagated := branch.Body.List[0].(*ast.ReturnStmt)
	if !variable || errName.Obj == nil || !comparison || cond.Op != token.NEQ || !sameDirectoryBuiltin(cond.Y, "nil") ||
		!propagated || len(failure.Results) != 1 || !sameDirectoryBinding(cond.X, errName) || !sameDirectoryBinding(failure.Results[0], errName) {
		return fmt.Errorf("directory_set: верните ту же ошибку при отказе MkdirAll")
	}
	if err := g.checkDirectoryObserver(e, fn, join.Args[0], call.Args[1]); err != nil {
		return err
	}
	if e.Result == "checked" && !g.nameFileDestinationMatches(fn, pair, nil) {
		return fmt.Errorf("directory_set: путь не подтверждает имя объекта")
	}
	if err := checkNameWriteWordLinks(pair.Proof.Words, map[string]bool{w.WriteAt: true, nameRef(fn, g.fset.Position(loop.Pos()).Line): true}); err != nil {
		return err
	}
	return checkNamePromisedWrite(e, fn)
}

func directoryRootParameter(fn queryFunc, root ast.Expr) bool {
	for {
		field, ok := root.(*ast.SelectorExpr)
		if !ok {
			break
		}
		root = field.X
	}
	for _, group := range []*ast.FieldList{fn.node.Recv, fn.node.Type.Params} {
		if group == nil {
			continue
		}
		for _, field := range group.List {
			for _, param := range field.Names {
				if sameDirectoryBinding(root, param) {
					return true
				}
			}
		}
	}
	return false
}

func sameDirectoryBinding(x ast.Expr, name *ast.Ident) bool {
	id, ok := x.(*ast.Ident)
	return ok && name.Obj != nil && id.Obj == name.Obj
}

func sameDirectoryBuiltin(x ast.Expr, name string) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == name && id.Obj == nil
}
