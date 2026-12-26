package reviewaudit

import (
	"go/ast"
	"os"
	"slices"
	"strings"
)

// nameTemplateFromSource fills a candidate only if the regular validator
// accepts it. Unsupported or ambiguous source keeps the editable template.
func nameTemplateFromSource(dir, kind string, entry Evidence) (Evidence, bool) {
	if entry.Check != "writes" || entry.Result != "checked" ||
		!slices.Contains([]string{"durable_json", "assignment", "http_handler"}, kind) {
		return Evidence{}, false
	}
	declaration, _, _ := strings.Cut(entry.Object, "#")
	symbol := nameObjectSymbol(entry.Object)
	if symbol == "" || !isGoRef(declaration) {
		return Evidence{}, false
	}
	top, err := gitRaw(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Evidence{}, false
	}
	root := strings.TrimSpace(top)
	files, err := os.OpenRoot(root)
	if err != nil {
		return Evidence{}, false
	}
	defer files.Close()
	source := evidenceSource{root: root, files: files, cache: make(map[string][]string)}
	g := newQueryGoSource(&source)
	fn, err := g.declaration(declaration)
	if err != nil || fn.base || fn.node.Name.Name != symbol {
		return Evidence{}, false
	}
	words := identifierWords(symbol)
	if kind == "durable_json" {
		candidate, ok := g.durableJSONTemplate(fn, entry.Object, words)
		return candidate, ok && checkNameEntryFromSource(candidate, declaration, words, &source) == nil
	}
	if len(expectedNameWords(words)) != 0 {
		return Evidence{}, false
	}
	return g.assignmentTemplate(fn, entry.Object, words, kind, &source)
}

func (g *queryGoSource) templateAt(fn queryFunc, node ast.Node) string {
	return nameRef(fn, g.fset.Position(node.Pos()).Line)
}

func (g *queryGoSource) durableJSONTemplate(entry queryFunc, object string, words []string) (Evidence, bool) {
	expected := expectedNameWords(words)
	if len(expected) == 0 {
		return Evidence{}, false
	}
	scope, err := g.nameStateSource(entry)
	if err != nil {
		return Evidence{}, false
	}
	writer := entry
	var calls []NameWriteCall
	var forward *ast.CallExpr
	body := entry.node.Body.List
	if len(body) == 3 {
		forward, _ = nameFileReturn(body[2]).(*ast.CallExpr)
		if forward == nil || len(forward.Args) != 2 {
			return Evidence{}, false
		}
		writer = scope.localFunction(forward.Fun)
		if writer.node == nil {
			return Evidence{}, false
		}
		names := paramNames(writer.node.Type.Params)
		if len(names) != len(forward.Args) {
			return Evidence{}, false
		}
		hop := NameWriteCall{At: g.templateAt(entry, forward), Declaration: g.templateAt(writer, writer.node)}
		for i, name := range names {
			hop.Bindings = append(hop.Bindings, NameCallBinding{Parameter: name, Argument: nameExpression(forward.Args[i])})
		}
		calls = []NameWriteCall{hop}
	}
	var marshal, temporary, rename *ast.CallExpr
	var data *ast.Object
	for node := range ast.Preorder(writer.node.Body) {
		if stmt, ok := node.(*ast.AssignStmt); ok {
			call, value, _ := nameDurableBinding(stmt)
			if g.nameDurableCall(writer, call, "encoding/json", "Marshal", 1) {
				if marshal != nil {
					return Evidence{}, false
				}
				marshal, data = call, value
			}
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			continue
		}
		switch {
		case g.nameDurableCall(writer, call, "os", "CreateTemp", 2):
			if temporary != nil {
				return Evidence{}, false
			}
			temporary = call
		case g.nameDurableCall(writer, call, "os", "Rename", 2):
			if rename != nil {
				return Evidence{}, false
			}
			rename = call
		}
	}
	if marshal == nil || data == nil || temporary == nil || rename == nil {
		return Evidence{}, false
	}
	origin := marshal.Args[0]
	if forward != nil {
		origin = scope.argument(writer, forward, scope.object(origin))
	}
	payload := nameFileParameter(entry, origin)
	input := nameFileParameter(writer, marshal.Args[0])
	if payload == nil || input == nil {
		return Evidence{}, false
	}
	path := nameExpression(rename.Args[1])
	encodeAt, writeAt := g.templateAt(writer, marshal), g.templateAt(writer, rename)
	expression := nameExpression(marshal)
	word := expected[len(expected)-1]
	proof := &NameObjectProof{Expression: expression}
	for _, name := range expected {
		proof.Words = append(proof.Words, NameProofWord{Word: name, Role: "object", Fact: ReviewFact{
			Location: encodeAt, Quote: expression, Value: nameExpression(marshal.Args[0]),
			Text: "Кодируется исходный параметр записи JSON.",
		}})
	}
	return Evidence{
		Object: object, Check: "writes", Result: "checked", Location: writeAt,
		Observation:      "Исходная запись сериализуется в JSON и сохраняется по построенному пути с проверкой ошибок и синхронизацией.",
		ObjectComparison: &NameObjectComparison{Expected: expected, Actual: input.Name, ActualAt: encodeAt, Proof: proof},
		WriteEvidence: &WriteEvidence{Word: &word, Target: path, Value: data.Name, WriteAt: writeAt, Calls: calls,
			File: &NameFileWrite{Path: path, Role: "content", PayloadAt: g.templateAt(entry, payload.Decl.(*ast.Field)),
				EncodeAt: encodeAt, TemporaryAt: g.templateAt(writer, temporary)}},
	}, true
}

