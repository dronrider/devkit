package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strings"
)

// NameChannelWrite connects a reply to its registration, receipt and EOF path.
type NameChannelWrite struct {
	Register   string        `json:"register"`
	RegisterAt string        `json:"register_at"`
	ReceiveAt  string        `json:"receive_at"`
	EOF        NameWriteCall `json:"eof"`
	EOFSendAt  string        `json:"eof_send_at"`
}

func checkNameChannelWrite(e Evidence, declaration string, words []string, source *evidenceSource) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	if e.Check != "writes" || e.Result != "checked" || e.ResultEvidence != nil || pair == nil ||
		w.File != nil || w.Callback != nil || w.Python != nil || len(w.Calls) != 1 ||
		pair.Proof != nil || pair.EquivalentAt != "" || pair.EquivalentFlow != nil {
		return fmt.Errorf("write_evidence.channel: укажите одну проверку writes с результатом checked и одним переходом к отправке")
	}
	if err := checkNameWord(w.Word, words); err != nil {
		return err
	}
	if err := checkExpectedObject(pair.Expected, *w.Word, words); err != nil {
		return err
	}
	if len(pair.Expected) == 0 && strings.TrimSpace(pair.NoExpectationReason) == "" {
		return fmt.Errorf("expected: объясните в no_expectation_reason, почему имя не называет объект")
	}
	g := newQueryGoSource(source)
	reader, err := g.declaration(declaration)
	if err != nil {
		return err
	}
	writer, resolve, parents, err := g.channelMethod(reader, w.Calls[0])
	if err != nil {
		return err
	}
	input, err := g.channelReadReply(reader, resolve, parents)
	if err != nil {
		return err
	}
	pending, field, mutex, err := g.channelSend(writer, w, pair)
	if err != nil {
		return err
	}
	if err := g.channelReceive(reader, w.Channel, pending, field, mutex, writer.node.Name.Name); err != nil {
		return err
	}
	if err := g.channelReadFailure(reader, w.Channel, input, pending, field, mutex); err != nil {
		return err
	}
	return checkNamePromisedWrite(e, reader)
}

// Calls, sends and assignments are anchored to uniquely identified nodes on the
// stated line. Line matching follows the existing Go evidence locations.
func channelNodeAt[N ast.Node](g *queryGoSource, fn queryFunc, ref string) (N, []ast.Node) {
	var found N
	file, line, base, err := evidenceLocation(ref)
	if err != nil || file != fn.file || base != fn.base {
		return found, nil
	}
	var parents []ast.Node
	count := 0
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, stack []ast.Node) bool {
		if match, ok := n.(N); ok && g.fset.Position(n.Pos()).Line == line {
			found, parents = match, slices.Clone(stack)
			count++
		}
		return true
	})
	if count != 1 {
		var zero N
		return zero, nil
	}
	return found, parents
}

func channelIdent(expr ast.Expr) *ast.Object {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok || id.Name == "_" {
		return nil
	}
	return id.Obj
}

func channelSameIdent(expr ast.Expr, id *ast.Object) bool {
	return id != nil && channelIdent(expr) == id
}

func channelReceiver(fn queryFunc) *ast.Object {
	if fn.node.Recv == nil || len(fn.node.Recv.List) != 1 {
		return nil
	}
	field := fn.node.Recv.List[0]
	if _, ok := field.Type.(*ast.StarExpr); !ok || len(field.Names) != 1 {
		return nil
	}
	return field.Names[0].Obj
}

func (g *queryGoSource) channelSameReceiverType(a, b queryFunc) bool {
	if a.base != b.base || path.Dir(a.file) != path.Dir(b.file) ||
		channelReceiver(a) == nil || channelReceiver(b) == nil || recvType(a.node) != recvType(b.node) {
		return false
	}
	first, err := g.parseFile(a.file, a.base)
	if err != nil {
		return false
	}
	second, err := g.parseFile(b.file, b.base)
	return err == nil && first.Name.Name == second.Name.Name
}

