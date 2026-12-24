package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strings"
)

func (g *queryGoSource) checkNameFlock(e Evidence, fn queryFunc, call *ast.CallExpr) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	effect := pair.Proof.Effect
	if !g.namePackageSelector(fn, call.Fun, "syscall", "Flock") || len(call.Args) != 2 ||
		!sameNameExpression(call.Args[0], write.Target) || !sameNameExpression(call.Args[1], write.Value) ||
		!g.namePackageBitFlags(fn, call.Args[1], "syscall", []string{"LOCK_EX"}, []string{"LOCK_NB"}) {
		return fmt.Errorf("proof.effect: укажите syscall.Flock с точными аргументами дескриптора и режима блокировки")
	}
	fd, wrapped := g.nameFlockDescriptor(fn, call.Args[0])
	if fd == nil || fd.Obj == nil || fd.Name != pair.Actual || !g.nameOperationReachable(fn, call) {
		return fmt.Errorf("proof.effect: нужен достижимый syscall.Flock с именем дескриптора в actual")
	}
	binding, ok := fd.Obj.Decl.(*ast.AssignStmt)
	if !ok || binding.Tok != token.DEFINE || len(binding.Lhs) != 2 || len(binding.Rhs) != 1 ||
		nameIdentifier(binding.Lhs[0]) != fd.Name || !slices.Contains(fn.node.Body.List, ast.Stmt(binding)) ||
		nameRef(fn, g.fset.Position(binding.Pos()).Line) != effect.OpenAt || binding.End() >= call.Pos() ||
		!g.nameOperationReachable(fn, binding) {
		return fmt.Errorf("proof.effect.open_at: укажите создание того же локального дескриптора перед Flock")
	}
	open, ok := binding.Rhs[0].(*ast.CallExpr)
	if !ok || len(open.Args) != 3 || effect.Path == "" || !sameNameExpression(open.Args[0], effect.Path) {
		return fmt.Errorf("proof.effect.path: нужен фактический путь открытия дескриптора")
	}
	pkg, method, create := "syscall", "Open", "O_CREAT"
	if wrapped {
		pkg, method, create = "os", "OpenFile", "O_CREATE"
	}
	acquiresLock := slices.EqualFunc(pair.Expected, []string{"acquire"}, strings.EqualFold)
	file, stable := g.nameFlockStable(fn, binding, call, fd, wrapped, !acquiresLock)
	if !stable || !g.namePackageSelector(fn, open.Fun, pkg, method) ||
		!g.namePackageBitFlags(fn, open.Args[1], pkg, []string{create, "O_RDWR"}, []string{"O_NOFOLLOW", "O_CLOEXEC"}) {
		return fmt.Errorf("proof.effect: путь должен открываться для этого дескриптора до его использования")
	}
	if !g.nameFlockChecksOpen(fn, binding, call) {
		return fmt.Errorf("proof.effect: до Flock нужно вернуть управление при ошибке открытия дескриптора")
	}
	if acquiresLock {
		if wrapped {
			file = fd.Obj
		}
		if err := g.checkNameFlockAcquire(fn, call, fd.Obj, file); err != nil {
			return err
		}
	} else if objects := nameProofObjects(pair); e.Result == "checked" && len(objects) != 0 &&
		!slices.EqualFunc(objects, []string{"lock"}, strings.EqualFold) {
		return fmt.Errorf("proof.effect: операция подтверждает файловый замок")
	}
	return checkNameWriteWordLinks(pair.Proof.Words, nameWriteLines(e, map[string]bool{write.WriteAt: true, effect.OpenAt: true}))
}

func (g *queryGoSource) nameFlockChecksOpen(fn queryFunc, binding *ast.AssignStmt, flock *ast.CallExpr) bool {
	errID, ok := binding.Lhs[1].(*ast.Ident)
	if !ok || errID.Obj == nil {
		return false
	}
	stmts := fn.node.Body.List
	next := slices.Index(stmts, ast.Stmt(binding)) + 1
	if next >= len(stmts) {
		return false
	}
	guard, ok := stmts[next].(*ast.IfStmt)
	if !ok || guard.Init != nil || guard.Else != nil || guard.End() >= flock.Pos() || len(guard.Body.List) != 1 {
		return false
	}
	if _, ok := guard.Body.List[0].(*ast.ReturnStmt); !ok {
		return false
	}
	return g.nameFlockNilComparison(fn, guard.Cond, errID.Obj, token.NEQ)
}

