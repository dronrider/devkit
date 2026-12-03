package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

var nameSQLColumn = regexp.MustCompile(`^[\pL_][\pL\pN_]*$`)

func nameSQLInsertReturningID(statement string, tokens []sqlToken, arguments int) bool {
	if sqlWord(tokens, 0) != "INSERT" || sqlWord(tokens, 1) != "INTO" ||
		sqlWord(tokens, len(tokens)-2) != "RETURNING" || sqlWord(tokens, len(tokens)-1) != "ID" {
		return false
	}
	columns, valuesAt := nameSQLReturningList(tokens, 3, nameSQLColumn.MatchString)
	if columns == 0 || sqlWord(tokens, valuesAt) != "VALUES" {
		return false
	}
	values, returningAt := nameSQLReturningList(tokens, valuesAt+1, func(token string) bool { return token == "?" })
	return columns == values && values == arguments && returningAt == len(tokens)-2 && nameSingleSQLStatement(statement)
}

func nameSQLReturningList(tokens []sqlToken, start int, item func(string) bool) (int, int) {
	if sqlWord(tokens, start) != "(" {
		return 0, 0
	}
	count := 0
	for i := start + 1; i+1 < len(tokens) && item(tokens[i].text); i += 2 {
		count++
		switch sqlWord(tokens, i+1) {
		case ")":
			return count, i + 2
		case ",":
			continue
		default:
			return 0, 0
		}
	}
	return 0, 0
}

func nameSingleSQLStatement(statement string) bool {
	body := strings.TrimSuffix(strings.TrimSpace(statement), ";")
	return !slices.Contains(sqlTokens.FindAllString(body, -1), ";")
}

func (g *queryGoSource) checkNameSQLReturningID(fn queryFunc, query *ast.CallExpr) error {
	body := fn.node.Body.List
	results := fn.node.Type.Results
	if len(body) < 4 || results == nil || len(results.List) != 2 ||
		len(results.List[0].Names)+len(results.List[1].Names) != 0 ||
		!g.namePointerBuiltin(fn, results.List[1].Type, "error") {
		return fmt.Errorf("proof.sql: укажите Scan, проверку ошибки и возврат объекта с ошибкой Commit")
	}
	scanAssignment, ok := body[len(body)-3].(*ast.AssignStmt)
	if !ok || len(scanAssignment.Lhs) != 1 || len(scanAssignment.Rhs) != 1 ||
		(scanAssignment.Tok != token.ASSIGN && scanAssignment.Tok != token.DEFINE) {
		return fmt.Errorf("proof.sql: Scan должен присваивать ошибку перед проверкой и возвратом")
	}
	scan, ok := scanAssignment.Rhs[0].(*ast.CallExpr)
	if !ok || len(scan.Args) != 1 || !nameSQLMethodOn(scan.Fun, query, "Scan") {
		return fmt.Errorf("proof.sql: Scan должен читать ID из этого QueryRow")
	}
	address, ok := scan.Args[0].(*ast.UnaryExpr)
	if !ok || address.Op != token.AND {
		return fmt.Errorf("proof.sql: Scan должен получать адрес локального ID")
	}
	id, ok := address.X.(*ast.Ident)
	if !ok || id.Obj == nil || !g.nameSQLScanDestination(fn, body[len(body)-4], id) {
		return fmt.Errorf("proof.sql: объявите локальный int64 для Scan непосредственно перед запросом")
	}
	errID, ok := scanAssignment.Lhs[0].(*ast.Ident)
	resultType := results.List[0].Type
	if !ok || !g.nameSQLErrorReturn(fn, body[len(body)-2], errID.Obj, resultType) {
		return fmt.Errorf("proof.sql: при ошибке Scan верните пустой объект и эту ошибку")
	}
	ret, ok := body[len(body)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 2 {
		return fmt.Errorf("proof.sql: после Scan верните объект с полученным ID и ошибку Commit")
	}
	record, ok := ret.Results[0].(*ast.CompositeLit)
	if !ok || nameExpression(record.Type) != nameExpression(resultType) {
		return fmt.Errorf("proof.sql: первое значение должно быть объектом с полученным ID")
	}
	returnedID := nameSQLRecordID(record)
	if returnedID == nil || returnedID.Obj != id.Obj {
		return fmt.Errorf("proof.sql: возвращаемый ID должен быть получен из Scan")
	}
	commit, ok := ret.Results[1].(*ast.CallExpr)
	queryMethod, selected := query.Fun.(*ast.SelectorExpr)
	if !ok || !selected || len(commit.Args) != 0 || !nameSQLMethodOn(commit.Fun, queryMethod.X, "Commit") {
		return fmt.Errorf("proof.sql: верните ошибку Commit той же транзакции")
	}
	tx, ok := queryMethod.X.(*ast.Ident)
	if !ok || !g.nameSQLTransaction(fn, tx) || !g.nameSQLTransactionUses(fn, tx.Obj, query, commit) {
		return fmt.Errorf("proof.sql: QueryRow и Commit должны использовать одну локальную транзакцию database/sql")
	}
	for node := range ast.Preorder(record) {
		if use, ok := node.(*ast.Ident); ok && use.Obj == id.Obj && use != returnedID {
			return fmt.Errorf("proof.sql: используйте полученный ID в поле ID возвращаемого объекта")
		}
	}
	return nil
}

func nameSQLMethodOn(expr, receiver ast.Expr, method string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return false
	}
	if id, ok := receiver.(*ast.Ident); ok {
		actual, ok := sel.X.(*ast.Ident)
		return ok && id.Obj != nil && actual.Obj == id.Obj
	}
	return sel.X == receiver
}