func (g *queryGoSource) channelMethod(reader queryFunc, hop NameWriteCall) (queryFunc, *ast.CallExpr, []ast.Node, error) {
	target, err := g.nameWriteFunction(reader, []NameWriteCall{hop})
	if err != nil {
		return target, nil, nil, err
	}
	call, parents, err := g.call(reader, hop.At, func(fun ast.Expr) bool { return calledName(fun) == target.node.Name.Name })
	if err != nil {
		return target, nil, nil, err
	}
	receiver, ok := call.Fun.(*ast.SelectorExpr)
	// Calls use the declared method receiver, never a value of the right type
	// obtained from a different expression.
	if !ok || !g.channelSameReceiverType(reader, target) ||
		!channelSameIdent(receiver.X, channelReceiver(reader)) || hop.ReceiverAt != "" {
		return target, nil, nil, fmt.Errorf("write_evidence.channel: вызов должен использовать тот же экземпляр получателя")
	}
	if !g.nameOperationReachable(reader, call) || !channelReceiverIntact(reader, call) ||
		!channelStable(reader.node.Body, reader.node.Recv, call, channelIdent(receiver.X)) {
		return target, nil, nil, fmt.Errorf("write_evidence.channel: нужен достижимый вызов без подмены экземпляра")
	}
	return target, call, parents, nil
}

func channelSelector(expr ast.Expr, owner *ast.Object) string {
	if sel, ok := ast.Unparen(expr).(*ast.SelectorExpr); ok && channelSameIdent(sel.X, owner) {
		return sel.Sel.Name
	}
	return ""
}

func channelIndexedFieldName(expr ast.Expr, owner, key *ast.Object) string {
	if idx, ok := ast.Unparen(expr).(*ast.IndexExpr); ok && channelSameIdent(idx.Index, key) {
		return channelSelector(idx.X, owner)
	}
	return ""
}

func channelParams(fn queryFunc) []*ast.Object {
	var result []*ast.Object
	for _, field := range fn.node.Type.Params.List {
		for _, p := range field.Names {
			result = append(result, p.Obj)
		}
	}
	return result
}

func channelTopLevel(fn queryFunc, op ast.Stmt) bool {
	return slices.Contains(fn.node.Body.List, op)
}

func channelGuardExit(node *ast.IfStmt) bool {
	if node.Else != nil || node.Init != nil || len(node.Body.List) == 0 {
		return false
	}
	_, returns := node.Body.List[len(node.Body.List)-1].(*ast.ReturnStmt)
	return returns
}

func channelNegated(expr ast.Expr, value *ast.Object) bool {
	u, ok := ast.Unparen(expr).(*ast.UnaryExpr)
	return ok && u.Op == token.NOT && channelSameIdent(u.X, value)
}

func channelBuiltin(g *queryGoSource, fn queryFunc, expr ast.Expr, name string) bool {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	return ok && id.Name == name && id.Obj == nil && g.nameUniverseIdentifier(fn, name)
}

