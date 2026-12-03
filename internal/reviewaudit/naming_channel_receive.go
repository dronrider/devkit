package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

func (g *queryGoSource) channelReceive(reader queryFunc, proof *NameChannelWrite, pending, field, mutex, resolve string) error {
	fn, err := g.declaration(proof.Register)
	if err != nil {
		return err
	}
	if !g.channelSameReceiverType(reader, fn) {
		return fmt.Errorf("write_evidence.channel: регистрация должна идти на экземпляре того же типа")
	}
	owner := channelReceiver(fn)
	register, _ := channelNodeAt[*ast.AssignStmt](g, fn, proof.RegisterAt)
	if register == nil || !channelTopLevel(fn, register) || !g.nameOperationReachable(fn, register) ||
		register.Tok != token.ASSIGN || len(register.Lhs) != 1 || len(register.Rhs) != 1 {
		return fmt.Errorf("write_evidence.channel: нужна достижимая регистрация запроса")
	}
	index, ok := ast.Unparen(register.Lhs[0]).(*ast.IndexExpr)
	if !ok || channelSelector(index.X, owner) != pending {
		return fmt.Errorf("write_evidence.channel: нужна регистрация в той же карте экземпляра")
	}
	key := channelIdent(index.Index)
	if !g.channelRequestID(fn, key, register, mutex) {
		return fmt.Errorf("write_evidence.channel: ключ регистрации должен быть свежим id того же экземпляра")
	}
	record, ok := ast.Unparen(register.Rhs[0]).(*ast.CompositeLit)
	if !ok {
		return fmt.Errorf("write_evidence.channel: нужна запись запроса с полем канала")
	}
	var binding *ast.Object
	for _, item := range record.Elts {
		if entry, ok := item.(*ast.KeyValueExpr); ok && nameIdentifier(entry.Key) == field {
			binding = channelIdent(entry.Value)
		}
	}
	comm, parents := channelNodeAt[*ast.CommClause](g, fn, proof.ReceiveAt)
	receive, received := channelReceiveExpr(comm)
	if !channelSameIdent(receive, binding) || !g.channelFresh(fn, binding, register) {
		return fmt.Errorf("write_evidence.channel: нужен приём из того же свежего канала, который зарегистрирован")
	}
	if len(parents) != 3 || !g.nameNestedFieldPrefix(fn, fn.node.Body, parents[1]) {
		return fmt.Errorf("write_evidence.channel: приём должен идти из достижимого select в методе регистрации")
	}
	if selectStmt, ok := parents[1].(*ast.SelectStmt); !ok || !g.channelSelect(fn, selectStmt, comm) {
		return fmt.Errorf("write_evidence.channel: нужен case приёма внутри select")
	}
	if !channelReceiverIntact(fn, comm) || !channelStable(fn.node.Body, register, comm, binding, owner, key) ||
		channelReferenceBetween(fn.node.Body, register, comm, binding) ||
		!g.channelRegistrationRetained(fn, register, comm, owner, key, pending) {
		return fmt.Errorf("write_evidence.channel: до приёма обнаружена подмена ключа, записи или канала")
	}
	if !g.channelReturnReply(fn, comm, received) {
		return fmt.Errorf("write_evidence.channel: ветвь приёма должна вернуть полученный ответ или его поле")
	}
	if err := g.channelMarshalRequest(fn, register, comm, key, owner, mutex, resolve); err != nil {
		return err
	}
	return nil
}

func channelReceiveExpr(clause *ast.CommClause) (ast.Expr, *ast.Object) {
	if clause == nil {
		return nil, nil
	}
	assign, ok := clause.Comm.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return nil, nil
	}
	receive, ok := ast.Unparen(assign.Rhs[0]).(*ast.UnaryExpr)
	if !ok || receive.Op != token.ARROW {
		return nil, nil
	}
	return receive.X, channelIdent(assign.Lhs[0])
}

