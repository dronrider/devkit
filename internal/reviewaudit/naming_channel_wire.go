package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type channelInput struct {
	read *ast.AssignStmt
	err  *ast.Object
	loop *ast.ForStmt
}

func channelConditions(parents []ast.Node, call ast.Node) []*ast.IfStmt {
	var guards []*ast.IfStmt
	for _, parent := range parents {
		if branch, ok := parent.(*ast.IfStmt); ok && branch.Body.Pos() < call.Pos() && call.End() < branch.Body.End() {
			guards = append(guards, branch)
		}
	}
	return guards
}

func channelCheckedDecode(g *queryGoSource, fn queryFunc, guard *ast.IfStmt, value *ast.Object) *ast.CallExpr {
	test := ast.Unparen(guard.Cond)
	if op, ok := test.(*ast.BinaryExpr); ok && op.Op == token.LAND {
		if !channelComparison(g, fn, op.Y, token.NEQ, value, "0") {
			return nil
		}
		test = ast.Unparen(op.X)
	}
	eq, ok := test.(*ast.BinaryExpr)
	if !ok || eq.Op != token.EQL || !channelBuiltin(g, fn, eq.Y, "nil") {
		return nil
	}
	call, ok := eq.X.(*ast.CallExpr)
	if !ok || !g.namePackageSelector(fn, call.Fun, "encoding/json", "Unmarshal") || len(call.Args) != 2 {
		return nil
	}
	out, ok := call.Args[1].(*ast.UnaryExpr)
	if !ok || out.Op != token.AND || !channelSameIdent(out.X, value) {
		return nil
	}
	return call
}

func channelComparison(g *queryGoSource, fn queryFunc, expr ast.Expr, op token.Token, id *ast.Object, literal string) bool {
	test, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok || test.Op != op {
		return false
	}
	a, b := test.X, test.Y
	if channelSameIdent(b, id) {
		a, b = b, a
	}
	if !channelSameIdent(a, id) {
		return false
	}
	if literal == "nil" {
		return channelBuiltin(g, fn, b, literal)
	}
	return sameNameExpression(b, literal)
}

func channelVarType(value *ast.Object) ast.Expr {
	if value != nil {
		if decl, ok := value.Decl.(*ast.ValueSpec); ok && len(decl.Names) == 1 && len(decl.Values) == 0 {
			return decl.Type
		}
	}
	return nil
}

func channelJSONName(field *ast.Field) string {
	if len(field.Names) != 1 || !field.Names[0].IsExported() {
		return ""
	}
	if field.Tag != nil {
		tag, err := strconv.Unquote(field.Tag.Value)
		if err != nil {
			return ""
		}
		if name, ok := reflect.StructTag(tag).Lookup("json"); ok {
			key, _, _ := strings.Cut(name, ",")
			if key != "" {
				return key
			}
		}
	}
	return field.Names[0].Name
}

func channelJSONString(field *ast.Field) bool {
	if field.Tag == nil {
		return false
	}
	tag, err := strconv.Unquote(field.Tag.Value)
	if err != nil {
		return false
	}
	_, options, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
	return slices.Contains(strings.Split(options, ","), "string")
}

func (g *queryGoSource) channelSourceFields(fn queryFunc, fields []*ast.Field, key, payload string) bool {
	foundKey, foundPayload := false, false
	for _, field := range fields {
		switch {
		case channelJSONName(field) == "id":
			if foundKey || field.Names[0].Name != key || !g.namePackageSelector(fn, field.Type, "encoding/json", "RawMessage") {
				return false
			}
			foundKey = true
		case len(field.Names) == 0:
			if foundPayload || field.Tag != nil || typeName(field.Type) != payload || !g.channelStandardJSON(fn, field.Type) {
				return false
			}
			foundPayload = true
		}
	}
	return foundKey && foundPayload
}

