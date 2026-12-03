package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

// NameEventStream describes the exact sequence and the JSON path carrying the
// serialized input in the final frame. Array positions use decimal indices.
type NameEventStream struct {
	Events      []string                    `json:"events"`
	PayloadPath []string                    `json:"payload_path"`
	Properties  []NameEventStreamProperty   `json:"properties,omitempty"`
	InputFields []NameEventStreamField      `json:"input_fields,omitempty"`
	Handler     *NameEventStreamHandler     `json:"handler"`
	OutputLinks []NameEventStreamOutputLink `json:"output_links,omitempty"`
}

// NameEventStreamProperty checks a string at a JSON path of one frame.
type NameEventStreamProperty struct {
	Event int      `json:"event"`
	Path  []string `json:"path"`
	Value string   `json:"value"`
}

// NameEventStreamField binds a Go field of the original payload to its JSON key.
type NameEventStreamField struct {
	Field string `json:"field"`
	JSON  string `json:"json"`
}

// NameEventStreamOutputLink identifies the same item in an earlier frame and
// in the final frame's output array at the indicated index.
type NameEventStreamOutputLink struct {
	Event      int      `json:"event"`
	IndexPath  []string `json:"index_path"`
	ItemPath   []string `json:"item_path"`
	OutputPath []string `json:"output_path"`
}

type nameStreamObject struct{ fields map[string]any }

type nameStreamOutput struct {
	index int64
	item  *nameStreamObject
	path  []string
}

type nameMarshaledStreamInput struct{}
type nameStreamInputText struct{}
type nameStreamScalar struct{}
type nameStreamDerivedText struct{}