func (g *queryGoSource) channelReturnReply(fn queryFunc, receipt *ast.CommClause, reply *ast.Object) bool {
	if reply == nil || len(receipt.Body) == 0 {
		return false
	}
	last, ok := receipt.Body[len(receipt.Body)-1].(*ast.ReturnStmt)
	if !ok || len(last.Results) == 0 || len(last.Results) > 2 ||
		(len(last.Results) == 2 && !channelBuiltin(g, fn, last.Results[1], "nil")) {
		return false
	}
	if len(receipt.Body) == 1 {
		return channelSameIdent(last.Results[0], reply)
	}
	payload := channelSelector(last.Results[0], reply)
	if payload == "" {
		return false
	}
	nilGuard := false
	for _, statement := range receipt.Body[:len(receipt.Body)-1] {
		branch, ok := statement.(*ast.IfStmt)
		if !ok || !channelGuardExit(branch) || len(branch.Body.List) != 1 ||
			!g.channelReturnsNil(fn, branch.Body.List[0]) {
			return false
		}
		if !nilGuard {
			if !channelComparison(g, fn, branch.Cond, token.EQL, reply, "nil") {
				return false
			}
			nilGuard = true
			continue
		}
		test, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
		if !ok || test.Op != token.NEQ || !channelBuiltin(g, fn, test.Y, "nil") {
			return false
		}
		field := channelSelector(test.X, reply)
		if field == "" || field == payload {
			return false
		}
	}
	return nilGuard
}

func (g *queryGoSource) channelReturnsNil(fn queryFunc, statement ast.Stmt) bool {
	ret, ok := statement.(*ast.ReturnStmt)
	return ok && len(ret.Results) > 0 && channelBuiltin(g, fn, ret.Results[0], "nil")
}

func channelDefinition(value *ast.Object) *ast.AssignStmt {
	if value == nil {
		return nil
	}
	define, ok := value.Decl.(*ast.AssignStmt)
	if !ok || define.Tok != token.DEFINE || len(define.Lhs) != 1 || len(define.Rhs) != 1 {
		return nil
	}
	return define
}

func (g *queryGoSource) channelRequestID(fn queryFunc, key *ast.Object, register *ast.AssignStmt, mutex string) bool {
	define := channelDefinition(key)
	if define == nil || !channelTopLevel(fn, define) || !g.nameOperationReachable(fn, define) ||
		!channelStable(fn.node.Body, define, register, key, channelReceiver(fn)) {
		return false
	}
	field := channelSelector(define.Rhs[0], channelReceiver(fn))
	i := slices.Index(fn.node.Body.List, ast.Stmt(define))
	if i == 0 || field == "" {
		return false
	}
	increment, ok := fn.node.Body.List[i-1].(*ast.IncDecStmt)
	return ok && increment.Tok == token.INC && channelSelector(increment.X, channelReceiver(fn)) == field &&
		g.channelMutexIs(fn, fn.node.Body, register, mutex) && g.channelMutexIs(fn, fn.node.Body, increment, mutex)
}

func (g *queryGoSource) channelFresh(fn queryFunc, binding *ast.Object, register ast.Node) bool {
	makeChannel := channelDefinition(binding)
	if makeChannel == nil || !channelTopLevel(fn, makeChannel) || !g.nameOperationReachable(fn, makeChannel) ||
		!channelStable(fn.node.Body, makeChannel, register, binding) ||
		channelReferenceBetween(fn.node.Body, makeChannel, register, binding) {
		return false
	}
	makeCall, ok := makeChannel.Rhs[0].(*ast.CallExpr)
	if !ok || len(makeCall.Args) != 2 || !channelBuiltin(g, fn, makeCall.Fun, "make") {
		return false
	}
	typ, ok := makeCall.Args[0].(*ast.ChanType)
	return ok && typ.Dir == ast.SEND|ast.RECV && sameNameExpression(makeCall.Args[1], "1")
}

