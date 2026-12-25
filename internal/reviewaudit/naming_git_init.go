package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

func (g *queryGoSource) checkNameBareGitInit(e Evidence, fn queryFunc, command *ast.CallExpr) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	p := pair.Proof
	effect := p.Effect
	if command.Ellipsis.IsValid() || len(command.Args) != 7 ||
		!g.namePackageSelector(fn, command.Fun, "os/exec", "Command") ||
		!slices.EqualFunc(command.Args[:6], []string{"/usr/bin/git", "init", "-q", "--bare", "--template=", "--"},
			func(arg ast.Expr, value string) bool { return nameSettingKey(arg) == value }) ||
		w.Target != pair.Actual || effect.Path != w.Target || w.Value != `"--bare"` ||
		!sameNameExpression(command.Args[6], effect.Path) || p.Type != "" || len(p.Guards) != 0 {
		return fmt.Errorf("proof.effect: укажите системный Git с аргументами init -q --bare --template= -- и путь зеркала")
	}
	body := fn.node.Body
	bind, ok := nameFieldStatement(body, command).(*ast.AssignStmt)
	if !ok || bind.Tok != token.DEFINE || len(bind.Lhs) != 1 || len(bind.Rhs) != 1 || bind.Rhs[0] != command ||
		!g.nameOperationReachable(fn, bind) {
		return fmt.Errorf("proof.effect: укажите достижимое создание команды Git")
	}
	cmd := nameIdentifier(bind.Lhs[0])
	index := slices.Index(body.List, ast.Stmt(bind))
	if cmd == "" || len(body.List[index+1:]) != 5 {
		return fmt.Errorf("proof.effect: укажите окружение, запуск и проверку HEAD перед возвратом пути")
	}
	tail := body.List[index+1:]
	env, ok := tail[0].(*ast.AssignStmt)
	const initEnv = `.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}`
	if !ok || !sameNameAssignment(env, cmd+initEnv) || !g.nameUniverseIdentifier(fn, "string") {
		return fmt.Errorf("proof.effect: укажите изолированное окружение того же Git")
	}
	s, err := g.nameStateSource(fn)
	if err != nil {
		return err
	}
	tester := s.nameProcessTestParameter(fn)
	root, _ := ast.Unparen(command.Args[6]).(*ast.Ident)
	if !g.nameBareGitRoot(fn, bind, root, tester) {
		return fmt.Errorf("proof.effect: укажите новый временный каталог того же теста")
	}
	start, ok := tail[1].(*ast.IfStmt)
	if !ok || !g.nameBareGitRun(fn, start, bind.Lhs[0], tester, effect.OpenAt) {
		return fmt.Errorf("proof.effect: проверьте завершение того же Git")
	}
	read, err := g.nameCallExpression(fn, effect.Use.At, effect.Use.Expression)
	var join *ast.CallExpr
	if err == nil && len(read.Args) == 1 && g.namePackageSelector(fn, read.Fun, "os", "ReadFile") {
		join, _ = ast.Unparen(read.Args[0]).(*ast.CallExpr)
	}
	readout, assigned := tail[2].(*ast.AssignStmt)
	if effect.Use.Declaration != nameRef(fn, g.fset.Position(fn.node.Pos()).Line) ||
		!assigned || readout.Tok != token.DEFINE || len(readout.Lhs) != 2 || len(readout.Rhs) != 1 ||
		readout.Rhs[0] != read || !g.nameDurableCall(fn, join, "path/filepath", "Join", 2) ||
		!nameUsesObject(join.Args[0], root.Obj) || nameSettingKey(join.Args[1]) != "HEAD" {
		return fmt.Errorf("proof.effect.use: прочитайте HEAD того же зеркала после запуска")
	}
	check, ok := tail[3].(*ast.IfStmt)
	result, returned := tail[4].(*ast.ReturnStmt)
	if !ok || !g.nameBareGitHeadCheck(fn, check, readout, tester) || !returned ||
		len(result.Results) != 1 || !nameUsesObject(result.Results[0], root.Obj) {
		return fmt.Errorf("proof.effect.use: проверьте символическую ссылку HEAD и верните путь зеркала")
	}
	return checkNameWriteWordLinks(p.Words, nameWriteLines(e, map[string]bool{
		w.WriteAt: true, effect.OpenAt: true, effect.Use.At: true,
	}))
}