func (g *queryGoSource) channelSend(fn queryFunc, w *WriteEvidence, pair *NameObjectComparison) (string, string, string, error) {
	send, _ := channelNodeAt[*ast.SendStmt](g, fn, w.WriteAt)
	if send == nil || !channelTopLevel(fn, send) || !g.nameOperationReachable(fn, send) {
		return "", "", "", fmt.Errorf("write_evidence.channel: нужна достижимая отправка в теле метода")
	}
	params := channelParams(fn)
	sel, selected := ast.Unparen(send.Chan).(*ast.SelectorExpr)
	if !selected || !sameNameExpression(send.Chan, w.Target) || !sameNameExpression(send.Value, w.Value) ||
		pair.ActualAt != w.WriteAt || pair.Actual != sel.Sel.Name ||
		len(params) != 2 || !channelSameIdent(send.Value, params[1]) {
		return "", "", "", fmt.Errorf("write_evidence.channel: канал и сообщение должны совпадать с фактической отправкой параметра")
	}
	slot := channelIdent(sel.X)
	if slot == nil {
		return "", "", "", fmt.Errorf("write_evidence.channel: канал должен принадлежать найденному запросу")
	}
	lookup, ok := slot.Decl.(*ast.AssignStmt)
	if !ok || lookup.Tok != token.DEFINE || !channelTopLevel(fn, lookup) ||
		len(lookup.Lhs) != 2 || len(lookup.Rhs) != 1 || !channelSameIdent(lookup.Lhs[0], slot) {
		return "", "", "", fmt.Errorf("write_evidence.channel: нужен запрос из чтения карты с результатом наличия")
	}
	owner := channelReceiver(fn)
	pending := channelIndexedFieldName(lookup.Rhs[0], owner, params[0])
	if pending == "" {
		return "", "", "", fmt.Errorf("write_evidence.channel: нужен поиск по тому же ключу в карте текущего экземпляра")
	}
	var guard *ast.IfStmt
	var deleteStmt *ast.ExprStmt
	for _, stmt := range fn.node.Body.List {
		if stmt.Pos() <= lookup.End() || stmt.Pos() >= send.Pos() {
			continue
		}
		switch n := stmt.(type) {
		case *ast.IfStmt:
			if channelGuardExit(n) && channelNegated(n.Cond, channelIdent(lookup.Lhs[1])) &&
				len(n.Body.List) == 1 {
				guard = n
			}
		case *ast.ExprStmt:
			if call, ok := n.X.(*ast.CallExpr); ok && channelBuiltin(g, fn, call.Fun, "delete") && len(call.Args) == 2 &&
				channelSelector(call.Args[0], owner) == pending && channelSameIdent(call.Args[1], params[0]) {
				deleteStmt = n
			}
		}
	}
	if guard == nil {
		return "", "", "", fmt.Errorf("write_evidence.channel: при отсутствии ключа метод должен вернуться до отправки")
	}
	if deleteStmt == nil {
		return "", "", "", fmt.Errorf("write_evidence.channel: нужно удалить запись этой карты по тому же ключу")
	}
	if !channelStable(fn.node.Body, fn.node.Type.Params, send, owner, params[0], params[1]) ||
		!channelStable(fn.node.Body, lookup, send, slot, channelIdent(lookup.Lhs[1])) {
		return "", "", "", fmt.Errorf("write_evidence.channel: обнаружена подмена получателя, ключа, сообщения или запроса")
	}
	mutex, valid := g.channelMutexAt(fn, fn.node.Body, lookup)
	if !valid || mutex == "" || !g.channelMutexIs(fn, fn.node.Body, deleteStmt, mutex) ||
		!g.channelMutexIs(fn, fn.node.Body, guard, "") || !g.channelMutexIs(fn, fn.node.Body, send, "") {
		return "", "", "", fmt.Errorf("write_evidence.channel: замок экземпляра должен покрывать поиск и удаление заявки и быть отпущен до отправки")
	}
	if !channelReceiverIntact(fn, send) ||
		!g.channelSendPrefix(fn, send, lookup, deleteStmt, guard, slot, params[1], mutex) {
		return "", "", "", fmt.Errorf("write_evidence.channel: операция перед отправкой допускает подмену заявки или канала")
	}
	return pending, sel.Sel.Name, mutex, nil
}

// There must be no reassignment, address escape or named jump over a tracked
// definition. Selector assignments are checked against their root object.
func channelStable(body, from, to ast.Node, bindings ...*ast.Object) bool {
	if from.End() >= to.Pos() || slices.Contains(bindings, nil) {
		return false
	}
	for n := range ast.Preorder(body) {
		if n.Pos() <= from.End() || n.Pos() >= to.Pos() {
			continue
		}
		var written []ast.Expr
		switch n := n.(type) {
		case *ast.AssignStmt:
			written = n.Lhs
		case *ast.IncDecStmt:
			written = []ast.Expr{n.X}
		case *ast.RangeStmt:
			written = []ast.Expr{n.Key, n.Value}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				written = []ast.Expr{n.X}
			}
		case *ast.BranchStmt:
			if n.Tok == token.GOTO {
				return false
			}
		}
		for _, expr := range written {
			if expr != nil {
				if root := nameWriteRoot(expr); root != nil && slices.Contains(bindings, root.Obj) {
					return false
				}
			}
		}
	}
	return true
}