func (g *queryGoSource) channelReadReply(fn queryFunc, call *ast.CallExpr, parents []ast.Node) (channelInput, error) {
	bad := fmt.Errorf("write_evidence.channel: ответ должен передавать числовой id из JSON и сообщение из той же входной строки")
	if len(call.Args) != 2 {
		return channelInput{}, bad
	}
	key := channelIdent(call.Args[0])
	data, ok := call.Args[1].(*ast.UnaryExpr)
	if !ok || data.Op != token.AND || channelVarType(key) == nil || !channelBuiltin(g, fn, channelVarType(key), "int64") {
		return channelInput{}, bad
	}
	payload, ok := data.X.(*ast.SelectorExpr)
	if !ok {
		return channelInput{}, bad
	}
	envelope := channelIdent(payload.X)
	record, ok := channelVarType(envelope).(*ast.StructType)
	if !ok {
		return channelInput{}, bad
	}
	var decodeID, decodeMessage *ast.CallExpr
	for _, guard := range channelConditions(parents, call) {
		if decode := channelCheckedDecode(g, fn, guard, key); decode != nil {
			decodeID = decode
		}
		if decode := channelCheckedDecode(g, fn, guard, envelope); decode != nil {
			decodeMessage = decode
		}
	}
	if decodeID == nil || decodeMessage == nil || decodeID.Pos() <= decodeMessage.End() ||
		!g.channelSourceFields(fn, record.Fields.List, channelSelector(decodeID.Args[0], envelope), payload.Sel.Name) ||
		!channelStable(fn.node.Body, decodeMessage, call, envelope) ||
		!channelStable(fn.node.Body, decodeID, call, key) {
		return channelInput{}, bad
	}
	convert, ok := decodeMessage.Args[0].(*ast.CallExpr)
	if !ok || len(convert.Args) != 1 || !sameNameExpression(convert.Fun, "[]byte") ||
		!g.nameUniverseIdentifier(fn, "byte") {
		return channelInput{}, bad
	}
	line := channelIdent(convert.Args[0])
	if line == nil {
		return channelInput{}, bad
	}
	read, ok := line.Decl.(*ast.AssignStmt)
	if !ok || read.Tok != token.DEFINE || len(read.Lhs) != 2 || len(read.Rhs) != 1 || !channelSameIdent(read.Lhs[0], line) ||
		!channelStable(fn.node.Body, read, decodeMessage, line) {
		return channelInput{}, bad
	}
	var loop *ast.ForStmt
	for _, parent := range parents {
		if candidate, ok := parent.(*ast.ForStmt); ok && slices.Contains(candidate.Body.List, ast.Stmt(read)) {
			loop = candidate
		}
	}
	if loop == nil || !g.channelLineReader(fn, read) ||
		!g.channelWireGuards(fn, call, decodeID, decodeMessage, parents, line, envelope) ||
		!channelWirePrefix(call, parents, read) {
		return channelInput{}, bad
	}
	return channelInput{read: read, err: channelIdent(read.Lhs[1]), loop: loop}, nil
}

// Declarations and the input read are the only statements before the parser's
// nested checks. An extra call there could replace the receiver or wire value.
func channelWirePrefix(target ast.Node, parents []ast.Node, read *ast.AssignStmt) bool {
	readCall := read.Rhs[0].(*ast.CallExpr)
	constructor := channelIdent(readCall.Fun.(*ast.SelectorExpr).X).Decl
	for _, parent := range parents {
		block, ok := parent.(*ast.BlockStmt)
		if !ok {
			continue
		}
		for _, stmt := range block.List {
			if stmt.Pos() <= target.Pos() && target.End() <= stmt.End() {
				break
			}
			if stmt == read || stmt == constructor {
				continue
			}
			if decl, ok := stmt.(*ast.DeclStmt); ok {
				if declaration, ok := decl.Decl.(*ast.GenDecl); ok && declaration.Tok == token.VAR &&
					!slices.ContainsFunc(declaration.Specs, func(item ast.Spec) bool {
						v, ok := item.(*ast.ValueSpec)
						return !ok || len(v.Values) != 0
					}) {
					continue
				}
			}
			return false
		}
	}
	return true
}