func (g *queryGoSource) nameSQLScanDestination(fn queryFunc, stmt ast.Stmt, id *ast.Ident) bool {
	decl, ok := stmt.(*ast.DeclStmt)
	if !ok {
		return false
	}
	group, ok := decl.Decl.(*ast.GenDecl)
	spec, isValue := id.Obj.Decl.(*ast.ValueSpec)
	return ok && isValue && group.Tok == token.VAR && len(group.Specs) == 1 && group.Specs[0] == spec &&
		len(spec.Names) == 1 && len(spec.Values) == 0 && spec.Type != nil && g.namePointerBuiltin(fn, spec.Type, "int64")
}

func (g *queryGoSource) nameSQLErrorReturn(fn queryFunc, stmt ast.Stmt, errObj *ast.Object, resultType ast.Expr) bool {
	guard, ok := stmt.(*ast.IfStmt)
	if !ok || errObj == nil || guard.Init != nil || guard.Else != nil || len(guard.Body.List) != 1 {
		return false
	}
	cond, ok := guard.Cond.(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ || !g.namePointerBuiltin(fn, cond.Y, "nil") {
		return false
	}
	tested, ok := cond.X.(*ast.Ident)
	ret, returns := guard.Body.List[0].(*ast.ReturnStmt)
	if !ok || tested.Obj != errObj || !returns || len(ret.Results) != 2 {
		return false
	}
	zero, ok := ret.Results[0].(*ast.CompositeLit)
	failure, returnsError := ret.Results[1].(*ast.Ident)
	return ok && returnsError && failure.Obj == errObj && len(zero.Elts) == 0 &&
		nameExpression(zero.Type) == nameExpression(resultType)
}

func nameSQLRecordID(record *ast.CompositeLit) *ast.Ident {
	var id *ast.Ident
	for _, elem := range record.Elts {
		field, ok := elem.(*ast.KeyValueExpr)
		if !ok || nameIdentifier(field.Key) != "ID" {
			continue
		}
		value, ok := field.Value.(*ast.Ident)
		if !ok || id != nil {
			return nil
		}
		id = value
	}
	return id
}

func (g *queryGoSource) nameSQLTransaction(fn queryFunc, tx *ast.Ident) bool {
	if tx.Obj == nil {
		return false
	}
	binding, ok := tx.Obj.Decl.(*ast.AssignStmt)
	if !ok || binding.Tok != token.DEFINE || len(binding.Lhs) != 2 || len(binding.Rhs) != 1 {
		return false
	}
	bound, ok := binding.Lhs[0].(*ast.Ident)
	begin, calls := binding.Rhs[0].(*ast.CallExpr)
	if !ok || bound.Obj != tx.Obj || !calls || len(begin.Args) != 0 {
		return false
	}
	method, ok := begin.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Begin" {
		return false
	}
	db, ok := method.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	receiver, ok := db.X.(*ast.Ident)
	if !ok || receiver.Obj == nil || receiver.Obj != nameMethodReceiver(fn) {
		return false
	}
	at := slices.Index(fn.node.Body.List, ast.Stmt(binding))
	if at < 0 || at+1 >= len(fn.node.Body.List) {
		return false
	}
	errID, ok := binding.Lhs[1].(*ast.Ident)
	return ok && g.nameSQLErrorReturn(fn, fn.node.Body.List[at+1], errID.Obj, fn.node.Type.Results.List[0].Type) &&
		g.nameSQLDBField(fn, db.Sel.Name)
}

