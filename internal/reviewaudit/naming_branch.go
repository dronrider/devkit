package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// Verify the operation at its call site. The only indirect form accepted is a
// transparent variadic adapter that obtains the timeout and forwards all args.
func (g *queryGoSource) checkNameBranchWrite(e Evidence, fn queryFunc) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	proof := pair.Proof
	effect := proof.Effect
	if len(w.Calls) != 0 || pair.ActualAt != w.WriteAt || effect.OpenAt != "" || effect.Path != "" || proof.Type != "" || len(proof.Guards) != 0 {
		return fmt.Errorf("proof.effect: укажите одну прямую операцию с веткой Git")
	}
	typed, err := g.nameStateSource(fn)
	if err != nil {
		return err
	}
	path := nameGitPath{g: g, fn: fn, typed: typed}
	call, parents, err := g.call(fn, w.WriteAt, func(x ast.Expr) bool {
		return path.variadicGitAdapter(x) || g.namePackageSelector(fn, x, nameGitrunImport, "Run")
	})
	if err != nil || !sameNameExpression(call, proof.Expression) || call.Ellipsis.IsValid() {
		return fmt.Errorf("proof.expression: укажите полный вызов Git с проверяемыми аргументами")
	}
	if err = path.checkCallPath(call, parents); err != nil {
		return err
	}
	if len(call.Args) == 0 || nameIdentifier(call.Args[0]) == "" {
		return fmt.Errorf("proof.expression: передайте каталог переменной без вызовов")
	}
	args := g.nameGitArgs(fn, call, "Run")
	if len(args) > 0 && nameIdentifier(call.Args[2]) == "" {
		if literal, ok := call.Args[2].(*ast.BasicLit); !ok || literal.Kind != token.INT {
			return fmt.Errorf("proof.expression: таймаут не должен вычисляться вызовом")
		}
	}
	if _, ok := call.Fun.(*ast.Ident); ok && len(call.Args) > 1 {
		args = call.Args[1:]
	}
	push := effect.Kind == "git_branch_push"
	if push {
		if len(args) != 3 || nameSettingKey(args[0]) != "push" {
			return fmt.Errorf("proof.effect: ожидается push с одним репозиторием и одной ссылкой")
		}
	} else if len(args) != 4 || nameSettingKey(args[0]) != "fetch" || nameSettingKey(args[1]) != "--no-tags" {
		return fmt.Errorf("proof.effect: ожидается fetch --no-tags с одной ссылкой")
	}
	remote, spec := args[len(args)-2], args[len(args)-1]
	name := nameSettingKey(remote)
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " /:\\*\t\r\n") || !sameNameExpression(remote, effect.Remote) {
		return fmt.Errorf("proof.effect.remote: укажите точное имя репозитория")
	}
	var id, source *ast.Ident
	if push {
		revision, ref := nameGitRefspec(spec)
		var ok bool
		source, ok = revision.(*ast.Ident)
		id, _ = ref.(*ast.Ident)
		if !ok || id == nil || source.Obj == id.Obj || !path.stableBranchParameter(source, call) || !sameNameExpression(source, w.Value) || !sameNameExpression(id, w.Target) {
			return fmt.Errorf("write_evidence: неверная ревизия или ветка push")
		}
	} else {
		id, _ = spec.(*ast.Ident)
	}
	if id == nil || id.Name != pair.Actual {
		return fmt.Errorf("actual: укажите идентификатор ссылки Git")
	}
	init := nameGitLocalInitializer(id, path.stableLocal(id, call))
	sum, ok := init.(*ast.BinaryExpr)
	if !ok || sum.Op != token.ADD {
		return fmt.Errorf("proof.effect: ссылка должна иметь неизменное определение")
	}
	branch, ok := sum.Y.(*ast.Ident)
	if !ok || source != nil && source.Obj == branch.Obj || !path.stableBranchParameter(branch, call) {
		return fmt.Errorf("proof.effect: имя ветки изменилось или не определено")
	}
	head := `"refs/heads/" + ` + branch.Name
	if push {
		if !sameNameExpression(init, head) {
			return fmt.Errorf("proof.effect: нужна ветка refs/heads/")
		}
	} else {
		source, sourceErr := parser.ParseExpr(w.Value)
		target, targetErr := parser.ParseExpr(w.Target)
		tracking := strconv.Quote("refs/remotes/"+name+"/") + " + " + branch.Name
		refspec := head + " + " + strconv.Quote(":refs/remotes/"+name+"/") + " + " + branch.Name
		if sourceErr != nil || targetErr != nil || !sameNameExpression(init, refspec) ||
			!sameNameExpression(source, head) || !sameNameExpression(target, tracking) {
			return fmt.Errorf("write_evidence: fetch должен связывать одну ветку с её отслеживаемой ссылкой")
		}
	}
	if objects := nameProofObjects(pair); len(objects) > 0 && !sameObjectName(objects, []string{"branch"}) && !sameObjectName(objects, identifierWords(id.Name)) {
		return fmt.Errorf("proof.effect: объект записи не соответствует ветке")
	}
	return checkNameWriteWordLinks(proof.Words, nameWriteLines(e, map[string]bool{w.WriteAt: true, nameRef(fn, g.fset.Position(init.Pos()).Line): true}))
}

func (p nameGitPath) variadicGitAdapter(expr ast.Expr) bool {
	if _, ok := expr.(*ast.Ident); !ok {
		return false
	}
	fn := p.typed.localFunction(expr)
	if fn.node == nil || fn.node.Recv != nil || fn.node.Body == nil || p.g.importPath(fn, "gitrun") != nameGitrunImport {
		return false
	}
	return sameNameExpression(&ast.FuncLit{Type: fn.node.Type, Body: fn.node.Body}, `func(root string, args ...string) (string,error) {
 limit,err:=gitrun.Timeout()
 if err!=nil{return "",err}
 return gitrun.Run(root,args,limit)
 }`)
}

// A reference suffix or revision must come from an unchanged string input.
// An arbitrary local initializer could instead inject a second refspec.
func (p nameGitPath) stableBranchParameter(id *ast.Ident, call *ast.CallExpr) bool {
	field, ok := p.stableLocal(id, call).(*ast.Field)
	return ok && nameStateContains(p.fn.node.Type.Params, field) && nameIdentifier(field.Type) == "string"
}