func (g *queryGoSource) nameBareGitRoot(fn queryFunc, command ast.Stmt, root *ast.Ident, tester *ast.Object) bool {
	if root == nil || root.Obj == nil || tester == nil {
		return false
	}
	decl, ok := root.Obj.Decl.(*ast.AssignStmt)
	if !ok || decl.Tok != token.DEFINE || len(decl.Lhs) != 2 || len(decl.Rhs) != 1 || !nameUsesObject(decl.Lhs[0], root.Obj) {
		return false
	}
	resolve, _ := ast.Unparen(decl.Rhs[0]).(*ast.CallExpr)
	if !g.nameDurableCall(fn, resolve, "path/filepath", "EvalSymlinks", 1) {
		return false
	}
	temp, ok := resolve.Args[0].(*ast.CallExpr)
	if !ok || len(temp.Args) != 0 || nameTestingMethod(temp, tester) != "TempDir" {
		return false
	}
	body := fn.node.Body
	index := slices.Index(body.List, ast.Stmt(decl))
	if index < 0 || index+2 >= len(body.List) || body.List[index+2] != command {
		return false
	}
	if index != 0 {
		helper := nameHTTPCallStatement(body.List[0])
		if index != 1 || helper == nil || len(helper.Args) != 0 || nameTestingMethod(helper, tester) != "Helper" {
			return false
		}
	}
	check, ok := body.List[index+1].(*ast.IfStmt)
	errID, named := decl.Lhs[1].(*ast.Ident)
	return ok && check.Init == nil && named && g.nameFlockNilComparison(fn, check.Cond, errID.Obj, token.NEQ) &&
		nameBareGitTestStops(check, tester)
}

func (g *queryGoSource) nameBareGitRun(fn queryFunc, guard *ast.IfStmt, cmd ast.Expr, tester *ast.Object, at string) bool {
	init, ok := guard.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 2 || len(init.Rhs) != 1 {
		return false
	}
	run, ok := ast.Unparen(init.Rhs[0]).(*ast.CallExpr)
	if !ok || len(run.Args) != 0 || !sameNameExpression(run, nameIdentifier(cmd)+".CombinedOutput()") ||
		nameRef(fn, g.fset.Position(run.Pos()).Line) != at {
		return false
	}
	errID, ok := init.Lhs[1].(*ast.Ident)
	return ok && g.nameFlockNilComparison(fn, guard.Cond, errID.Obj, token.NEQ) && nameBareGitTestStops(guard, tester)
}

func (g *queryGoSource) nameBareGitHeadCheck(fn queryFunc, guard *ast.IfStmt, read *ast.AssignStmt, tester *ast.Object) bool {
	or, ok := ast.Unparen(guard.Cond).(*ast.BinaryExpr)
	errID, named := read.Lhs[1].(*ast.Ident)
	if guard.Init != nil || !ok || or.Op != token.LOR || !named ||
		!g.nameFlockNilComparison(fn, or.X, errID.Obj, token.NEQ) || !nameBareGitTestStops(guard, tester) {
		return false
	}
	not, ok := ast.Unparen(or.Y).(*ast.UnaryExpr)
	if !ok || not.Op != token.NOT {
		return false
	}
	prefix, _ := ast.Unparen(not.X).(*ast.CallExpr)
	if !g.nameDurableCall(fn, prefix, "strings", "HasPrefix", 2) || nameSettingKey(prefix.Args[1]) != "ref: refs/heads/" {
		return false
	}
	convert, ok := ast.Unparen(prefix.Args[0]).(*ast.CallExpr)
	head, named := read.Lhs[0].(*ast.Ident)
	if !ok || !named || head.Obj == nil || len(convert.Args) != 1 || !nameUsesObject(convert.Args[0], head.Obj) {
		return false
	}
	builtin, ok := ast.Unparen(convert.Fun).(*ast.Ident)
	return ok && builtin.Name == "string" && builtin.Obj == nil && g.nameUniverseIdentifier(fn, "string")
}

func nameBareGitTestStops(guard *ast.IfStmt, tester *ast.Object) bool {
	if guard.Else != nil || len(guard.Body.List) != 1 {
		return false
	}
	call := nameHTTPCallStatement(guard.Body.List[0])
	return call != nil && slices.Contains([]string{"Fatal", "Fatalf"}, nameTestingMethod(call, tester))
}