func (g *queryGoSource) checkNameHTTPEventStream(e Evidence, fn queryFunc) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	proof := pair.Proof
	stream := proof.Effect.Stream
	if proof.Type != "" || len(proof.Guards) != 0 || proof.Effect.OpenAt != "" || proof.Effect.Path != "" || len(write.Calls) != 0 ||
		len(stream.Events) == 0 || len(stream.PayloadPath) == 0 {
		return fmt.Errorf("proof.effect: укажите события и путь к финалу для прямой записи SSE")
	}
	params, body := fn.node.Type.Params.List, fn.node.Body.List
	if len(params) != 2 || len(params[0].Names) != 1 || len(params[1].Names) != 1 || len(body) < 3 {
		return fmt.Errorf("proof.effect: требуются параметры HTTP-ответа и финала")
	}
	writer, final := params[0].Names[0], params[1].Names[0]
	if !g.nameHTTPParam(fn, writer, 0) || nameHTTPContentType(body[0], writer.Obj) != "text/event-stream" ||
		write.Target != writer.Name || pair.Actual != writer.Name || pair.ActualAt != write.WriteAt {
		return fmt.Errorf("proof.effect: покажите SSE на исходном http.ResponseWriter")
	}
	assign, ok := body[1].(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return fmt.Errorf("proof.effect: покажите локальную функцию записи кадра")
	}
	sender, senderOK := assign.Lhs[0].(*ast.Ident)
	literal, literalOK := ast.Unparen(assign.Rhs[0]).(*ast.FuncLit)
	if !senderOK || sender.Obj == nil || sender.Obj.Decl != assign || !literalOK || !g.nameStreamFrame(fn, literal, writer.Obj, e) {
		return fmt.Errorf("proof.effect: кадр должен передавать один тип в event и JSON на исходном http.ResponseWriter")
	}
	if !g.nameStreamInputType(fn, params[1].Type, stream.InputFields) {
		return fmt.Errorf("proof.effect: поля финала и ключи JSON должны совпадать с input_fields")
	}
	if err := g.checkNameStreamHandler(fn, stream.Handler); err != nil {
		return err
	}
	if objects := nameProofObjects(pair); e.Result == "checked" && len(objects) != 0 && !sameObjectName(objects, identifierWords(pair.Actual)) {
		return fmt.Errorf("proof.effect: получатель SSE не соответствует объекту в имени")
	}
	properties := make(map[int][]NameEventStreamProperty)
	for _, property := range stream.Properties {
		if property.Event < 0 || property.Event >= len(stream.Events) || len(property.Path) == 0 {
			return fmt.Errorf("proof.effect: укажите кадр и путь для проверяемого поля")
		}
		properties[property.Event] = append(properties[property.Event], property)
	}
	links := make(map[int][]NameEventStreamOutputLink)
	for _, link := range stream.OutputLinks {
		if link.Event < 0 || link.Event >= len(stream.Events)-1 || len(link.IndexPath) == 0 ||
			len(link.ItemPath) == 0 || len(link.OutputPath) == 0 {
			return fmt.Errorf("proof.effect: укажите предыдущий кадр, поля индекса и объекта и путь к выходному массиву")
		}
		links[link.Event] = append(links[link.Event], link)
	}
	var outputs []nameStreamOutput
	verified := map[string]bool{
		write.WriteAt: true, nameRef(fn, g.fset.Position(body[0].Pos()).Line): true,
		stream.Handler.RegisterAt: true, stream.Handler.CallAt: true,
	}
	values := map[*ast.Object]any{}
	sent := 0
	var last any
	for _, stmt := range body[2:] {
		if declaration, ok := stmt.(*ast.AssignStmt); ok && sent == 0 {
			binding, value, ok := g.nameStreamDeclaration(fn, declaration, final.Obj, values)
			if !ok {
				return fmt.Errorf("proof.effect: данные кадров должны исходить из неизменяемых локальных значений")
			}
			values[binding] = value
		} else {
			call := nameHTTPCallStatement(stmt)
			if call == nil || len(call.Args) != 2 || !nameUsesObject(call.Fun, sender.Obj) || sent >= len(stream.Events) {
				return fmt.Errorf("proof.effect: покажите все последовательные вызовы записи кадров")
			}
			kind := nameString(ast.Unparen(call.Args[0]))
			if kind == "" || strings.ContainsAny(kind, "\r\n") || kind != stream.Events[sent] {
				return fmt.Errorf("proof.effect: порядок и типы событий должны совпадать с events")
			}
			value, ok := g.nameStreamValue(fn, call.Args[1], final.Obj, values)
			frame, isMap := value.(*nameStreamObject)
			if !ok || !isMap {
				return fmt.Errorf("proof.effect: поля кадра должны образовывать однозначный объект JSON")
			}
			frame.fields["type"] = kind
			for _, property := range properties[sent] {
				value, isString := nameStreamPath(frame, property.Path).(string)
				if !isString || value != property.Value {
					return fmt.Errorf("proof.effect: поле %v кадра %q не соответствует указанному значению", property.Path, kind)
				}
			}
			for _, link := range links[sent] {
				index, indexed := nameStreamPath(frame, link.IndexPath).(int64)
				item, found := nameStreamPath(frame, link.ItemPath).(*nameStreamObject)
				if !indexed || index < 0 || !found {
					return fmt.Errorf("proof.effect: кадр %q должен содержать числовую позицию и объект", kind)
				}
				outputs = append(outputs, nameStreamOutput{index: index, item: item, path: link.OutputPath})
			}
			last = frame
			sent++
		}
		verified[nameRef(fn, g.fset.Position(stmt.Pos()).Line)] = true
	}
	if sent != len(stream.Events) {
		return fmt.Errorf("proof.effect: порядок и количество событий должны совпадать с events")
	}
	if _, ok := nameStreamPath(last, stream.PayloadPath).(nameStreamInputText); !ok {
		return fmt.Errorf("proof.effect: финал в последнем кадре должен содержать входное значение, сериализованное в JSON")
	}
	for _, output := range outputs {
		items, ok := nameStreamPath(last, output.path).([]any)
		if !ok || output.index >= int64(len(items)) || items[output.index] != output.item {
			return fmt.Errorf("proof.effect: позиция в предыдущем кадре должна указывать на тот же объект в выходном массиве")
		}
	}
	return checkNameWriteWordLinks(proof.Words, verified)
}