func (g *queryGoSource) assignmentTemplate(fn queryFunc, object string, words []string, kind string, source *evidenceSource) (Evidence, bool) {
	scope, err := g.nameStateSource(fn)
	if err != nil {
		return Evidence{}, false
	}
	var readers []queryFunc
	for file, tree := range scope.files {
		for _, node := range tree.Decls {
			if decl, ok := node.(*ast.FuncDecl); ok && decl.Body != nil && decl != fn.node {
				readers = append(readers, queryFunc{file: file.file, base: file.base, node: decl})
			}
		}
	}
	slices.SortFunc(readers, func(a, b queryFunc) int {
		if a.file != b.file {
			return strings.Compare(a.file, b.file)
		}
		return int(a.node.Pos() - b.node.Pos())
	})
	var candidate Evidence
	for _, stmt := range fn.node.Body.List {
		assign, ok := stmt.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			continue
		}
		field, ok := ast.Unparen(assign.Lhs[0]).(*ast.SelectorExpr)
		if !ok {
			continue
		}
		writeAt := g.templateAt(fn, assign)
		target, value := nameExpression(field), nameExpression(assign.Rhs[0])
		if candidate.Object != "" && candidate.WriteEvidence.Target == target {
			continue
		}
		for _, reader := range readers {
			if candidate.Object != "" && candidate.WriteEvidence.Target == target {
				break
			}
			var handler *NameAssignmentHandler
			if kind == "http_handler" {
				handler = g.templateHandler(scope, fn, field, reader, readers)
				if handler == nil {
					continue
				}
			} else if reader.file != fn.file {
				continue
			}
			for node := range ast.Preorder(reader.node.Body) {
				read, ok := node.(*ast.SelectorExpr)
				if !ok || read.Sel.Name != field.Sel.Name || nameIsAssignmentTarget(reader, read) {
					continue
				}
				word := ""
				proof := &NameObjectProof{
					Expression: target, Words: []NameProofWord{},
					Assignment: &NameAssignmentWrite{
						Writes: []NameAssignmentSite{{At: writeAt, Target: target, Value: value}},
						Use: NameCodeUse{Declaration: g.templateAt(reader, reader.node), At: g.templateAt(reader, read),
							Expression: nameExpression(read)},
						Handler: handler,
					},
				}
				next := Evidence{
					Object: object, Check: "writes", Result: "checked", Location: writeAt,
					Observation: "Сохранено присваивание поля нового экземпляра и чтение того же поля у потребителя.",
					ObjectComparison: &NameObjectComparison{Expected: []string{},
						NoExpectationReason: "Имя конструктора не называет записываемое поле.",
						Actual:              field.Sel.Name, ActualAt: writeAt, Proof: proof},
					WriteEvidence: &WriteEvidence{Word: &word, Target: target, Value: value, WriteAt: writeAt},
				}
				if checkNameEntryFromSource(next, g.templateAt(fn, fn.node), words, source) == nil {
					if candidate.Object != "" && candidate.WriteEvidence.Target != target {
						return Evidence{}, false
					}
					candidate = next
					break
				}
			}
		}
	}
	return candidate, candidate.Object != ""
}

func (g *queryGoSource) templateHandler(scope *nameStateSource, fn queryFunc, field *ast.SelectorExpr, reader queryFunc, methods []queryFunc) *NameAssignmentHandler {
	owner := scope.TypeOf(field.X)
	if scope.handlerReceiver(reader, owner) == nil {
		return nil
	}
	serve := slices.IndexFunc(methods, func(method queryFunc) bool {
		return method.node.Name.Name == "ServeHTTP" && scope.handlerReceiver(method, owner) != nil
	})
	if serve < 0 {
		return nil
	}
	for _, stmt := range fn.node.Body.List {
		expr, ok := stmt.(*ast.ExprStmt)
		if !ok {
			continue
		}
		register, ok := expr.X.(*ast.CallExpr)
		if !ok || calledName(register.Fun) != "HandleFunc" || len(register.Args) != 2 {
			continue
		}
		callback := register.Args[1]
		middleware := ""
		if wrap, ok := ast.Unparen(callback).(*ast.CallExpr); ok {
			if len(wrap.Args) != 1 {
				continue
			}
			i := slices.IndexFunc(methods, func(method queryFunc) bool {
				return method.node.Name.Name == calledName(wrap.Fun) && scope.handlerReceiver(method, owner) != nil
			})
			if i < 0 {
				continue
			}
			middleware = g.templateAt(methods[i], methods[i].node)
			callback = wrap.Args[0]
		}
		if calledName(callback) == reader.node.Name.Name {
			return &NameAssignmentHandler{RegisterAt: g.templateAt(fn, register), Middleware: middleware,
				ServeHTTP: g.templateAt(methods[serve], methods[serve].node)}
		}
	}
	return nil
}