func (g *queryGoSource) checkNameFlockAcquire(fn queryFunc, call *ast.CallExpr, fd, file *ast.Object) error {
	loop, success, binding := g.nameFlockSuccess(fn, call)
	if success == nil {
		return fmt.Errorf("proof.effect: проверьте результат этого Flock перед выходом из цикла захвата")
	}
	var issue error
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if issue != nil {
			return false
		}
		inLoop := loop.Pos() <= node.Pos() && node.End() <= loop.End()
		switch n := node.(type) {
		case *ast.BranchStmt:
			if !nameInsideFunctionLiteral(parents) && (n.Tok == token.GOTO || n.Tok == token.BREAK && inLoop && n != success) {
				issue = fmt.Errorf("proof.effect: нельзя обойти ветвь успеха Flock")
			}
		case *ast.ReturnStmt:
			if n.Pos() < loop.End() && !nameInsideFunctionLiteral(parents) && !g.nameFlockFailureReturn(fn, binding, n, parents) {
				issue = fmt.Errorf("proof.effect: в обход успеха Flock допустим только возврат ошибки без дескриптора")
			}
		case *ast.Ident:
			if inLoop && n.Obj != nil && (n.Obj == fd || n.Obj == file) &&
				(n.Pos() < call.Pos() || n.End() > call.End()) && nameFlockCloseReturn(n, file, parents) == nil {
				issue = fmt.Errorf("proof.effect: повторный Flock должен использовать тот же открытый дескриптор")
			}
		}
		return issue == nil
	})
	if issue == nil && !g.nameFlockTransfersLock(fn, loop, fd, file) {
		return fmt.Errorf("proof.effect: после Flock укажите возврат того же открытого дескриптора под замком")
	}
	return issue
}

func (g *queryGoSource) nameFlockFailureReturn(fn queryFunc, binding *ast.AssignStmt, ret *ast.ReturnStmt, parents []ast.Node) bool {
	if len(ret.Results) != 2 {
		return false
	}
	handle, ok := ast.Unparen(ret.Results[0]).(*ast.Ident)
	if !ok || handle.Name != "nil" || handle.Obj != nil {
		return false
	}
	switch result := ast.Unparen(ret.Results[1]).(type) {
	case *ast.CallExpr:
		return g.namePackageSelector(fn, result.Fun, "errors", "New") || g.namePackageSelector(fn, result.Fun, "fmt", "Errorf")
	case *ast.Ident:
		if binding != nil {
			attemptErr := binding.Lhs[0].(*ast.Ident)
			if result.Obj == attemptErr.Obj && nameValueUnchangedWithin(fn.node.Body, binding, ret, result.Name) {
				return true
			}
		}
		return result.Obj != nil && slices.ContainsFunc(parents, func(node ast.Node) bool {
			guard, ok := node.(*ast.IfStmt)
			return ok && guard.Body.Pos() <= ret.Pos() && ret.End() <= guard.Body.End() &&
				g.nameFlockNilComparison(fn, guard.Cond, result.Obj, token.NEQ) &&
				nameValueUnchangedWithin(guard.Body, guard.Cond, ret, result.Name)
		})
	}
	return false
}

// Closing the file is safe on a branch that immediately returns from acquire.
func nameFlockCloseReturn(id *ast.Ident, file *ast.Object, parents []ast.Node) *ast.ReturnStmt {
	if id.Obj != file || len(parents) < 4 || nameInsideFunctionLiteral(parents) {
		return nil
	}
	stack := parents[len(parents)-4:]
	block, inBlock := stack[0].(*ast.BlockStmt)
	statement, standalone := stack[1].(*ast.ExprStmt)
	if !inBlock || !standalone || nameFlockCloseReceiver(statement.X) != id {
		return nil
	}
	next := slices.Index(block.List, ast.Stmt(statement)) + 1
	if next >= len(block.List) {
		return nil
	}
	ret, _ := block.List[next].(*ast.ReturnStmt)
	return ret
}

func nameFlockCloseReceiver(expr ast.Expr) *ast.Ident {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return nil
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Close" {
		return nil
	}
	receiver, _ := sel.X.(*ast.Ident)
	return receiver
}

