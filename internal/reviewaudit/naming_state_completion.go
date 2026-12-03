package reviewaudit

import (
	"go/ast"
	"go/token"
	"go/types"
)

// A receive before cleanup needs a producer. Follow the returned object from
// its factory to the worker that closes its channel on process completion.
func (s *nameStateSource) completionChannel(writer queryFunc, stmt ast.Stmt, drain *Evidence) bool {
	line, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	recv, ok := line.X.(*ast.UnaryExpr)
	if !ok || recv.Op != token.ARROW {
		return false
	}
	field, ok := recv.X.(*ast.SelectorExpr)
	if !ok || s.selection(field) == nil {
		return false
	}
	binding := s.object(field.X)
	if binding == nil {
		return false
	}
	for _, stmt := range writer.node.Body.List {
		decl, ok := stmt.(*ast.AssignStmt)
		if !ok || decl.Tok != token.DEFINE || len(decl.Rhs) != 1 || len(decl.Lhs) == 0 || s.object(decl.Lhs[0]) != binding || decl.End() >= recv.Pos() {
			continue
		}
		create, ok := decl.Rhs[0].(*ast.CallExpr)
		if !ok || !s.stable(writer.node.Body, decl.End(), recv.End(), field) {
			return false
		}
		factory, ok := s.completionMethod(create.Fun)
		return ok && s.channelFromFactory(factory, s.selection(field).Obj(), drain)
	}
	return false
}

func (s *nameStateSource) completionMethod(method ast.Expr) (queryFunc, bool) {
	object := s.object(method)
	if sel := s.selection(method); sel != nil && sel.Kind() == types.MethodVal {
		object = sel.Obj()
	}
	for file, tree := range s.files {
		for _, decl := range tree.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Body != nil && object != nil && s.Defs[fn.Name] == object {
				file.node = fn
				return file, true
			}
		}
	}
	return queryFunc{}, false
}

func (s *nameStateSource) channelFromFactory(fn queryFunc, field types.Object, drain *Evidence) bool {
	body := fn.node.Body.List
	if len(body) < 3 {
		return false
	}
	ret, ok := body[len(body)-1].(*ast.ReturnStmt)
	if !ok || !s.stateSuccessfulReturn(ret) || len(ret.Results) == 0 {
		return false
	}
	instance := s.object(ret.Results[0])
	if instance == nil {
		return false
	}
	var construction ast.Expr
	var created token.Pos
	for _, stmt := range body[:len(body)-1] {
		if decl, ok := stmt.(*ast.AssignStmt); ok && len(decl.Lhs) == 1 && len(decl.Rhs) == 1 && s.object(decl.Lhs[0]) == instance {
			if created != 0 || decl.Tok != token.DEFINE || !s.freshChannelField(decl.Rhs[0], field) {
				return false
			}
			created = decl.End()
			construction = decl.Rhs[0]
		}
	}
	if created == 0 || !s.stable(fn.node.Body, created, ret.Pos(), ret.Results[0]) {
		return false
	}
	for n := range ast.Preorder(fn.node.Body) {
		if sel, ok := n.(*ast.SelectorExpr); ok && n.Pos() > created && s.selection(sel) != nil && s.selection(sel).Obj() == field {
			return false
		}
	}
	// Launch immediately before returning the instance to its observer.
	launch, ok := body[len(body)-2].(*ast.ExprStmt)
	if !ok || launch.Pos() < created {
		return false
	}
	call, ok := launch.X.(*ast.CallExpr)
	if !ok || !s.waitGroupGo(call) || !s.reachable(fn, call) {
		return false
	}
	method, ok := call.Args[0].(*ast.SelectorExpr)
	if !ok || s.object(method.X) != instance {
		return false
	}
	worker, ok := s.completionMethod(method)
	return ok && s.workerClosesChannel(worker, field, fn, construction, drain)
}