// The parser's two success checks may be preceded by an empty-line and
// envelope check. An unrelated enclosing predicate can prevent delivery even
// when the expected request ID and a valid JSON message are present.
func (g *queryGoSource) channelWireGuards(fn queryFunc, call, decodeID, decodeMessage *ast.CallExpr, parents []ast.Node, line, envelope *ast.Object) bool {
	key := channelSelector(decodeID.Args[0], envelope)
	for _, parent := range parents {
		guard, ok := parent.(*ast.IfStmt)
		if !ok {
			continue
		}
		if guard.Init != nil || guard.Body.Pos() >= call.Pos() || guard.Body.End() <= call.End() {
			return false
		}
		if guard.Cond.Pos() <= decodeID.Pos() && decodeID.End() <= guard.Cond.End() ||
			guard.Cond.Pos() <= decodeMessage.Pos() && decodeMessage.End() <= guard.Cond.End() ||
			channelComparison(g, fn, guard.Cond, token.NEQ, line, `""`) {
			continue
		}
		predicate := ast.Unparen(guard.Cond)
		if test, ok := predicate.(*ast.BinaryExpr); ok && test.Op == token.LAND {
			if !g.channelFieldPresent(fn, test.Y, envelope, key) {
				return false
			}
			predicate = ast.Unparen(test.X)
		}
		if !g.channelFieldPresent(fn, predicate, envelope, "") ||
			channelSelector(predicate.(*ast.BinaryExpr).X, envelope) != key {
			return false
		}
	}
	return true
}

func (g *queryGoSource) channelFieldPresent(fn queryFunc, expr ast.Expr, envelope *ast.Object, excluded string) bool {
	test, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok {
		return false
	}
	if test.Op == token.LOR && excluded != "" {
		return g.channelFieldPresent(fn, test.X, envelope, excluded) &&
			g.channelFieldPresent(fn, test.Y, envelope, excluded)
	}
	field := channelSelector(test.X, envelope)
	return test.Op == token.NEQ && field != "" && field != excluded && channelBuiltin(g, fn, test.Y, "nil")
}