// The acquired file can be returned directly or stored in the lock field
// of a fresh guard. Other uses could replace the file or release the lock.
func (g *queryGoSource) nameFlockTransfersLock(fn queryFunc, loop *ast.ForStmt, fd, file *ast.Object) bool {
	tail := fn.node.Body.List[slices.Index(fn.node.Body.List, ast.Stmt(loop))+1:]
	if file == nil || len(tail) == 0 {
		return false
	}
	allowed := map[*ast.Ident]bool{}
	resource := file
	if guard, held := g.nameFlockGuardBinding(fn, tail[0], file); guard != nil {
		resource = guard.Obj
		allowed[guard] = true
		allowed[held.Key.(*ast.Ident)] = true
		allowed[held.Value.(*ast.Ident)] = true
	}
	last, ok := tail[len(tail)-1].(*ast.ReturnStmt)
	block := &ast.BlockStmt{List: tail}
	if !ok || nameFlockReturnedResource(last, resource) == nil || !g.nameNestedFieldPrefix(fn, block, last) {
		return false
	}
	valid := true
	ast.PreorderStack(block, nil, func(node ast.Node, parents []ast.Node) bool {
		if !valid {
			return false
		}
		switch n := node.(type) {
		case *ast.ReturnStmt:
			if result := nameFlockReturnedResource(n, resource); result != nil {
				allowed[result] = true
			} else {
				valid = g.nameFlockFailureReturn(fn, nil, n, parents)
			}
		case *ast.AssignStmt:
			if resource != file && n.Tok == token.ASSIGN && len(n.Lhs) == 1 && len(n.Rhs) == 1 {
				if field, ok := n.Lhs[0].(*ast.SelectorExpr); ok && field.Sel.Name == "State" {
					if receiver, ok := field.X.(*ast.Ident); ok && receiver.Obj == resource {
						allowed[receiver] = true
					}
				}
			}
		case *ast.BinaryExpr:
			if resource != file && (n.Op == token.EQL || n.Op == token.NEQ) {
				for _, expr := range []ast.Expr{n.X, n.Y} {
					if member, ok := ast.Unparen(expr).(*ast.SelectorExpr); ok {
						if state, ok := member.X.(*ast.SelectorExpr); ok && state.Sel.Name == "State" {
							if receiver, ok := state.X.(*ast.Ident); ok && receiver.Obj == resource {
								allowed[receiver] = true
							}
						}
					}
				}
			}
		case *ast.ExprStmt:
			receiver := nameFlockCloseReceiver(n.X)
			valid = receiver != nil && receiver.Obj == resource
		case *ast.Ident:
			if n.Obj == fd || n.Obj == file || n.Obj == resource {
				cleanup := nameFlockCloseReturn(n, resource, parents)
				valid = allowed[n] || cleanup != nil && nameFlockReturnedResource(cleanup, resource) == nil
			}
		case *ast.IfStmt:
			valid = n.Init == nil
		case *ast.BlockStmt:
		case ast.Stmt, *ast.FuncLit:
			valid = false
		}
		return valid
	})
	return valid
}

func nameFlockReturnedResource(ret *ast.ReturnStmt, resource *ast.Object) *ast.Ident {
	if len(ret.Results) != 2 {
		return nil
	}
	value, ok := ast.Unparen(ret.Results[0]).(*ast.Ident)
	err, isName := ast.Unparen(ret.Results[1]).(*ast.Ident)
	if !ok || value.Obj != resource || !isName || err.Name != "nil" || err.Obj != nil {
		return nil
	}
	return value
}

func (g *queryGoSource) nameFlockGuardBinding(fn queryFunc, stmt ast.Stmt, file *ast.Object) (guard *ast.Ident, held *ast.KeyValueExpr) {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return nil, nil
	}
	guard, ok = assign.Lhs[0].(*ast.Ident)
	address, takesAddress := assign.Rhs[0].(*ast.UnaryExpr)
	if !ok || guard.Obj == nil || guard.Obj.Decl != assign || !takesAddress || address.Op != token.AND {
		return nil, nil
	}
	literal, ok := address.X.(*ast.CompositeLit)
	if !ok {
		return nil, nil
	}
	typeName, ok := literal.Type.(*ast.Ident)
	if !ok || typeName.Obj == nil {
		return nil, nil
	}
	decl, ok := typeName.Obj.Decl.(*ast.TypeSpec)
	if !ok || decl.Assign.IsValid() {
		return nil, nil
	}
	structure, ok := decl.Type.(*ast.StructType)
	if !ok {
		return nil, nil
	}
	field := nameNamedStructField(structure.Fields, "lock")
	if field == nil {
		return nil, nil
	}
	if !g.nameOSFileType(fn, field.Type) {
		return nil, nil
	}
	for _, expr := range literal.Elts {
		entry, ok := expr.(*ast.KeyValueExpr)
		if !ok {
			return nil, nil
		}
		if nameIdentifier(entry.Key) == "lock" {
			value, ok := entry.Value.(*ast.Ident)
			if !ok || value.Obj != file || held != nil {
				return nil, nil
			}
			held = entry
		}
	}
	if held == nil {
		return nil, nil
	}
	return guard, held
}