func (g *queryGoSource) nameSQLDBField(fn queryFunc, field string) bool {
	files, err := g.nameGoPackage(fn)
	if err != nil {
		return false
	}
	receiver := recvType(fn.node)
	var found bool
	for file, tree := range files {
		obj := tree.Scope.Lookup(receiver)
		if obj == nil {
			continue
		}
		spec, ok := obj.Decl.(*ast.TypeSpec)
		if found || !ok || spec.Assign.IsValid() {
			return false
		}
		structure, ok := spec.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, entry := range structure.Fields.List {
			if nameHasParameter(entry, field) {
				ptr, ok := entry.Type.(*ast.StarExpr)
				found = ok && g.namePackageSelector(file, ptr.X, "database/sql", "DB")
			}
		}
		if !found {
			return false
		}
	}
	return found
}

func (g *queryGoSource) nameSQLTransactionUses(fn queryFunc, tx *ast.Object, query, commit *ast.CallExpr) bool {
	binding := tx.Decl.(*ast.AssignStmt)
	valid := true
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, stack []ast.Node) bool {
		if !valid {
			return false
		}
		if branch, ok := node.(*ast.BranchStmt); ok && branch.Tok == token.GOTO {
			valid = false
			return false
		}
		id, ok := node.(*ast.Ident)
		if !ok || id.Obj != tx || id == binding.Lhs[0] {
			return true
		}
		valid = g.nameSQLTransactionCall(fn, id, stack, query, commit)
		return false
	})
	return valid
}

func (g *queryGoSource) nameSQLTransactionCall(fn queryFunc, tx *ast.Ident, stack []ast.Node, query, commit *ast.CallExpr) bool {
	if len(stack) < 3 {
		return false
	}
	sel, ok := stack[len(stack)-1].(*ast.SelectorExpr)
	call, calls := stack[len(stack)-2].(*ast.CallExpr)
	if !ok || !calls || sel.X != tx || call.Fun != sel {
		return false
	}
	if call == query || call == commit {
		return true
	}
	if sel.Sel.Name == "Rollback" && len(stack) == 4 && len(call.Args) == 0 && call.Pos() < query.Pos() {
		stmt, deferred := stack[len(stack)-3].(*ast.DeferStmt)
		return deferred && stmt.Call == call
	}
	if sel.Sel.Name != "QueryRow" || len(call.Args) == 0 || call.Pos() >= query.Pos() || slices.ContainsFunc(stack, func(node ast.Node) bool {
		switch node.(type) {
		case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt:
			return true
		}
		return false
	}) {
		return false
	}
	statement, err := g.nameSQLText(fn, call.Args[0])
	return err == nil && nameSingleSQLStatement(statement) && sqlWord(sqlStatementAt(statement, 1), 0) == "SELECT"
}
