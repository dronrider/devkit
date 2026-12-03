package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

type NameDirectoryObserver struct {
	Caller      string `json:"caller"`
	PrepareAt   string `json:"prepare_at"`
	CallAt      string `json:"call_at"`
	Declaration string `json:"declaration"`
	ReadAt      string `json:"read_at"`
}

// After successful preparation, the observer checks each directory under the same root.
// A creation error must prevent the observer from running.
func (g *queryGoSource) checkDirectoryObserver(e Evidence, writer queryFunc, root, mode ast.Expr) error {
	f := e.WriteEvidence.File
	o := f.Observer
	if o == nil {
		return fmt.Errorf("directory_set: укажите потребителя созданных каталогов")
	}
	caller, err := g.declaration(o.Caller)
	if err != nil {
		return err
	}
	reader, err := g.declaration(o.Declaration)
	if err != nil {
		return err
	}
	if caller.base != writer.base || reader.base != writer.base || !g.nameSameGoPackage(writer, caller.file) || !g.nameSameGoPackage(writer, reader.file) ||
		writer.node.Recv == nil || caller.node.Recv == nil || recvType(writer.node) != recvType(caller.node) || reader.node.Recv != nil {
		return fmt.Errorf("directory_set: укажите вызывающий метод того же типа и потребителя из того же пакета")
	}
	files, err := g.nameGoPackage(writer)
	if err != nil {
		return err
	}
	for _, file := range files {
		if file.Scope.Lookup("nil") != nil || file.Scope.Lookup("string") != nil {
			return fmt.Errorf("directory_set: имена nil и string должны быть встроенными")
		}
	}
	if caller.node.Body == nil || len(caller.node.Body.List) < 3 || len(caller.node.Recv.List[0].Names) != 1 || len(writer.node.Recv.List[0].Names) != 1 {
		return fmt.Errorf("directory_set: покажите подготовку и следующее за ней чтение")
	}
	create, _, err := g.call(caller, o.PrepareAt, func(x ast.Expr) bool {
		return nameSQLMethodOn(x, caller.node.Recv.List[0].Names[0], writer.node.Name.Name)
	})
	if err != nil {
		return err
	}
	guard, ok := caller.node.Body.List[0].(*ast.IfStmt)
	if !ok || !directoryErrorGuard(guard, create) {
		return fmt.Errorf("directory_set: ошибка подготовки должна возвращаться до чтения")
	}
	invoke, _, err := g.call(caller, o.CallAt, func(x ast.Expr) bool {
		id, ok := x.(*ast.Ident)
		return ok && id.Name == reader.node.Name.Name && (id.Obj == nil || id.Obj.Decl == reader.node)
	})
	if err != nil {
		return err
	}
	second, assigned := caller.node.Body.List[1].(*ast.AssignStmt)
	if !assigned || len(second.Rhs) != 1 || second.Rhs[0] != invoke || len(invoke.Args) == 0 ||
		!directorySameRoot(root, invoke.Args[0], writer.node.Recv.List[0].Names[0], caller.node.Recv.List[0].Names[0]) {
		return fmt.Errorf("directory_set: сразу после подготовки передайте потребителю тот же корень")
	}
	if len(second.Lhs) == 0 || !directoryObservedError(caller.node.Body.List[2], second.Lhs[len(second.Lhs)-1]) {
		return fmt.Errorf("directory_set: обработайте ошибку наблюдения в вызывающем методе")
	}
	params := reader.node.Type.Params
	if params == nil || len(params.List) == 0 || len(params.List[0].Names) == 0 || !sameDirectoryBuiltin(params.List[0].Type, "string") {
		return fmt.Errorf("directory_set: корень потребителя должен быть строковым параметром")
	}
	param := params.List[0].Names[0]
	read, parents, err := g.call(reader, o.ReadAt, func(x ast.Expr) bool { return g.namePackageSelector(reader, x, "os", "Lstat") })
	if err != nil {
		return err
	}
	var loop *ast.RangeStmt
	for _, n := range parents {
		if r, ok := n.(*ast.RangeStmt); ok {
			loop = r
		}
	}
	if loop == nil || !slices.Contains(reader.node.Body.List, ast.Stmt(loop)) || !g.nameOperationReachable(reader, loop) || !g.directoryObserverPrefix(reader, loop, param) || len(loop.Body.List) != 3 ||
		loop.Tok != token.DEFINE || nameIdentifier(loop.Key) != "_" || len(read.Args) != 1 {
		return fmt.Errorf("directory_set: ожидается проход потребителя по всем каталогам")
	}
	elem, ok := loop.Value.(*ast.Ident)
	list, literal := loop.X.(*ast.CompositeLit)
	if !ok || !sameDirectoryBinding(read.Args[0], elem) || !literal {
		return fmt.Errorf("directory_set: Lstat должен читать текущий путь")
	}
	array, typed := list.Type.(*ast.ArrayType)
	if !typed || array.Len != nil || !sameDirectoryBuiltin(array.Elt, "string") {
		return fmt.Errorf("directory_set: ожидается буквальный список путей")
	}
	paths := list.Elts
	if len(paths) > 0 && sameDirectoryBinding(paths[0], param) {
		paths = paths[1:]
	}
	if len(paths) != len(f.Directories) {
		return fmt.Errorf("directory_set: проверьте весь набор каталогов")
	}
	for i, x := range paths {
		j, ok := x.(*ast.CallExpr)
		if !ok || !g.namePackageSelector(reader, j.Fun, "path/filepath", "Join") || len(j.Args) != 2 || !sameDirectoryBinding(j.Args[0], param) || nameString(j.Args[1]) != f.Directories[i] {
			return fmt.Errorf("directory_set: наблюдаемый каталог не совпал с созданным")
		}
	}
	bind, ok := loop.Body.List[0].(*ast.AssignStmt)
	if !ok || bind.Tok != token.DEFINE || len(bind.Rhs) != 1 || bind.Rhs[0] != read || len(bind.Lhs) != 2 {
		return fmt.Errorf("directory_set: привяжите состояние и ошибку Lstat")
	}
	info, hasInfo := bind.Lhs[0].(*ast.Ident)
	failure, hasErr := bind.Lhs[1].(*ast.Ident)
	check, hasCheck := loop.Body.List[1].(*ast.IfStmt)
	verify, hasVerify := loop.Body.List[2].(*ast.IfStmt)
	if !hasInfo || !hasErr || !hasCheck || !directoryReturnedError(check, failure) || !hasVerify || !g.directoryModeGuard(reader, verify, info, mode) {
		return fmt.Errorf("directory_set: потребитель должен проверить ошибку Lstat, тип и права каталога")
	}
	return nil
}

