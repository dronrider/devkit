package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"path"
	"reflect"
	"slices"
	"strings"
	"text/template/parse"
)

type nameRuntimeGoResultRecord struct {
	nameRuntimeResultRecord
	Branches     []nameRuntimeResultRun `json:"branches,omitempty"`
	TemplateData string                 `json:"template_data,omitempty"`
}

func checkNameRuntimeGoResult(record nameRuntimeGoResultRecord, source *nameRuntimeSource) error {
	g := newQueryGoSource(source.source)
	fn, err := g.declaration(record.Declaration)
	if err != nil {
		return fmt.Errorf("proof.runtime.payload.declaration: %w", err)
	}
	_, declLine, _, _ := evidenceLocation(record.Declaration)
	if g.fset.PositionFor(fn.node.Pos(), false).Line != declLine || fn.node.Name.Name != nameObjectSymbol(record.Object) ||
		fn.node.Type.Results == nil || len(fn.node.Type.Results.List) != 1 ||
		len(fn.node.Type.Results.List[0].Names) > 1 {
		return fmt.Errorf("proof.runtime.payload.declaration: укажите проверяемую функцию с одним результатом")
	}
	if err := g.checkNameRuntimeGoReturn(fn, source, record.Returned); err != nil {
		return err
	}
	if err := g.checkNameRuntimeGoReturn(fn, source, record.Negative.Returned); err != nil {
		return fmt.Errorf("proof.runtime.payload.negative: %w", err)
	}
	if err := g.checkNameRuntimeGoConsumer(fn, source, record.Read.nameRuntimeSite, record.TemplateData); err != nil {
		return err
	}

	commands := []nameRuntimeCommand{record.Command, record.Negative.Command}
	returns := map[string]bool{record.Returned.At: true}
	for _, branch := range record.Branches {
		if !validNameRuntimeCommand(branch.Command) || slices.ContainsFunc(commands, func(cmd nameRuntimeCommand) bool {
			return reflect.DeepEqual(cmd, branch.Command)
		}) || branch.Read.nameRuntimeSite != record.Read.nameRuntimeSite || !sameNameRuntimeResult(branch) || returns[branch.Returned.At] {
			return fmt.Errorf("proof.runtime.payload.branches: для каждого дополнительного return нужен отдельный прогон с тем же потребителем и совпадающими наблюдениями")
		}
		if err := g.checkNameRuntimeGoReturn(fn, source, branch.Returned); err != nil {
			return fmt.Errorf("proof.runtime.payload.branches: %w", err)
		}
		commands = append(commands, branch.Command)
		returns[branch.Returned.At] = true
	}
	var missing string
	ast.Inspect(fn.node.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			at := nameRef(fn, g.fset.PositionFor(n.Pos(), false).Line)
			if !returns[at] {
				missing = at
			}
		}
		return missing == ""
	})
	if missing != "" {
		return fmt.Errorf("proof.runtime.payload.branches: добавьте отдельный прогон для return в %s", missing)
	}
	return nil
}

func (g *queryGoSource) checkNameRuntimeGoReturn(fn queryFunc, source *nameRuntimeSource, observed nameRuntimeObservation) error {
	ret, _, err := g.nameForwardReturn(fn, observed.At)
	if err != nil {
		return fmt.Errorf("proof.runtime.payload.returned.at: %w", err)
	}
	start, finish := g.fset.PositionFor(ret.Pos(), false), g.fset.PositionFor(ret.End(), false)
	_, line, _, _ := evidenceLocation(observed.At)
	if start.Line != line {
		return fmt.Errorf("proof.runtime.payload.returned.at: укажите физическую строку return в файле")
	}
	count := 1 + finish.Line - start.Line
	lines, err := source.lines(observed.At, count)
	if err != nil {
		return fmt.Errorf("proof.runtime.payload.returned.at: %w", err)
	}
	from := start.Column - 1
	end := strings.LastIndexByte(lines, '\n') + finish.Column
	if len(ret.Results) != 1 || observed.Quote != lines[from:end] || !sameNameExpression(ret.Results[0], observed.Expression) {
		return fmt.Errorf("proof.runtime.payload.returned: процитируйте полную инструкцию return и её выражение в %s", observed.At)
	}
	if literal, ok := ast.Unparen(ret.Results[0]).(*ast.BasicLit); ok && literal.Kind == token.INT {
		if value := constant.MakeFromLiteral(literal.Value, token.INT, 0); value.ExactString() != *observed.Value {
			return fmt.Errorf("proof.runtime.payload.returned.value: наблюдение должно совпадать с целым литералом %s", value)
		}
	}
	return nil
}