func channelReferenceBetween(body, from, to ast.Node, binding *ast.Object) bool {
	for n := range ast.Preorder(body) {
		if id, ok := n.(*ast.Ident); ok && id.Pos() > from.End() && id.Pos() < to.Pos() && binding != nil && id.Obj == binding {
			return true
		}
	}
	return false
}

func (g *queryGoSource) channelRegistrationRetained(fn queryFunc, register, receive ast.Node, owner, key *ast.Object, pending string) bool {
	clear := false
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if clear || node.Pos() >= receive.Pos() {
			return false
		}
		sel, ok := node.(*ast.SelectorExpr)
		if !ok || channelSelector(sel, owner) != pending ||
			(register.Pos() <= node.Pos() && node.End() <= register.End()) {
			return true
		}
		// A failed encode may discard the registration before returning. Passing
		// the map anywhere else leaves the identity of the entry unverified.
		clear = true
		if len(parents) < 3 {
			return false
		}
		call, ok := parents[len(parents)-1].(*ast.CallExpr)
		if !ok || len(call.Args) != 2 || call.Args[0] != sel || !channelSameIdent(call.Args[1], key) ||
			!channelBuiltin(g, fn, call.Fun, "delete") {
			return false
		}
		statement := nameEnclosingStatement(parents, call)
		for _, guard := range channelConditions(parents, call) {
			if channelGuardExit(guard) && channelTopLevel(fn, guard) &&
				slices.ContainsFunc(guard.Body.List, func(stmt ast.Stmt) bool { return stmt == statement }) {
				clear = false
			}
		}
		return !clear
	})
	return !clear
}