func (g *queryGoSource) nameStreamFrame(fn queryFunc, literal *ast.FuncLit, writer *ast.Object, e Evidence) bool {
	params, body := literal.Type.Params.List, literal.Body.List
	if len(params) != 2 || len(params[0].Names) != 1 || len(params[1].Names) != 1 || len(body) != 3 ||
		!sameNameExpression(params[0].Type, "string") || !g.nameUniverseIdentifier(fn, "string") ||
		!g.nameStreamMapType(fn, params[1].Type) {
		return false
	}
	kind, fields := params[0].Names[0].Obj, params[1].Names[0].Obj
	tag, ok := body[0].(*ast.AssignStmt)
	if !ok || tag.Tok != token.ASSIGN || len(tag.Lhs) != 1 || len(tag.Rhs) != 1 || !nameUsesObject(tag.Rhs[0], kind) {
		return false
	}
	index, ok := ast.Unparen(tag.Lhs[0]).(*ast.IndexExpr)
	if !ok || !nameUsesObject(index.X, fields) || nameString(ast.Unparen(index.Index)) != "type" {
		return false
	}
	data, input := g.nameStreamMarshal(fn, body[1])
	if data == nil || !nameUsesObject(input, fields) {
		return false
	}
	wire, output := e.WriteEvidence, nameHTTPCallStatement(body[2])
	return output != nil && len(output.Args) == 4 &&
		g.namePackageSelector(fn, output.Fun, "fmt", "Fprintf") &&
		nameUsesObject(output.Args[0], writer) && nameString(ast.Unparen(output.Args[1])) == "event: %s\ndata: %s\n\n" &&
		nameUsesObject(output.Args[2], kind) && nameUsesObject(output.Args[3], data.Obj) &&
		nameRef(fn, g.fset.Position(output.Pos()).Line) == wire.WriteAt &&
		sameNameExpression(output, e.ObjectComparison.Proof.Expression) &&
		sameNameExpression(output.Args[3], wire.Value)
}

func (g *queryGoSource) nameStreamMarshal(fn queryFunc, stmt ast.Stmt) (*ast.Ident, ast.Expr) {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 || !sameNameExpression(assign.Lhs[1], "_") {
		return nil, nil
	}
	output, ok := ast.Unparen(assign.Lhs[0]).(*ast.Ident)
	call, isCall := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
	if !ok || output.Obj == nil || output.Obj.Decl != assign || !isCall || len(call.Args) != 1 ||
		!g.namePackageSelector(fn, call.Fun, "encoding/json", "Marshal") {
		return nil, nil
	}
	return output, call.Args[0]
}

func (g *queryGoSource) nameStreamDeclaration(fn queryFunc, stmt *ast.AssignStmt, final *ast.Object, values map[*ast.Object]any) (*ast.Object, any, bool) {
	if output, input := g.nameStreamMarshal(fn, stmt); output != nil {
		if !nameUsesObject(input, final) {
			return nil, nil, false
		}
		return output.Obj, nameMarshaledStreamInput{}, true
	}
	if stmt.Tok != token.DEFINE || len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 {
		return nil, nil, false
	}
	id, ok := stmt.Lhs[0].(*ast.Ident)
	if !ok || id.Obj == nil || id.Obj.Decl != stmt {
		return nil, nil, false
	}
	value, ok := g.nameStreamValue(fn, stmt.Rhs[0], final, values)
	return id.Obj, value, ok
}

func (g *queryGoSource) nameStreamValue(fn queryFunc, expr ast.Expr, final *ast.Object, values map[*ast.Object]any) (any, bool) {
	switch node := ast.Unparen(expr).(type) {
	case *ast.Ident:
		if node.Obj == nil {
			switch node.Name {
			case "true", "false", "nil":
				return nameStreamScalar{}, g.nameUniverseIdentifier(fn, node.Name)
			}
		}
		value, known := values[node.Obj]
		return value, known
	case *ast.BasicLit:
		if node.Kind == token.STRING {
			return nameString(node), true
		}
		if node.Kind == token.INT {
			number, err := strconv.ParseInt(node.Value, 0, 64)
			return number, err == nil
		}
		return nil, false
	case *ast.SelectorExpr:
		return nameStreamDerivedText{}, nameUsesObject(node.X, final)
	case *ast.BinaryExpr:
		left, leftOK := g.nameStreamValue(fn, node.X, final, values)
		right, rightOK := g.nameStreamValue(fn, node.Y, final, values)
		return nameStreamDerivedText{}, node.Op == token.ADD && leftOK && rightOK && nameStreamText(left) && nameStreamText(right)
	case *ast.CallExpr:
		if len(node.Args) != 1 || !sameNameExpression(node.Fun, "string") || !g.nameUniverseIdentifier(fn, "string") {
			return nil, false
		}
		id, ok := ast.Unparen(node.Args[0]).(*ast.Ident)
		if !ok {
			return nil, false
		}
		_, marshaled := values[id.Obj].(nameMarshaledStreamInput)
		return nameStreamInputText{}, marshaled
	case *ast.CompositeLit:
		return g.nameStreamComposite(fn, node, final, values)
	}
	return nil, false
}