// The sender may lock the registry, look up and remove the entry, unlock,
// return on a missing entry, and notify the optional reply callback.
func (g *queryGoSource) channelSendPrefix(fn queryFunc, send *ast.SendStmt, lookup *ast.AssignStmt, remove *ast.ExprStmt, guard *ast.IfStmt, slot, value *ast.Object, mutex string) bool {
	for _, stmt := range fn.node.Body.List {
		if stmt == send {
			return true
		}
		if stmt == lookup || stmt == remove || stmt == guard {
			continue
		}
		field, method := channelReceiverFieldMethodNames(fn, stmt)
		if field == mutex && (method == "Lock" || method == "Unlock") {
			continue
		}
		if stmt.Pos() > guard.End() && g.channelReplyCallback(fn, stmt, slot, value) {
			continue
		}
		return false
	}
	return false
}

func (g *queryGoSource) channelReplyCallback(fn queryFunc, stmt ast.Stmt, slot, value *ast.Object) bool {
	branch, ok := stmt.(*ast.IfStmt)
	if !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 {
		return false
	}
	expr, ok := branch.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := expr.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || channelSelector(call.Args[0], value) == "" {
		return false
	}
	field := channelSelector(call.Fun, slot)
	if field == "" {
		return false
	}
	// Match the short-circuit order used by the sender. The result may be
	// nil on a failed request, including when a callback is registered.
	test, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
	if !ok || test.Op != token.LAND {
		return false
	}
	if guard, compound := ast.Unparen(test.X).(*ast.BinaryExpr); compound && guard.Op == token.LAND {
		last, ok := ast.Unparen(test.Y).(*ast.BinaryExpr)
		if !ok || (last.Op != token.EQL && last.Op != token.NEQ) ||
			channelSelector(last.X, value) == "" || !channelBuiltin(g, fn, last.Y, "nil") {
			return false
		}
		test = guard
	}
	callback, ok := ast.Unparen(test.X).(*ast.BinaryExpr)
	if !ok || callback.Op != token.NEQ || channelSelector(callback.X, slot) != field ||
		!channelBuiltin(g, fn, callback.Y, "nil") {
		return false
	}
	reply, ok := ast.Unparen(test.Y).(*ast.BinaryExpr)
	return ok && reply.Op == token.NEQ && channelSameIdent(reply.X, value) &&
		channelBuiltin(g, fn, reply.Y, "nil")
}

func channelReceiverFieldMethodNames(fn queryFunc, stmt ast.Stmt) (string, string) {
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return "", ""
	}
	call, ok := expr.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", ""
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", ""
	}
	return channelSelector(method.X, channelReceiver(fn)), method.Sel.Name
}

func (g *queryGoSource) channelMutexAt(fn queryFunc, block *ast.BlockStmt, target ast.Stmt) (string, bool) {
	var held string
	for _, stmt := range block.List {
		if stmt == target {
			return held, true
		}
		field, method := channelReceiverFieldMethodNames(fn, stmt)
		if field == "" {
			continue
		}
		switch method {
		case "Lock":
			if held != "" || !g.channelSyncField(fn, field, "Mutex") {
				return "", false
			}
			held = field
		case "Unlock":
			if held != field {
				return "", false
			}
			held = ""
		}
	}
	return held, target == nil
}

func (g *queryGoSource) channelMutexIs(fn queryFunc, block *ast.BlockStmt, target ast.Stmt, want string) bool {
	held, valid := g.channelMutexAt(fn, block, target)
	return valid && held == want
}

// The receiver may be used to access its members. Taking it as a value, even
// in a local alias, can hide a replacement.
func channelReceiverIntact(fn queryFunc, until ast.Node) bool {
	owner := channelReceiver(fn)
	valid := true
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, parents []ast.Node) bool {
		if !valid || n.Pos() >= until.Pos() {
			return false
		}
		id, ok := n.(*ast.Ident)
		if !ok || id.Obj != owner {
			return true
		}
		parent, ok := parents[len(parents)-1].(*ast.SelectorExpr)
		if !ok || parent.X != id {
			valid = false
			return false
		}
		return true
	})
	return valid
}
