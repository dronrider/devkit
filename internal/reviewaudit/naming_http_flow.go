package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"net/http"
)

// Branches merge by taking the union of their possible response states. A
// response may reach a return or the end of the function, but not another
// operation. A helper in the claimed chain must write on every reachable exit.
type nameHTTPResponses uint8

const (
	nameHTTPUnwritten nameHTTPResponses = 1 << iota
	nameHTTPClaimed
	nameHTTPAlternate
)

type nameHTTPFlow struct {
	g        *queryGoSource
	fn       queryFunc
	files    map[queryFunc]*ast.File
	bindings map[*ast.Object]constant.Value
	writer   *ast.Object

	primary  *ast.CallExpr
	template bool
	fail     bool
	exits    nameHTTPResponses
}

func (g *queryGoSource) nameHTTPFlow(fn queryFunc, files map[queryFunc]*ast.File, bindings map[*ast.Object]constant.Value) nameHTTPFlow {
	f := nameHTTPFlow{g: g, fn: fn, files: files, bindings: bindings}
	if w := nameHTTPParameter(fn, 0); w != nil && g.nameHTTPParam(fn, w, 0) {
		f.writer = w.Obj
	}
	return f
}

func (f *nameHTTPFlow) check(everyExit bool) error {
	if f.writer == nil {
		return fmt.Errorf("proof.effect: укажите исходный http.ResponseWriter")
	}
	ends, err := f.walk(f.fn.node.Body.List, nameHTTPUnwritten)
	if err != nil {
		return err
	}
	ends |= f.exits
	if ends&nameHTTPClaimed == 0 || everyExit && ends != nameHTTPClaimed {
		return fmt.Errorf("proof.effect: укажите достижимую запись, которая завершает заявленный путь HTTP-ответа")
	}
	return nil
}

func (f *nameHTTPFlow) walk(stmts []ast.Stmt, paths nameHTTPResponses) (nameHTTPResponses, error) {
	for _, stmt := range stmts {
		if paths == 0 {
			break
		}
		var err error
		paths, err = f.statement(stmt, paths)
		if err != nil {
			return 0, err
		}
	}
	return paths, nil
}

func (f *nameHTTPFlow) statement(stmt ast.Stmt, paths nameHTTPResponses) (nameHTTPResponses, error) {
	switch s := stmt.(type) {
	case nil, *ast.EmptyStmt:
		return paths, nil
	case *ast.ReturnStmt:
		if paths != nameHTTPUnwritten && len(s.Results) != 0 {
			return 0, f.pathError(s, "действие после записи HTTP-ответа")
		}
		err := f.scan(s, nil)
		f.exits |= paths
		return 0, err
	}
	if paths != nameHTTPUnwritten {
		return 0, f.pathError(stmt, "действие после записи HTTP-ответа")
	}
	switch s := stmt.(type) {
	case *ast.IfStmt:
		// ExecuteTemplate often occurs in the initializer of a final if that
		// logs errors. The call runs before testing the result.
		if f.template && f.primary != nil && nameHTTPTemplateInit(s.Init) == f.primary {
			return nameHTTPClaimed, f.scan(s, f.primary)
		}
		if err := f.scan(s.Init, nil); err != nil {
			return 0, err
		}
		if err := f.scan(s.Cond, nil); err != nil {
			return 0, err
		}
		choice, known, err := f.boolean(s.Cond)
		if err != nil {
			return 0, err
		}
		if known {
			if choice {
				return f.walk(s.Body.List, paths)
			}
			return f.statement(s.Else, paths)
		}
		then, err := f.walk(s.Body.List, paths)
		if err != nil {
			return 0, err
		}
		otherwise, err := f.statement(s.Else, paths)
		return then | otherwise, err
	case *ast.SwitchStmt:
		return f.switchPaths(s, paths)
	case *ast.BlockStmt:
		return f.walk(s.List, paths)
	case *ast.RangeStmt:
		if f.g.nameHTTPRangeExit(f.fn, s.Body) {
			return 0, f.pathError(s, "не доказан выход из цикла перед записью ответа")
		}
	case *ast.BranchStmt, *ast.ForStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.LabeledStmt:
		return 0, f.pathError(s, "не доказан переход между ветками HTTP-ответа")
	case *ast.ExprStmt:
		if call := nameHTTPCallStatement(s); call != nil {
			response, err := f.response(call)
			if err != nil {
				return 0, err
			}
			if response != nameHTTPUnwritten {
				return response, f.scan(s, call)
			}
		}
		if f.g.nameNestedFieldExit(f.fn, s) {
			f.exits |= paths
			return 0, f.scan(s, nil)
		}
	}
	return paths, f.scan(stmt, nil)
}