func (g *queryGoSource) checkNameRuntimeGoConsumer(fn queryFunc, source *nameRuntimeSource, site nameRuntimeSite, templateData string) error {
	file, line, _, err := evidenceLocation(site.At)
	if err != nil {
		return fmt.Errorf("proof.runtime.payload.read.at: %w", err)
	}
	lines, err := source.lines(site.At, 1+strings.Count(site.Quote, "\n"))
	if err != nil {
		return fmt.Errorf("proof.runtime.payload.read.at: %w", err)
	}
	if err := checkFactQuote(site.Quote, lines); err != nil {
		return fmt.Errorf("proof.runtime.payload.read: %w", err)
	}
	if path.Ext(file) == ".go" && templateData == "" && g.nameRuntimeGoCallUsed(fn, file, line, site) {
		return nil
	}
	if slices.Contains([]string{".html", ".tmpl", ".gotmpl"}, path.Ext(file)) && fn.node.Recv != nil {
		body, err := g.source.read(file, false)
		if err == nil && g.nameRuntimeTemplateData(fn, templateData, site.Expression) &&
			nameRuntimeTemplateReads(body, line, site) {
			return nil
		}
	}
	return fmt.Errorf("proof.runtime.payload.read: покажите точное выражение потребителя результата %s в %s", fn.node.Name.Name, site.At)
}

func (g *queryGoSource) nameRuntimeGoCallUsed(fn queryFunc, file string, line int, site nameRuntimeSite) bool {
	tree, err := g.parseFile(file, false)
	if err != nil || fn.node.Recv != nil || path.Dir(file) != path.Dir(fn.file) || tree.Name.Name != g.files[fn.file].Name.Name {
		return false
	}
	if !strings.Contains(site.Quote, site.Expression) {
		return false
	}
	callsProducer := func(expr ast.Expr) bool {
		call, ok := ast.Unparen(expr).(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == fn.node.Name.Name && (id.Obj == nil || id.Obj.Decl == fn.node)
	}
	matches := 0
	ast.Inspect(tree, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok && g.fset.PositionFor(call.Pos(), false).Line == line && sameNameExpression(call, site.Expression) &&
			slices.ContainsFunc(call.Args, callsProducer) {
			matches++
		}
		return true
	})
	return matches == 1
}

// The independent run identifies the data passed to the template. Resolve the
// root field against that type so a same-named method on another type cannot
// serve as the consumer.
func (g *queryGoSource) nameRuntimeTemplateData(fn queryFunc, ref, selector string) bool {
	file, line, base, err := evidenceLocation(ref)
	if err != nil || base || file != fn.file {
		return false
	}
	parts := strings.Split(selector, ".")
	if len(parts) != 3 || parts[0] != "" || parts[2] != fn.node.Name.Name {
		return false
	}
	var root *ast.StructType
	matches := 0
	for _, object := range g.files[file].Scope.Objects {
		spec, ok := object.Decl.(*ast.TypeSpec)
		if !ok || g.fset.PositionFor(spec.Pos(), false).Line != line {
			continue
		}
		matches++
		root, _ = spec.Type.(*ast.StructType)
	}
	if matches != 1 || root == nil {
		return false
	}
	for _, field := range root.Fields.List {
		if !slices.ContainsFunc(field.Names, func(id *ast.Ident) bool { return id.Name == parts[1] }) {
			continue
		}
		typ := ast.Unparen(field.Type)
		if ptr, ok := typ.(*ast.StarExpr); ok {
			typ = ast.Unparen(ptr.X)
		}
		return nameIdentifier(typ) == recvType(fn.node)
	}
	return false
}

func nameRuntimeTemplateReads(body string, line int, site nameRuntimeSite) bool {
	tree := parse.New("consumer")
	tree.Mode = parse.SkipFuncCheck
	if _, err := tree.Parse(body, "", "", map[string]*parse.Tree{}); err != nil {
		return false
	}
	matches := 0
	var inspect func(*parse.ListNode)
	inspect = func(list *parse.ListNode) {
		if list == nil {
			return
		}
		for _, node := range list.Nodes {
			switch n := node.(type) {
			case *parse.ActionNode:
				if nameRuntimeTemplateAction(body, line, site, n) {
					matches++
				}
			case *parse.IfNode:
				inspect(n.List)
				inspect(n.ElseList)
			case *parse.RangeNode:
				inspect(n.ElseList)
			case *parse.WithNode:
				inspect(n.ElseList)
			}
		}
	}
	inspect(tree.Root)
	return matches == 1
}

func nameRuntimeTemplateAction(body string, line int, site nameRuntimeSite, action *parse.ActionNode) bool {
	pipe := action.Pipe
	if action.Line != line || len(pipe.Decl) != 0 || len(pipe.Cmds) != 1 || len(pipe.Cmds[0].Args) != 1 {
		return false
	}
	field, ok := pipe.Cmds[0].Args[0].(*parse.FieldNode)
	if !ok || field.String() != site.Expression {
		return false
	}
	start := strings.LastIndex(body[:field.Position()], "{{")
	if start < 0 {
		return false
	}
	before, _, found := strings.Cut(body[field.Position():], "}}")
	return found && body[start:int(field.Position())+len(before)+2] == site.Quote
}