func directoryObservedError(stmt ast.Stmt, result ast.Expr) bool {
	id, ok := result.(*ast.Ident)
	if !ok || id.Name == "_" {
		return false
	}
	switch next := stmt.(type) {
	case *ast.ReturnStmt:
		return len(next.Results) > 0 && sameDirectoryBinding(next.Results[len(next.Results)-1], id)
	case *ast.IfStmt:
		return next.Init == nil && directoryReturnedError(next, id)
	}
	return false
}

// Early returns before the read may depend only on conditions independent of the root.
// The root parameter must keep its original value until Lstat.
func (g *queryGoSource) directoryObserverPrefix(fn queryFunc, loop *ast.RangeStmt, root *ast.Ident) bool {
	for _, stmt := range fn.node.Body.List {
		if stmt == loop {
			return true
		}
		guard, ok := stmt.(*ast.IfStmt)
		if !ok || guard.Init != nil || guard.Else != nil || len(guard.Body.List) != 1 {
			return false
		}
		if !g.directoryFailure(fn, guard.Body.List[0]) {
			return false
		}
		for n := range ast.Preorder(guard.Cond) {
			switch item := n.(type) {
			case *ast.Ident:
				if item.Obj == root.Obj {
					return false
				}
			case *ast.FuncLit:
				return false
			}
		}
	}
	return false
}

func directorySameRoot(left, right ast.Expr, leftParam, rightParam *ast.Ident) bool {
	for {
		a, field := left.(*ast.SelectorExpr)
		if !field {
			return sameDirectoryBinding(left, leftParam) && sameDirectoryBinding(right, rightParam)
		}
		b, ok := right.(*ast.SelectorExpr)
		if !ok || b.Sel.Name != a.Sel.Name {
			return false
		}
		left, right = a.X, b.X
	}
}

func directoryErrorGuard(guard *ast.IfStmt, call *ast.CallExpr) bool {
	bind, ok := guard.Init.(*ast.AssignStmt)
	if !ok || bind.Tok != token.DEFINE || len(bind.Rhs) != 1 || bind.Rhs[0] != call || len(bind.Lhs) != 1 || len(call.Args) != 0 {
		return false
	}
	id, ok := bind.Lhs[0].(*ast.Ident)
	return ok && directoryReturnedError(guard, id)
}

func directoryReturnedError(guard *ast.IfStmt, id *ast.Ident) bool {
	cond, ok := guard.Cond.(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ || !sameDirectoryBinding(cond.X, id) || !sameDirectoryBuiltin(cond.Y, "nil") || guard.Else != nil || len(guard.Body.List) != 1 {
		return false
	}
	ret, ok := guard.Body.List[0].(*ast.ReturnStmt)
	return ok && len(ret.Results) > 0 && sameDirectoryBinding(ret.Results[len(ret.Results)-1], id)
}

func (g *queryGoSource) directoryModeGuard(fn queryFunc, guard *ast.IfStmt, info *ast.Ident, mode ast.Expr) bool {
	check, ok := guard.Cond.(*ast.BinaryExpr)
	if !ok || check.Op != token.LOR || guard.Init != nil || guard.Else != nil || len(guard.Body.List) != 1 {
		return false
	}
	neg, ok := check.X.(*ast.UnaryExpr)
	if !ok || neg.Op != token.NOT || !directoryMethod(neg.X, info, "IsDir") {
		return false
	}
	perm, ok := check.Y.(*ast.BinaryExpr)
	if !ok || perm.Op != token.NEQ {
		return false
	}
	right, num := perm.Y.(*ast.BasicLit)
	wanted, ok := mode.(*ast.BasicLit)
	if !num || !ok || right.Value != wanted.Value {
		return false
	}
	call, ok := perm.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	selected, ok := call.Fun.(*ast.SelectorExpr)
	return ok && selected.Sel.Name == "Perm" && directoryMethod(selected.X, info, "Mode") && g.directoryFailure(fn, guard.Body.List[0])
}

func (g *queryGoSource) directoryFailure(fn queryFunc, stmt ast.Stmt) bool {
	ret, ok := stmt.(*ast.ReturnStmt)
	if !ok || len(ret.Results) == 0 {
		return false
	}
	failure, ok := ret.Results[len(ret.Results)-1].(*ast.CallExpr)
	return ok && (g.namePackageSelector(fn, failure.Fun, "errors", "New") || g.namePackageSelector(fn, failure.Fun, "fmt", "Errorf"))
}

func directoryMethod(x ast.Expr, info *ast.Ident, method string) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == method && sameDirectoryBinding(sel.X, info)
}