func nameHTTPTemplateInit(stmt ast.Stmt) *ast.CallExpr {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return nil
	}
	call, _ := assign.Rhs[0].(*ast.CallExpr)
	return call
}

func (f *nameHTTPFlow) switchPaths(s *ast.SwitchStmt, paths nameHTTPResponses) (nameHTTPResponses, error) {
	if err := f.scan(s.Init, nil); err != nil {
		return 0, err
	}
	if s.Tag != nil {
		return 0, f.pathError(s, "для switch с выражением нужен проверяемый переход между ветками HTTP-ответа")
	}
	var fallback *ast.CaseClause
	var after nameHTTPResponses
	// default is evaluated only when none of the other cases matches, even
	// when it is written earlier in the source.
	next := true
	var previous ast.Expr
	for _, stmt := range s.Body.List {
		clause := stmt.(*ast.CaseClause)
		if len(clause.List) == 0 {
			fallback = clause
			continue
		}
		matches := false
		for _, expr := range clause.List {
			if !next {
				break
			}
			if err := f.scan(expr, nil); err != nil {
				return 0, err
			}
			choice, known, err := f.boolean(expr)
			if err != nil {
				return 0, err
			}
			switch {
			case known && choice, !known && nameHTTPOpposite(previous, expr):
				matches, next = true, false
			case !known:
				matches = true
			}
			previous = expr
		}
		if matches {
			out, err := f.walk(clause.Body, paths)
			if err != nil {
				return 0, err
			}
			after |= out
		}
	}
	if !next {
		return after, nil
	}
	if fallback == nil {
		return after | paths, nil
	}
	out, err := f.walk(fallback.Body, paths)
	return after | out, err
}

// In adjacent pure comparisons, reaching the second condition means the
// first comparison was false. No intervening case body or call can change it.
func nameHTTPOpposite(prior, next ast.Expr) bool {
	a, aOK := ast.Unparen(prior).(*ast.BinaryExpr)
	b, bOK := ast.Unparen(next).(*ast.BinaryExpr)
	if !aOK || !bOK || !(a.Op == token.EQL && b.Op == token.NEQ || a.Op == token.NEQ && b.Op == token.EQL) {
		return false
	}
	return nameHTTPSameOperand(a.X, b.X) && nameHTTPSameOperand(a.Y, b.Y) ||
		nameHTTPSameOperand(a.X, b.Y) && nameHTTPSameOperand(a.Y, b.X)
}

func nameHTTPSameOperand(a, b ast.Expr) bool {
	b = ast.Unparen(b)
	switch a := ast.Unparen(a).(type) {
	case *ast.Ident:
		id, ok := b.(*ast.Ident)
		return ok && a.Name == id.Name && a.Obj == id.Obj
	case *ast.SelectorExpr:
		sel, ok := b.(*ast.SelectorExpr)
		return ok && a.Sel.Name == sel.Sel.Name && nameHTTPSameOperand(a.X, sel.X)
	case *ast.BasicLit:
		lit, ok := b.(*ast.BasicLit)
		return ok && a.Kind == lit.Kind && a.Value == lit.Value
	}
	return false
}