func (s *nameStateSource) freshChannelField(expr ast.Expr, field types.Object) bool {
	ptr, ok := expr.(*ast.UnaryExpr)
	if !ok || ptr.Op != token.AND {
		return false
	}
	lit, ok := ptr.X.(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, el := range lit.Elts {
		pair, ok := el.(*ast.KeyValueExpr)
		if !ok || s.object(pair.Key) != field {
			continue
		}
		makeCall, ok := pair.Value.(*ast.CallExpr)
		if !ok || s.object(makeCall.Fun) != types.Universe.Lookup("make") || len(makeCall.Args) != 1 {
			return false
		}
		_, ok = makeCall.Args[0].(*ast.ChanType)
		return ok
	}
	return false
}

func (s *nameStateSource) workerClosesChannel(fn queryFunc, field types.Object, factory queryFunc, construction ast.Expr, drain *Evidence) bool {
	body := fn.node.Body.List
	if len(body) < 2 || fn.node.Recv == nil || fn.node.Recv.NumFields() != 1 {
		return false
	}
	first, ok := body[0].(*ast.AssignStmt)
	if !ok || len(first.Rhs) != 1 || len(first.Lhs) != 1 {
		return false
	}
	wait, ok := first.Rhs[0].(*ast.CallExpr)
	if !ok || len(wait.Args) != 0 {
		return false
	}
	waitOn, ok := wait.Fun.(*ast.SelectorExpr)
	if !ok || waitOn.Sel.Name != "Wait" {
		return false
	}
	cmd, ok := waitOn.X.(*ast.SelectorExpr)
	if !ok || !channelSameIdent(cmd.X, channelReceiver(fn)) || !s.startedCommand(factory, construction, cmd.Sel.Name) ||
		s.selection(cmd) == nil || !s.completionFieldsStable(s.selection(cmd).Obj(), field, s.TypeOf(cmd.X)) {
		return false
	}
	// Both success and failure must reach the notification. Only local
	// formatting of the error is allowed between Wait and the call.
	labels := map[types.Object]bool{}
	for _, stmt := range body[1 : len(body)-1] {
		switch n := stmt.(type) {
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE || len(n.Lhs) != 1 || len(n.Rhs) != 1 {
				return false
			}
			id := s.object(n.Lhs[0])
			lit, ok := n.Rhs[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING || id == nil {
				return false
			}
			labels[id] = true
		case *ast.IfStmt:
			test, ok := n.Cond.(*ast.BinaryExpr)
			if !ok || n.Init != nil || n.Else != nil || test.Op != token.NEQ ||
				!s.sameStorage(test.X, first.Lhs[0]) || !s.namePointerBuiltin(fn, test.Y, "nil") ||
				!s.formatsCompletionError(n.Body, first.Lhs[0], labels) {
				return false
			}
		default:
			return false
		}
	}
	last, ok := body[len(body)-1].(*ast.ExprStmt)
	if !ok {
		return false
	}
	notify, ok := last.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	for _, arg := range notify.Args {
		switch arg.(type) {
		case *ast.Ident, *ast.BasicLit:
		default:
			return false
		}
	}
	method, ok := notify.Fun.(*ast.SelectorExpr)
	if !ok || !channelSameIdent(method.X, channelReceiver(fn)) {
		return false
	}
	closeFn, ok := s.completionMethod(method)
	return ok && s.closesChannelField(closeFn, field, drain)
}

func (s *nameStateSource) formatsCompletionError(block *ast.BlockStmt, processError ast.Expr, labels map[types.Object]bool) bool {
	for _, stmt := range block.List {
		set, ok := stmt.(*ast.AssignStmt)
		if !ok || set.Tok != token.ASSIGN || len(set.Rhs) != 1 || len(set.Lhs) != 1 || !labels[s.object(set.Lhs[0])] {
			return false
		}
		call, ok := set.Rhs[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "Error" || !s.sameStorage(method.X, processError) {
			return false
		}
	}
	return true
}

func (s *nameStateSource) completionFieldsStable(cmd, signal types.Object, instance types.Type) bool {
	changed := func(expr ast.Expr) bool {
		if field := s.selection(expr); field != nil && (field.Obj() == cmd || field.Obj() == signal) {
			return true
		}
		if ptr, ok := ast.Unparen(expr).(*ast.StarExpr); ok && types.Identical(s.TypeOf(ptr.X), instance) {
			return true
		}
		return false
	}
	for _, tree := range s.files {
		for n := range ast.Preorder(tree) {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for _, left := range n.Lhs {
					if changed(left) {
						return false
					}
				}
			case *ast.UnaryExpr:
				if n.Op == token.AND && changed(n.X) {
					return false
				}
			case *ast.RangeStmt:
				if changed(n.Key) || changed(n.Value) {
					return false
				}
			}
		}
	}
	return true
}

// Check that the factory stores the same child process it successfully started.
func (s *nameStateSource) startedCommand(factory queryFunc, construction ast.Expr, field string) bool {
	ptr, ok := construction.(*ast.UnaryExpr)
	if !ok {
		return false
	}
	lit, ok := ptr.X.(*ast.CompositeLit)
	if !ok {
		return false
	}
	var cmd ast.Expr
	for _, el := range lit.Elts {
		pair, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		id, ok := pair.Key.(*ast.Ident)
		if ok && id.Name == field {
			cmd = pair.Value
		}
	}
	if s.object(cmd) == nil {
		return false
	}
	var made token.Pos
	for _, stmt := range factory.node.Body.List {
		if stmt.Pos() >= construction.Pos() {
			break
		}
		switch n := stmt.(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) != 1 || len(n.Rhs) != 1 || n.Tok != token.DEFINE || !s.sameStorage(n.Lhs[0], cmd) {
				continue
			}
			call, ok := n.Rhs[0].(*ast.CallExpr)
			if !ok || !s.namePackageSelector(factory, call.Fun, "os/exec", "Command") && !s.namePackageSelector(factory, call.Fun, "os/exec", "CommandContext") {
				return false
			}
			made = n.End()
		case *ast.IfStmt:
			init, ok := n.Init.(*ast.AssignStmt)
			if made == 0 || !ok || len(init.Rhs) != 1 || len(init.Lhs) != 1 || n.Else != nil || len(n.Body.List) != 1 {
				continue
			}
			call, ok := init.Rhs[0].(*ast.CallExpr)
			if !ok || len(call.Args) != 0 {
				continue
			}
			op, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || op.Sel.Name != "Start" || !s.sameStorage(op.X, cmd) {
				continue
			}
			test, ok := n.Cond.(*ast.BinaryExpr)
			ret, exit := n.Body.List[0].(*ast.ReturnStmt)
			return ok && test.Op == token.NEQ && s.sameStorage(test.X, init.Lhs[0]) && s.namePointerBuiltin(factory, test.Y, "nil") &&
				exit && len(ret.Results) == 2 && s.namePointerBuiltin(factory, ret.Results[0], "nil") && s.stable(factory.node.Body, made, construction.Pos(), cmd)
		}
	}
	return false
}

func (s *nameStateSource) closesChannelField(fn queryFunc, field types.Object, drain *Evidence) bool {
	body := fn.node.Body.List
	if len(body) != 1 {
		return false
	}
	line, ok := body[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := line.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	once, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || once.Sel.Name != "Do" || !s.channelSyncField(fn, channelSelector(once.X, channelReceiver(fn)), "Once") {
		return false
	}
	lit, ok := call.Args[0].(*ast.FuncLit)
	if !ok || len(lit.Body.List) == 0 {
		return false
	}
	end, ok := lit.Body.List[len(lit.Body.List)-1].(*ast.ExprStmt)
	if !ok || !s.completionPrefix(fn, lit.Body, end, drain) {
		return false
	}
	closeCall, ok := end.X.(*ast.CallExpr)
	if !ok || len(closeCall.Args) != 1 || s.object(closeCall.Fun) != types.Universe.Lookup("close") {
		return false
	}
	sel, ok := closeCall.Args[0].(*ast.SelectorExpr)
	return ok && channelSameIdent(sel.X, channelReceiver(fn)) && s.selection(sel) != nil && s.selection(sel).Obj() == field && s.stable(lit.Body, lit.Body.Pos(), end.Pos(), sel)
}

func (s *nameStateSource) completionPrefix(fn queryFunc, block *ast.BlockStmt, end ast.Stmt, drain *Evidence) bool {
	held, balanced := s.channelMutexAt(fn, block, end)
	if !balanced || held != "" {
		return false
	}
	for _, stmt := range block.List {
		if stmt == end {
			return true
		}
		switch n := stmt.(type) {
		case *ast.ExprStmt:
			if field, method := channelMutexMethod(fn, stmt); field != "" && (method == "Lock" || method == "Unlock") {
				continue
			}
			call, ok := n.X.(*ast.CallExpr)
			if !ok || s.object(call.Fun) != types.Universe.Lookup("clear") || len(call.Args) != 1 || channelSelector(call.Args[0], channelReceiver(fn)) == "" {
				return false
			}
		case *ast.AssignStmt:
			if n.Tok != token.ASSIGN || len(n.Lhs) != 1 || len(n.Rhs) != 1 || channelSelector(n.Lhs[0], channelReceiver(fn)) == "" {
				return false
			}
			if _, ok := n.Rhs[0].(*ast.Ident); !ok {
				return false
			}
		case *ast.RangeStmt:
			// A nonempty map must contain exclusively the buffered reply channels
			// verified by the registration and delivery proof.
			t := s.TypeOf(n.X)
			if t == nil {
				return false
			}
			if _, ok := t.Underlying().(*types.Map); !ok || channelSelector(n.X, channelReceiver(fn)) == "" || len(n.Body.List) != 1 {
				return false
			}
			send, ok := n.Body.List[0].(*ast.SendStmt)
			key, hasValue := n.Value.(*ast.Ident)
			if !ok || !hasValue || channelSelector(send.Chan, key.Obj) == "" || !s.namePointerBuiltin(fn, send.Value, "nil") || !s.registeredReplyDrain(fn, n, send, drain) {
				return false
			}
		default:
			return false
		}
	}
	return false
}