func (g *queryGoSource) nameFlockSuccess(fn queryFunc, call *ast.CallExpr) (*ast.ForStmt, *ast.BranchStmt, *ast.AssignStmt) {
	for _, stmt := range fn.node.Body.List {
		loop, ok := stmt.(*ast.ForStmt)
		if !ok || loop.Init != nil || loop.Cond != nil || loop.Post != nil {
			continue
		}
		for i, attempt := range loop.Body.List {
			binding, _ := attempt.(*ast.AssignStmt)
			guard, _ := attempt.(*ast.IfStmt)
			switch {
			case guard != nil:
				binding, _ = guard.Init.(*ast.AssignStmt)
			case binding != nil && i+1 < len(loop.Body.List):
				guard, _ = loop.Body.List[i+1].(*ast.IfStmt)
				if guard != nil && guard.Init != nil {
					guard = nil
				}
			}
			if binding == nil || len(binding.Rhs) != 1 || binding.Rhs[0] != call || len(binding.Lhs) != 1 ||
				(binding.Tok != token.ASSIGN && binding.Tok != token.DEFINE) || guard == nil || len(guard.Body.List) != 1 {
				continue
			}
			errID, ok := binding.Lhs[0].(*ast.Ident)
			jump, breaks := guard.Body.List[0].(*ast.BranchStmt)
			if ok && errID.Obj != nil && breaks && jump.Tok == token.BREAK && jump.Label == nil &&
				g.nameFlockNilComparison(fn, guard.Cond, errID.Obj, token.EQL) {
				return loop, jump, binding
			}
		}
	}
	return nil, nil, nil
}

func (g *queryGoSource) nameFlockNilComparison(fn queryFunc, expr ast.Expr, err *ast.Object, op token.Token) bool {
	cond, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok || cond.Op != op {
		return false
	}
	left, leftOK := ast.Unparen(cond.X).(*ast.Ident)
	right, rightOK := ast.Unparen(cond.Y).(*ast.Ident)
	if !leftOK || !rightOK {
		return false
	}
	if right.Obj == err {
		left, right = right, left
	}
	return left.Obj == err && right.Obj == nil && right.Name == "nil" && g.nameUniverseIdentifier(fn, "nil")
}

func (g *queryGoSource) nameFlockDescriptor(fn queryFunc, expr ast.Expr) (*ast.Ident, bool) {
	if id, ok := ast.Unparen(expr).(*ast.Ident); ok {
		return id, false
	}
	converted, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(converted.Args) != 1 || !g.nameFlockConversion(fn, converted, "int") {
		return nil, false
	}
	call, ok := ast.Unparen(converted.Args[0]).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Fd" {
		return nil, false
	}
	id, _ := sel.X.(*ast.Ident)
	return id, true
}

func (g *queryGoSource) nameFlockConversion(fn queryFunc, call *ast.CallExpr, name string) bool {
	id, ok := call.Fun.(*ast.Ident)
	return ok && id.Name == name && id.Obj == nil && g.nameUniverseIdentifier(fn, name)
}

func (g *queryGoSource) nameFlockStable(fn queryFunc, from, to ast.Node, fd *ast.Ident, wrapped, allowDeferredClose bool) (*ast.Object, bool) {
	var wrapper *ast.Object
	stable := true
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if !stable || node.Pos() >= to.Pos() {
			return false
		}
		id, ok := node.(*ast.Ident)
		if !ok || node.Pos() <= from.End() || id.Obj == nil {
			return true
		}
		if id.Obj == wrapper {
			stable = false
			return false
		}
		if id.Obj != fd.Obj {
			return true
		}
		// A direct Close deferred in this function cannot run before Flock.
		if wrapped && allowDeferredClose && len(parents) >= 3 {
			deferred, ok := parents[len(parents)-3].(*ast.DeferStmt)
			if ok && slices.Contains(fn.node.Body.List, ast.Stmt(deferred)) && nameFlockCloseReceiver(deferred.Call) == id {
				return true
			}
		}
		if !wrapped && wrapper == nil && len(parents) >= 3 {
			cast, castOK := parents[len(parents)-1].(*ast.CallExpr)
			newFile, newOK := parents[len(parents)-2].(*ast.CallExpr)
			assign, assignOK := parents[len(parents)-3].(*ast.AssignStmt)
			if castOK && len(cast.Args) == 1 && cast.Args[0] == id && g.nameFlockConversion(fn, cast, "uintptr") &&
				newOK && len(newFile.Args) == 2 && newFile.Args[0] == cast && g.namePackageSelector(fn, newFile.Fun, "os", "NewFile") &&
				assignOK && len(assign.Rhs) == 1 && assign.Rhs[0] == newFile && len(assign.Lhs) == 1 && assign.Tok == token.DEFINE {
				if name, ok := assign.Lhs[0].(*ast.Ident); ok && name.Obj != nil {
					wrapper = name.Obj
					return true
				}
			}
		}
		stable = false
		return false
	})
	return wrapper, stable
}