func (f *nameHTTPFlow) pathError(node ast.Node, reason string) error {
	return fmt.Errorf("proof.effect: %s: %s", nameRef(f.fn, f.g.fset.Position(node.Pos()).Line), reason)
}

func (f *nameHTTPFlow) originalWriter(call *ast.CallExpr) *ast.Ident {
	if len(call.Args) == 0 {
		return nil
	}
	id, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
	if !ok || id.Obj != f.writer {
		return nil
	}
	return id
}

func (f *nameHTTPFlow) response(call *ast.CallExpr) (nameHTTPResponses, error) {
	if call == f.primary {
		return nameHTTPClaimed, nil
	}
	g, fn := f.g, f.fn
	switch {
	case g.namePackageSelector(fn, call.Fun, "net/http", "Error"):
		if len(call.Args) == 3 && g.nameHTTPErrorStatus(fn, call.Args[2]) &&
			(!f.fail || f.isInternalError(call.Args[2])) {
			return nameHTTPAlternate, nil
		}
		return 0, f.pathError(call, "не подтверждён статус http.Error")
	case !f.fail && g.namePackageSelector(fn, call.Fun, "net/http", "NotFound"):
		if len(call.Args) == 2 && g.nameHTTPOriginalRequest(fn, call, 1) {
			return nameHTTPAlternate, nil
		}
		return 0, f.pathError(call, "http.NotFound должен использовать исходный запрос")
	case !f.fail && g.namePackageSelector(fn, call.Fun, "net/http", "Redirect"):
		if len(call.Args) == 4 && g.nameHTTPOriginalRequest(fn, call, 1) && g.nameHTTPRedirectStatus(fn, call.Args[3]) {
			return nameHTTPAlternate, nil
		}
		return 0, f.pathError(call, "http.Redirect должен использовать исходный запрос и статус перенаправления")
	}
	if local := f.localWriterMethod(call); local.node != nil && local.node.Type.Results == nil {
		if f.primary == nil {
			return 0, f.pathError(call, "не подтверждена запись в местном методе")
		}
		helper := g.nameHTTPFlow(local, f.files, nil)
		helper.fail = true
		out, err := helper.walk(local.node.Body.List, nameHTTPUnwritten)
		if err != nil {
			return 0, err
		}
		if (out | helper.exits) == nameHTTPAlternate {
			return nameHTTPAlternate, nil
		}
		return 0, f.pathError(call, "местный метод должен завершать ответ через http.Error со статусом 500")
	}
	return nameHTTPUnwritten, nil
}

func (f *nameHTTPFlow) isInternalError(expr ast.Expr) bool {
	return nameHTTPStatusLiteral(expr) == http.StatusInternalServerError ||
		f.g.namePackageSelector(f.fn, ast.Unparen(expr), "net/http", "StatusInternalServerError")
}

func (f *nameHTTPFlow) localWriterMethod(call *ast.CallExpr) queryFunc {
	method := calledName(call.Fun)
	if nameHTTPReceiverMethod(f.fn, call.Fun, method) {
		local := nameHTTPMethodDeclaration(f.files, method, recvType(f.fn.node))
		if local.node != nil {
			if w := nameHTTPParameter(local, 0); w != nil && f.g.nameHTTPParam(local, w, 0) {
				return local
			}
		}
	}
	return queryFunc{}
}

func (f *nameHTTPFlow) cookieMethod(local queryFunc, call *ast.CallExpr) bool {
	if f.primary == nil || len(call.Args) != 2 || len(paramNames(local.node.Type.Params)) != 2 ||
		!f.g.nameHTTPRequest(local, nameHTTPParameter(local, 1)) || !f.g.nameHTTPOriginalRequest(f.fn, call, 1) {
		return false
	}
	helper := f.g.nameHTTPFlow(local, f.files, nil)
	out, err := helper.walk(local.node.Body.List, nameHTTPUnwritten)
	return err == nil && (out|helper.exits) == nameHTTPUnwritten
}