func (g *queryGoSource) channelLineReader(fn queryFunc, read *ast.AssignStmt) bool {
	call, ok := read.Rhs[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || !sameNameExpression(call.Args[0], `'\n'`) {
		return false
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "ReadString" {
		return false
	}
	receiver := channelIdent(method.X)
	if receiver == nil {
		return false
	}
	constructor, ok := receiver.Decl.(*ast.AssignStmt)
	if !ok || len(constructor.Lhs) != 1 || len(constructor.Rhs) != 1 || !channelTopLevel(fn, constructor) ||
		!channelStable(fn.node.Body, constructor, read, receiver) {
		return false
	}
	buf, ok := constructor.Rhs[0].(*ast.CallExpr)
	if !ok || len(buf.Args) == 0 ||
		!(g.namePackageSelector(fn, buf.Fun, "bufio", "NewReader") || g.namePackageSelector(fn, buf.Fun, "bufio", "NewReaderSize")) {
		return false
	}
	params := channelParams(fn)
	return len(params) == 1 && channelSameIdent(buf.Args[0], params[0]) &&
		channelStable(fn.node.Body, fn.node.Type.Params, constructor, params[0])
}

func (g *queryGoSource) channelReadFailure(reader queryFunc, channel *NameChannelWrite, input channelInput, pending, field, mutex string) error {
	fail, call, parents, err := g.channelMethod(reader, channel.EOF)
	if err != nil {
		return fmt.Errorf("write_evidence.channel EOF: %w", err)
	}
	for _, guard := range channelConditions(parents, call) {
		if slices.Contains(input.loop.Body.List, ast.Stmt(guard)) && channelGuardExit(guard) &&
			len(guard.Body.List) == 2 && nameEnclosingStatement(parents, call) == guard.Body.List[0] &&
			channelComparison(g, reader, guard.Cond, token.NEQ, input.err, "nil") &&
			channelStable(reader.node.Body, input.read, guard, input.err) {
			return g.channelFailSend(fail, channel.EOFSendAt, pending, field, mutex)
		}
	}
	return fmt.Errorf("write_evidence.channel EOF: отказ должен идти из завершения чтения того же потока")
}

func (g *queryGoSource) channelFailSend(fn queryFunc, at, pending, field, mutex string) error {
	bad := fmt.Errorf("write_evidence.channel EOF: нужен nil в то же поле канала для каждой заявки той же карты")
	send, parents := channelNodeAt[*ast.SendStmt](g, fn, at)
	if send == nil || !channelReceiverIntact(fn, send) || !channelBuiltin(g, fn, send.Value, "nil") {
		return bad
	}
	var loop *ast.RangeStmt
	var block *ast.BlockStmt
	var once *ast.CallExpr
	for _, n := range parents {
		switch v := n.(type) {
		case *ast.BlockStmt:
			block = v
		case *ast.RangeStmt:
			loop = v
		case *ast.CallExpr:
			once = v
		case *ast.ExprStmt, *ast.FuncLit:
		default:
			return bad
		}
	}
	owner := channelReceiver(fn)
	if loop == nil || loop.Body != block || len(block.List) != 1 || loop.Tok != token.DEFINE ||
		channelSelector(loop.X, owner) != pending || channelSelector(send.Chan, channelIdent(loop.Value)) != field {
		return bad
	}
	if once == nil {
		if !channelTopLevel(fn, loop) || !g.nameNestedFieldPrefix(fn, fn.node.Body, loop) || !g.channelReadFailureRegistry(fn, fn.node.Body, loop, mutex, pending) {
			return bad
		}
		return nil
	}
	method, ok := once.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Do" || len(once.Args) != 1 {
		return bad
	}
	lit, ok := once.Args[0].(*ast.FuncLit)
	if !ok || !slices.Contains(lit.Body.List, ast.Stmt(loop)) ||
		!g.nameNestedFieldPrefix(fn, lit.Body, loop) || !g.nameOperationReachable(fn, once) ||
		!g.channelSyncField(fn, channelSelector(method.X, owner), "Once") ||
		!g.channelReadFailureRegistry(fn, lit.Body, loop, mutex, pending) ||
		len(fn.node.Body.List) != 1 {
		return bad
	}
	return nil
}

func (g *queryGoSource) channelSyncField(fn queryFunc, field, kind string) bool {
	if field == "" {
		return false
	}
	tree, err := g.parseFile(fn.file, fn.base)
	if err != nil {
		return false
	}
	object := tree.Scope.Lookup(recvType(fn.node))
	if object == nil {
		return false
	}
	spec, ok := object.Decl.(*ast.TypeSpec)
	if !ok {
		return false
	}
	record, ok := spec.Type.(*ast.StructType)
	if !ok {
		return false
	}
	for _, entry := range record.Fields.List {
		if slices.ContainsFunc(entry.Names, func(id *ast.Ident) bool { return id.Name == field }) {
			return g.namePackageSelector(fn, entry.Type, "sync", kind)
		}
	}
	return false
}

// Before the EOF drain the method can acquire the registry mutex and update
// flags of the same receiver. Other calls or map mutations can replace entries.
func (g *queryGoSource) channelReadFailurePrefix(fn queryFunc, block *ast.BlockStmt, loop *ast.RangeStmt, mutex, pending string) bool {
	for _, stmt := range block.List {
		if stmt == loop {
			return true
		}
		if field, method := channelReceiverFieldMethodNames(fn, stmt); field == mutex && method == "Lock" {
			continue
		}
		assign, ok := stmt.(*ast.AssignStmt)
		if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return false
		}
		field := channelSelector(assign.Lhs[0], channelReceiver(fn))
		if field == "" || field == pending || field == mutex || !channelBuiltin(g, fn, assign.Rhs[0], "true") {
			return false
		}
	}
	return false
}

func (g *queryGoSource) channelReadFailureRegistry(fn queryFunc, block *ast.BlockStmt, loop *ast.RangeStmt, mutex, pending string) bool {
	if !g.channelMutexIs(fn, block, loop, mutex) || !g.channelReadFailurePrefix(fn, block, loop, mutex, pending) ||
		!g.channelMutexIs(fn, block, nil, "") {
		return false
	}
	i := slices.Index(block.List, ast.Stmt(loop))
	if i < 0 || i+2 >= len(block.List) {
		return false
	}
	clear, ok := block.List[i+1].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := clear.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || !channelBuiltin(g, fn, call.Fun, "clear") ||
		channelSelector(call.Args[0], channelReceiver(fn)) != pending {
		return false
	}
	field, method := channelReceiverFieldMethodNames(fn, block.List[i+2])
	return field == mutex && method == "Unlock"
}