func nameStreamText(value any) bool {
	switch value.(type) {
	case string, nameStreamDerivedText, nameStreamInputText:
		return true
	}
	return false
}

func (g *queryGoSource) nameStreamComposite(fn queryFunc, literal *ast.CompositeLit, final *ast.Object, values map[*ast.Object]any) (any, bool) {
	if g.nameStreamMapType(fn, literal.Type) {
		fields := map[string]any{}
		for _, entry := range literal.Elts {
			field, ok := entry.(*ast.KeyValueExpr)
			if !ok {
				return nil, false
			}
			key := nameString(ast.Unparen(field.Key))
			value, ok := g.nameStreamValue(fn, field.Value, final, values)
			if _, duplicate := fields[key]; key == "" || duplicate || !ok {
				return nil, false
			}
			fields[key] = value
		}
		return &nameStreamObject{fields: fields}, true
	}
	if literal.Type == nil || !sameNameExpression(literal.Type, "[]any") || !g.nameUniverseIdentifier(fn, "any") {
		return nil, false
	}
	elements := make([]any, 0, len(literal.Elts))
	for _, entry := range literal.Elts {
		value, ok := g.nameStreamValue(fn, entry, final, values)
		if !ok {
			return nil, false
		}
		elements = append(elements, value)
	}
	return elements, true
}

func (g *queryGoSource) nameStreamMapType(fn queryFunc, expr ast.Expr) bool {
	return expr != nil && sameNameExpression(expr, "map[string]any") &&
		g.nameUniverseIdentifier(fn, "string") && g.nameUniverseIdentifier(fn, "any")
}

func nameStreamPath(root any, path []string) any {
	for _, segment := range path {
		switch node := root.(type) {
		case *nameStreamObject:
			root = node.fields[segment]
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(node) || strconv.Itoa(index) != segment {
				return nil
			}
			root = node[index]
		default:
			return nil
		}
	}
	return root
}

func (g *queryGoSource) nameStreamInputType(fn queryFunc, expr ast.Expr, fields []NameEventStreamField) bool {
	typ, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok {
		return false
	}
	if typ.Name == "string" && typ.Obj == nil && g.nameUniverseIdentifier(fn, "string") {
		return len(fields) == 0
	}
	expected := make(map[string]string, len(fields))
	for _, field := range fields {
		if field.Field == "" || field.JSON == "" || expected[field.Field] != "" {
			return false
		}
		expected[field.Field] = field.JSON
	}
	files, err := g.nameGoPackage(fn)
	if err != nil {
		return false
	}
	definitions := 0
	for _, tree := range files {
		for _, decl := range tree.Decls {
			method, ok := decl.(*ast.FuncDecl)
			if ok && recvType(method) == typ.Name && (method.Name.Name == "MarshalJSON" || method.Name.Name == "MarshalText") {
				return false
			}
		}
		object := tree.Scope.Lookup(typ.Name)
		if object == nil {
			continue
		}
		definitions++
		spec, ok := object.Decl.(*ast.TypeSpec)
		if !ok || spec.Assign.IsValid() || (typ.Obj != nil && typ.Obj != object) {
			return false
		}
		structure, ok := spec.Type.(*ast.StructType)
		if !ok || len(structure.Fields.List) == 0 {
			return false
		}
		if !g.nameStreamJSONFields(fn, structure, expected) {
			return false
		}
	}
	return definitions == 1
}

func (g *queryGoSource) nameStreamJSONFields(fn queryFunc, structure *ast.StructType, expected map[string]string) bool {
	keys := make(map[string]bool, len(expected))
	count := 0
	for _, field := range structure.Fields.List {
		if len(field.Names) == 0 || !sameNameExpression(field.Type, "string") || !g.nameUniverseIdentifier(fn, "string") {
			return false
		}
		for _, name := range field.Names {
			key := name.Name
			if field.Tag != nil {
				if tag, present := reflect.StructTag(nameString(field.Tag)).Lookup("json"); present {
					if tag == "" || tag == "-" || strings.ContainsFunc(tag, func(r rune) bool {
						return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-'
					}) {
						return false
					}
					key = tag
				}
			}
			if !name.IsExported() || keys[key] || expected[name.Name] != key {
				return false
			}
			keys[key] = true
			count++
		}
	}
	return count == len(expected)
}