// Every reference to the original writer in this statement must belong to a
// recognised operation. Nested calls may set headers or cookies only.
func (f *nameHTTPFlow) scan(node ast.Node, response *ast.CallExpr) error {
	if node == nil {
		return nil
	}
	allowed := map[*ast.Ident]bool{}
	if stmt, ok := node.(ast.Stmt); ok && nameHTTPTemplateHeader(stmt, f.writer) {
		return nil
	}
	for n := range ast.Preorder(node) {
		switch n := n.(type) {
		case *ast.Ident:
			if n.Obj == f.writer && !allowed[n] {
				return f.pathError(n, "http.ResponseWriter используется вне подтверждённой операции")
			}
		case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt:
			for child := range ast.Preorder(n) {
				if id, ok := child.(*ast.Ident); ok && id.Obj == f.writer {
					return f.pathError(id, "http.ResponseWriter передаётся в отложенный или непрямой вызов")
				}
			}
		case *ast.BranchStmt:
			if n.Tok == token.GOTO || n.Tok == token.FALLTHROUGH {
				return f.pathError(n, "не доказан переход между ветками HTTP-ответа")
			}
		case *ast.CallExpr:
			if n == response {
				w := f.originalWriter(n)
				if w == nil {
					return f.pathError(n, "покажите запись в исходный http.ResponseWriter")
				}
				allowed[w] = true
				continue
			}
			if f.g.namePackageSelector(f.fn, n.Fun, "net/http", "SetCookie") {
				w := f.originalWriter(n)
				if w == nil || len(n.Args) != 2 {
					return f.pathError(n, "установка куки должна использовать исходный http.ResponseWriter")
				}
				allowed[w] = true
				continue
			}
			if local := f.localWriterMethod(n); local.node != nil {
				if w := f.originalWriter(n); w != nil && f.cookieMethod(local, n) {
					allowed[w] = true
					continue
				}
				return f.pathError(n, "не подтверждён вызов местного метода с http.ResponseWriter")
			}
			if write, err := f.response(n); write != nameHTTPUnwritten || err != nil {
				return f.pathError(n, "HTTP-ответ должен быть отдельным завершением ветки")
			}
		}
	}
	return nil
}

func nameHTTPForwardedParameter(fn queryFunc, expr ast.Expr, call *ast.CallExpr) bool {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok || id.Obj == nil {
		return false
	}
	for _, field := range fn.node.Type.Params.List {
		for _, param := range field.Names {
			if id.Obj == param.Obj {
				return nameHTTPParameterStable(fn, id.Obj, call)
			}
		}
	}
	return false
}

func (f *nameHTTPFlow) bind(next queryFunc, call *ast.CallExpr) map[*ast.Object]constant.Value {
	values := make(map[*ast.Object]constant.Value)
	for slot, arg := range call.Args {
		param := nameHTTPParameter(next, slot)
		if param == nil || param.Obj == nil {
			continue
		}
		field := param.Obj.Decl.(*ast.Field)
		kind := f.g.nameHTTPScalarType(next, field.Type)
		if value := f.value(arg); value != nil && value.Kind() == kind && kind != constant.Unknown {
			values[param.Obj] = value
		}
	}
	return values
}

func (g *queryGoSource) nameHTTPScalarType(fn queryFunc, expr ast.Expr) constant.Kind {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok || id.Obj != nil || !g.nameUniverseIdentifier(fn, id.Name) {
		return constant.Unknown
	}
	switch id.Name {
	case "bool":
		return constant.Bool
	case "int":
		return constant.Int
	case "string":
		return constant.String
	}
	return constant.Unknown
}

func (f *nameHTTPFlow) boolean(expr ast.Expr) (bool, bool, error) {
	value := f.value(expr)
	if value != nil && value.Kind() == constant.Bool {
		return constant.BoolVal(value), true, nil
	}
	if known, ok := f.g.nameNestedFieldCondition(f.fn, expr); ok {
		return known, true, nil
	}
	if value != nil {
		return false, false, f.pathError(expr, "не подтверждено значение константного условия")
	}
	return false, false, nil
}