func (g *queryGoSource) channelMarshalRequest(fn queryFunc, register, receipt ast.Node, key, owner *ast.Object, mutex, resolve string) error {
	for _, stmt := range fn.node.Body.List {
		define, ok := stmt.(*ast.AssignStmt)
		if !ok || define.Pos() <= register.End() || define.Pos() >= receipt.Pos() ||
			define.Tok != token.DEFINE || len(define.Lhs) != 2 || len(define.Rhs) != 1 {
			continue
		}
		call, ok := define.Rhs[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !g.namePackageSelector(fn, call.Fun, "encoding/json", "Marshal") ||
			!channelEncodedID(call.Args[0], key) {
			continue
		}
		write := g.channelWriteLine(fn, define, receipt, owner)
		if write == nil {
			continue
		}
		if !g.channelWriteOutcome(fn, write, receipt, owner, key, mutex, resolve) {
			return fmt.Errorf("write_evidence.channel: отказ записи должен снять запрос по тому же id, успешная передача должна вести к приёму")
		}
		return nil
	}
	return fmt.Errorf("write_evidence.channel: запрос должен передавать в JSON тот же id, по которому записан канал")
}

func channelEncodedID(expr ast.Expr, key *ast.Object) bool {
	envelope, ok := ast.Unparen(expr).(*ast.CompositeLit)
	if !ok {
		return false
	}
	typ, ok := envelope.Type.(*ast.StructType)
	if !ok || len(envelope.Elts) != len(typ.Fields.List) {
		return false
	}
	found := false
	for i, field := range typ.Fields.List {
		if len(field.Names) != 1 {
			return false
		}
		if channelJSONName(field) == "id" {
			if found || channelJSONString(field) || !sameNameExpression(field.Type, "int64") || !channelSameIdent(envelope.Elts[i], key) {
				return false
			}
			found = true
		}
	}
	return found
}

func (g *queryGoSource) channelWriteLine(fn queryFunc, define *ast.AssignStmt, receipt ast.Node, owner *ast.Object) *ast.AssignStmt {
	body, marshalErr := channelIdent(define.Lhs[0]), channelIdent(define.Lhs[1])
	checked := false
	for _, stmt := range fn.node.Body.List {
		if stmt.Pos() <= define.End() || stmt.Pos() >= receipt.Pos() {
			continue
		}
		if guard, ok := stmt.(*ast.IfStmt); ok && channelGuardExit(guard) &&
			channelComparison(g, fn, guard.Cond, token.NEQ, marshalErr, "nil") &&
			channelStable(fn.node.Body, define, guard, marshalErr) {
			checked = true
		}
		assign, ok := stmt.(*ast.AssignStmt)
		if !checked || !ok || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 {
			continue
		}
		write, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok || len(write.Args) != 1 {
			continue
		}
		writer, ok := write.Fun.(*ast.SelectorExpr)
		if !ok || writer.Sel.Name != "Write" || channelSelector(writer.X, owner) == "" {
			continue
		}
		line, ok := write.Args[0].(*ast.CallExpr)
		if ok && len(line.Args) == 2 && channelBuiltin(g, fn, line.Fun, "append") &&
			channelSameIdent(line.Args[0], body) && sameNameExpression(line.Args[1], `'\n'`) &&
			channelStable(fn.node.Body, define, write, body) &&
			!channelReferenceBetween(fn.node.Body, define, write, body) && g.nameOperationReachable(fn, write) {
			return assign
		}
	}
	return nil
}

func (g *queryGoSource) channelWriteOutcome(fn queryFunc, write *ast.AssignStmt, receipt ast.Node, owner, key *ast.Object, mutex, resolve string) bool {
	if !g.channelMutexIs(fn, fn.node.Body, write, mutex) {
		return false
	}
	err := channelIdent(write.Lhs[1])
	i := slices.Index(fn.node.Body.List, ast.Stmt(write))
	if i < 0 || i+3 >= len(fn.node.Body.List) {
		return false
	}
	field, method := channelReceiverFieldMethodNames(fn, fn.node.Body.List[i+1])
	if field != mutex || method != "Unlock" {
		return false
	}
	branch, ok := fn.node.Body.List[i+2].(*ast.IfStmt)
	if !ok || !channelGuardExit(branch) || len(branch.Body.List) != 2 ||
		!channelComparison(g, fn, branch.Cond, token.NEQ, err, "nil") ||
		!channelStable(fn.node.Body, write, branch, err) ||
		!g.channelReturnsNil(fn, branch.Body.List[1]) {
		return false
	}
	stmt, ok := branch.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := stmt.X.(*ast.CallExpr)
	if !ok || channelSelector(call.Fun, owner) != resolve || len(call.Args) != 2 ||
		!channelSameIdent(call.Args[0], key) || !channelBuiltin(g, fn, call.Args[1], "nil") {
		return false
	}
	next, ok := fn.node.Body.List[i+3].(*ast.SelectStmt)
	return ok && next.Pos() < receipt.Pos() && receipt.End() < next.End()
}

func (g *queryGoSource) channelSelect(fn queryFunc, selectStmt *ast.SelectStmt, receipt *ast.CommClause) bool {
	for _, stmt := range selectStmt.Body.List {
		if stmt == receipt {
			continue
		}
		clause, ok := stmt.(*ast.CommClause)
		if !ok {
			return false
		}
		expr, ok := clause.Comm.(*ast.ExprStmt)
		if !ok {
			return false
		}
		receive, ok := ast.Unparen(expr.X).(*ast.UnaryExpr)
		if !ok || receive.Op != token.ARROW {
			return false
		}
		timer, ok := ast.Unparen(receive.X).(*ast.CallExpr)
		if !ok || !g.namePackageSelector(fn, timer.Fun, "time", "After") || len(timer.Args) != 1 || !g.channelTimeout(fn, timer.Args[0]) {
			return false
		}
	}
	return true
}

func (g *queryGoSource) channelTimeout(fn queryFunc, expr ast.Expr) bool {
	if param := nameFileParameter(fn, expr); param != nil {
		field, ok := param.Decl.(*ast.Field)
		return ok && g.namePackageSelector(fn, field.Type, "time", "Duration")
	}
	for _, unit := range []string{"Nanosecond", "Microsecond", "Millisecond", "Second", "Minute", "Hour"} {
		if g.namePackageSelector(fn, expr, "time", unit) {
			return true
		}
	}
	return false
}