// Only constants and stable parameters bound by the previous call can make a
// branch definite. In particular, an unknown status must keep both outcomes of
// the guard around WriteHeader live.
func (f *nameHTTPFlow) value(expr ast.Expr) constant.Value {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		if e.Obj == nil {
			if (e.Name == "true" || e.Name == "false") && f.g.nameUniverseIdentifier(f.fn, e.Name) {
				return constant.MakeBool(e.Name == "true")
			}
			return f.packageConstant(e.Name)
		}
		if value := f.bindings[e.Obj]; value != nil && nameHTTPParameterStable(f.fn, e.Obj, e) {
			return value
		}
		if e.Obj.Kind == ast.Con {
			if decl, ok := e.Obj.Decl.(*ast.ValueSpec); ok && len(decl.Names) == 1 &&
				len(decl.Values) == 1 && decl.End() <= e.Pos() {
				value := f.value(decl.Values[0])
				if value != nil && (decl.Type == nil || value.Kind() == f.g.nameHTTPScalarType(f.fn, decl.Type)) {
					return value
				}
			}
			return constant.MakeUnknown()
		}
	case *ast.BasicLit:
		switch e.Kind {
		case token.INT, token.CHAR, token.STRING:
			if value := constant.MakeFromLiteral(e.Value, e.Kind, 0); value.Kind() != constant.Unknown {
				return value
			}
		}
		return constant.MakeUnknown()
	case *ast.SelectorExpr:
		if f.g.namePackageSelector(f.fn, e, "net/http", "StatusOK") {
			return constant.MakeInt64(http.StatusOK)
		}
	case *ast.UnaryExpr:
		if v := f.value(e.X); v != nil {
			if e.Op == token.NOT && v.Kind() == constant.Bool {
				return constant.MakeBool(!constant.BoolVal(v))
			}
			return constant.MakeUnknown()
		}
	case *ast.BinaryExpr:
		left, right := f.value(e.X), f.value(e.Y)
		if left == nil || right == nil {
			return nil
		}
		if left.Kind() == constant.Unknown || left.Kind() != right.Kind() {
			return constant.MakeUnknown()
		}
		switch e.Op {
		case token.EQL, token.NEQ:
			return constant.MakeBool(constant.Compare(left, e.Op, right))
		case token.LAND, token.LOR:
			if left.Kind() == constant.Bool {
				return constant.BinaryOp(left, e.Op, right)
			}
		}
		return constant.MakeUnknown()
	}
	return nil
}

// parser resolves names only within a file. A package constant from another
// file can be used if its declaration is unique and has a self-contained value.
func (f *nameHTTPFlow) packageConstant(name string) constant.Value {
	var declared queryFunc
	var obj *ast.Object
	for file, syntax := range f.files {
		candidate := syntax.Scope.Lookup(name)
		if candidate == nil {
			continue
		}
		if obj != nil {
			return constant.MakeUnknown()
		}
		declared, obj = file, candidate
	}
	if obj == nil || obj.Kind != ast.Con {
		return nil
	}
	decl, ok := obj.Decl.(*ast.ValueSpec)
	if !ok || len(decl.Names) != 1 || len(decl.Values) != 1 {
		return constant.MakeUnknown()
	}
	// Do not follow other package declarations from this expression.
	for node := range ast.Preorder(decl.Values[0]) {
		if id, ok := node.(*ast.Ident); ok &&
			(id.Obj != nil || !f.g.nameUniverseIdentifier(declared, id.Name)) {
			return constant.MakeUnknown()
		}
	}
	other := *f
	other.fn = declared
	value := other.value(decl.Values[0])
	if value != nil && (decl.Type == nil || value.Kind() == f.g.nameHTTPScalarType(declared, decl.Type)) {
		return value
	}
	return constant.MakeUnknown()
}
