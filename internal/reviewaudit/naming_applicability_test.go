package reviewaudit

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNameApplicabilityUsesGoContract(t *testing.T) {
	root, report := fixture(t)
	const code = `package sample
import "os"
import "testing"
type cache struct {
	hits int
}
type failure = error
var active int
func New() *cache { return &cache{} }
func length(s string) int { return len(s) }
func verify() failure { return nil }
func read() int { return length("fixed") }
func (c *cache) peek() { c.hits++ }
func count() { active++ }
func local() { c := &cache{}; c.hits++ }
func (c cache) copyOnly() { c.hits++ }
func rebind(c *cache) { c = &cache{}; c.hits = 1 }
func redirect(c, other *cache) { c = other; c.hits++ }
func mutate(c *cache) { c.hits = 1 }
func simultaneous(c *cache) { c, c.hits = &cache{}, 1; _ = c }
func afterJump(c *cache, skip bool) {
	if skip { goto write }
	c = &cache{}
write:
	c.hits++
}
func immediate(c *cache) { (func() { c.hits++ })() }
func delayed(c, other *cache) {
	c = &cache{}
	defer func() { c.hits++ }()
	c = other
}
func delayedCapturedRebind(input *cache) {
	selected := new(cache)
	defer func() { selected.hits++ }()
	selected = input
}
func delayedArgumentBeforeRebind(input *cache) {
	selected := new(cache)
	defer func(value *cache) { value.hits++ }(selected)
	selected = input
}
func delayedRebindInAnotherClosure(input *cache) {
	selected := new(cache)
	defer func() { selected.hits++ }()
	defer func() { selected = input }()
}
func unused(c *cache) { _ = func() { c.hits++ } }
func stored(c *cache) { run := func() { c.hits++ }; run() }
func builtinFresh(c *cache) { c = new(cache); c.hits++ }
func localAddress(c *cache) { var local cache; c = &local; c.hits++ }
func inBranch(c *cache, local bool) { if local { c = &cache{}; c.hits++ } }
func imported(c *os.File) { *c = os.File{} }
func indirect(c *cache) { alias := c; alias.hits++ }
func pass(c *cache) *cache { return c }
type holder struct { item *cache }
func passHolder(c holder) holder { return c }
func passList(c []*cache) []*cache { return c }
func throughReturnedField(c *cache) { alias := passHolder(holder{item:c}).item; alias.hits++ }
func throughReturnedIndex(c *cache) { alias := passList([]*cache{c})[0]; alias.hits++ }
type cachePointer *cache
func throughConversion(c *cache) { alias := cachePointer(c); alias.hits++ }
func throughNamedClosure(c *cache) { get := func() (out *cache) { out = c; return }; get().hits++ }
func readOnlyLocalConversion() { alias := cachePointer(new(cache)); alias.hits++ }
func returnedAlias(c *cache) { alias := pass(c); alias.hits++ }
func directAlias(c *cache) { pass(c).hits++ }
func localResult() { alias := pass(new(cache)); alias.hits++ }
func forwardedPair(c *cache) (*cache, *cache) { return pair(c) }
func forwardingAlias(c *cache) { alias, _ := forwardedPair(c); alias.hits++ }
func returnedClosure(c *cache) { get := func() *cache { return c }; get().hits++ }
func namedAlias(c *cache) (out *cache) { out = c; return }
func namedResult(c *cache) { alias := namedAlias(c); alias.hits++ }
func (c *cache) self() *cache { return c }
func (c *cache) inc() { c.hits++ }
func ordinaryMethodReturn(c *cache) { alias := c.self(); alias.hits++ }
func localMethodReturn() { alias := new(cache).self(); alias.hits++ }
func methodExpressionReturn(c *cache) { alias := (*cache).self(c); alias.hits++ }
func methodStoredValueReturn(c *cache) { get := c.self; alias := get(); alias.hits++ }
func methodMutatorExpression(c *cache) { (*cache).inc(c) }
func pair(c *cache) (*cache, *cache) { return c, new(cache) }
func reversePair(c *cache) (*cache, *cache) { return new(cache), c }
func firstReturnAlias(c *cache) { alias, _ := pair(c); alias.hits++ }
func secondReturnAlias(c *cache) { _, alias := reversePair(c); alias.hits++ }
func selectedLocalReturn(c *cache) { _, local := pair(c); local.hits++ }
func localAliasAmongReturns() { alias, _ := pair(new(cache)); alias.hits++ }
func aliasedAfterAssignment(c *cache) { var alias *cache; alias, _ = pair(c); alias.hits++ }
func updateNested(w struct{ p *cache }) { w.p.hits++ }
func updateThroughNewWrapper(input *cache) {
	wrapper := &struct{ p *cache }{p: input}
	wrapper.p.hits++
}
func updateLocalWrapper() {
	wrapper := &struct{ p *cache }{p: new(cache)}
	wrapper.p.hits++
}
func updateWrapperThroughHelper(input *cache) { updateNested(struct{ p *cache }{p: input}) }
func updateCopiedCounter(input int) {
	wrapper := &struct{ hits int }{hits: input}
	wrapper.hits++
}
type embeddedPointer struct { *cache }
type embeddedValue struct { cache }
func updatePromotedPointer(input embeddedPointer) { input.hits++ }
func updatePromotedValue(input embeddedValue) { input.hits++ }
func wrap(c *cache) { mutate(c) }
func wrapLocal() { c := &cache{}; mutate(c) }
func (c *cache) bump() { c.hits++ }
func wrapMethod(c *cache) { c.bump() }
func captureMethod(c *cache) {
	run := c.bump
	c = &cache{}
	run()
}
func captureLocalMethod() {
	c := &cache{}
	run := c.bump
	run()
}
func copiedAddress(c cache) { mutate(&c) }
func forcedFreshJump(c *cache) {
	c = &cache{}
	goto write
write:
	c.hits++
}
func conditionalClosure(c *cache, suppress bool) {
	run := func() { c.hits++ }
	if suppress { run = func() {} }
	run()
}
func conditionalClosureRebind(c *cache, suppress bool) {
	p := new(cache)
	run := func() { p = c }
	if suppress { run = func() {} }
	run()
	p.hits++
}
func conditionalClosureLocal(suppress bool) {
	p := new(cache)
	run := func() { p = new(cache) }
	if suppress { run = func() {} }
	run()
	p.hits++
}
func afterDeferredRebind(c *cache) {
	defer func() { c = &cache{} }()
	c.hits++
}
func delayedLocalArg(c *cache) { c = &cache{}; defer mutate(c) }
func replaceWithNewMap(c map[string]int) {
	c = make(map[string]int, func() int { clear(c); return 0 }())
}
func reset(m map[string]int) { clear(m) }
func previousIteration(c *cache) {
	local := &cache{}
	for i := 0; i < 2; i++ {
		local.hits++
		local = c
	}
}
func previousRangeIteration(c *cache) {
	local := &cache{}
	for range 2 {
		local.hits++
		local = c
	}
}
func freshEachIteration(c *cache) {
	for range 2 {
		c = &cache{}
		c.hits++
	}
}
func rebindOnlyInLoop(c *cache, n int) {
	for range n { c = &cache{} }
	c.hits++
}
func updateRangedAliases(input []*cache) {
	for _, alias := range input { alias.hits++ }
}
func updateRangedCopies(input []cache) {
	for _, copy := range input { copy.hits++ }
}
func updateVariadic(index int, inputs ...*cache) {
	if index < len(inputs) { inputs[index].hits++ }
}
func updateVariadicSecond(input *cache) { updateVariadic(1, new(cache), input) }
func updateVariadicSpread(inputs []*cache) { updateVariadic(0, inputs...) }
func updateVariadicLocalSpread() { updateVariadic(0, []*cache{new(cache)}...) }
func updateVariadicEmpty() { updateVariadic(0) }
func replaceVariadicSlot(inputs ...*cache) { inputs[0] = nil }
func replaceLocalVariadicSlot(input *cache) { replaceVariadicSlot(new(cache), input) }
func replaceSpreadVariadicSlot(inputs []*cache) { replaceVariadicSlot(inputs...) }
func replaceVariadicSlotAfterLocalCall(inputs []*cache) {
	replaceVariadicSlot(inputs[0])
	replaceVariadicSlot(inputs...)
}
func rebindVariadicSlice(external []*cache, inputs ...*cache) {
	inputs = external
	inputs[0] = nil
}
func replaceReboundVariadicSlot(inputs []*cache) { rebindVariadicSlice(inputs, new(cache)) }
func rebindVariadicSliceInLoop(external []*cache, inputs ...*cache) {
	for i := 0; i < 2; i++ {
		inputs[0] = nil
		inputs = external
	}
}
func replaceLoopReboundVariadicSlot(inputs []*cache) { rebindVariadicSliceInLoop(inputs, new(cache)) }
func storeVariadicElement(external *cache, inputs ...*cache) {
	inputs[0] = external
	inputs[0].hits++
}
func writeStoredVariadicElement(input *cache) { storeVariadicElement(input, new(cache)) }
func TestLen(t *testing.T) { _ = length("fixed") }
func fixture() error { return os.WriteFile("fixture", nil, 0o600) }
func verifyFixture() error { return fixture() }
`
	write(t, filepath.Join(root, "sample.go"), code)
	for _, tc := range []struct {
		line, symbol, check, reason, want string
	}{
		{"func New", "New", "result", "Конструктор не возвращает данные.", "объявляет возвращаемое значение"},
		{"func New", "New", "writes", "Конструктор возвращает новый объект из литерала.", ""},
		{"hits int", "hits", "result", "Поле содержит число и не объявляет возврат.", ""},
		{"func length", "length", "writes", "Длина вычисляется по строке, внешних записей нет.", ""},
		{"func length", "length", "result", "Помощник не возвращает данные.", "объявляет возвращаемое значение"},
		{"func verify()", "verify", "result", "Сигнатура возвращает только ошибку через псевдоним.", ""},
		{"func read()", "read", "result", "Обёртка не объявляет возврат.", "объявляет возвращаемое значение"},
		{"func (c *cache) peek", "peek", "writes", "Метод только читает кэш.", "изменение состояния"},
		{"func count()", "count", "writes", "Глобальные данные не меняются.", "изменение состояния"},
		{"func local()", "local", "writes", "Меняется только созданный локально объект.", ""},
		{"func (c cache) copyOnly", "copyOnly", "writes", "Поле изменяется у копии получателя.", ""},
		{"func rebind", "rebind", "writes", "Меняется только локальная привязка указателя.", ""},
		{"func redirect", "redirect", "writes", "Входные объекты не меняются.", "изменение состояния"},
		{"func mutate", "mutate", "writes", "Входной объект не меняется.", "изменение состояния"},
		{"func simultaneous", "simultaneous", "writes", "Меняется только новый объект.", "изменение состояния"},
		{"func afterJump", "afterJump", "writes", "Меняется только новый объект.", "изменение состояния"},
		{"func immediate", "immediate", "writes", "Тело не меняет входной объект.", "изменение состояния"},
		{"func delayed", "delayed", "writes", "Отложенный вызов меняет локальный объект.", "изменение состояния"},
		{"func delayedCapturedRebind", "delayedCapturedRebind", "writes", "Отложенный вызов меняет созданный локально объект.", "изменение состояния"},
		{"func delayedArgumentBeforeRebind", "delayedArgumentBeforeRebind", "writes", "Аргумент сохраняет указатель на локальный объект.", ""},
		{"func delayedRebindInAnotherClosure", "delayedRebindInAnotherClosure", "writes", "Отложенный вызов меняет созданный локально объект.", "изменение состояния"},
		{"func unused", "unused", "writes", "Тело замыкания не запускается.", ""},
		{"func stored", "stored", "writes", "Тело не меняет входной объект.", "изменение состояния"},
		{"func builtinFresh", "builtinFresh", "writes", "Новый объект создан встроенной функцией.", ""},
		{"func localAddress", "localAddress", "writes", "Запись идёт в локальную переменную.", ""},
		{"func inBranch", "inBranch", "writes", "В ветке меняется только новый объект.", ""},
		{"func imported", "imported", "writes", "Переданный объект не изменяется.", "изменение состояния"},
		{"func indirect", "indirect", "writes", "Копия указателя меняет только локальные данные.", "изменение состояния"},
		{"func returnedAlias", "returnedAlias", "writes", "Запись меняет локальный объект.", "изменение состояния"},
		{"func throughReturnedField", "throughReturnedField", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func throughReturnedIndex", "throughReturnedIndex", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func throughConversion", "throughConversion", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func throughNamedClosure", "throughNamedClosure", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func readOnlyLocalConversion", "readOnlyLocalConversion", "writes", "Меняются только локальные данные.", ""},
		{"func directAlias", "directAlias", "writes", "Запись меняет локальный объект.", "изменение состояния"},
		{"func localResult", "localResult", "writes", "Запись меняет локальный объект.", ""},
		{"func forwardingAlias", "forwardingAlias", "writes", "Запись меняет локальный объект.", "изменение состояния"},
		{"func returnedClosure", "returnedClosure", "writes", "Запись меняет локальный объект.", "изменение состояния"},
		{"func namedResult", "namedResult", "writes", "Запись меняет локальный объект.", "изменение состояния"},
		{"func ordinaryMethodReturn", "ordinaryMethodReturn", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func localMethodReturn", "localMethodReturn", "writes", "Меняются только локальные данные.", ""},
		{"func methodExpressionReturn", "methodExpressionReturn", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func methodStoredValueReturn", "methodStoredValueReturn", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func methodMutatorExpression", "methodMutatorExpression", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func firstReturnAlias", "firstReturnAlias", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func secondReturnAlias", "secondReturnAlias", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func selectedLocalReturn", "selectedLocalReturn", "writes", "Меняются только локальные данные.", ""},
		{"func localAliasAmongReturns", "localAliasAmongReturns", "writes", "Меняются только локальные данные.", ""},
		{"func aliasedAfterAssignment", "aliasedAfterAssignment", "writes", "Меняются только локальные данные.", "изменение состояния"},
		{"func updateNested", "updateNested", "writes", "По значению передана копия структуры.", "изменение состояния"},
		{"func updateThroughNewWrapper", "updateThroughNewWrapper", "writes", "Новая структура изолирует запись.", "изменение состояния"},
		{"func updateLocalWrapper", "updateLocalWrapper", "writes", "Структура хранит ссылку на новый локальный объект.", ""},
		{"func updateWrapperThroughHelper", "updateWrapperThroughHelper", "writes", "Копия структуры изолирует запись помощника.", "изменение состояния"},
		{"func updateCopiedCounter", "updateCopiedCounter", "writes", "Поле хранит копию числа.", ""},
		{"func updatePromotedPointer", "updatePromotedPointer", "writes", "Счётчик меняется в копии входной структуры.", "изменение состояния"},
		{"func updatePromotedValue", "updatePromotedValue", "writes", "Вложенный счётчик скопирован вместе со структурой.", ""},
		{"func wrap(c", "wrap", "writes", "Обёртка не меняет вход.", "изменение состояния"},
		{"func wrapLocal", "wrapLocal", "writes", "Помощник меняет созданный локально объект.", ""},
		{"func wrapMethod", "wrapMethod", "writes", "Обёртка не меняет вход.", "изменение состояния"},
		{"func captureMethod(", "captureMethod", "writes", "Вызов меняет только новый объект.", "изменение состояния"},
		{"func captureLocalMethod", "captureLocalMethod", "writes", "Вызов меняет только созданный локально объект.", ""},
		{"func afterDeferredRebind", "afterDeferredRebind", "writes", "Указатель заменяется до записи.", "изменение состояния"},
		{"func delayedLocalArg", "delayedLocalArg", "writes", "Помощнику передаётся новый объект.", ""},
		{"func replaceWithNewMap", "replaceWithNewMap", "writes", "Создаётся новая карта.", "изменение состояния"},
		{"func copiedAddress", "copiedAddress", "writes", "Помощник меняет копию аргумента.", ""},
		{"func forcedFreshJump", "forcedFreshJump", "writes", "Указатель заменён до перехода.", ""},
		{"func conditionalClosure", "conditionalClosure", "writes", "Замыкание с записью заменяется.", "изменение состояния"},
		{"func conditionalClosureRebind", "conditionalClosureRebind", "writes", "Запись затрагивает только новый объект.", "изменение состояния"},
		{"func conditionalClosureLocal", "conditionalClosureLocal", "writes", "Оба варианта вызова оставляют указатель на локальный объект.", ""},
		{"func reset", "reset", "writes", "Входная карта не меняется.", "изменение состояния"},
		{"func previousIteration", "previousIteration", "writes", "В цикле меняется локальное значение.", "изменение состояния"},
		{"func previousRangeIteration", "previousRangeIteration", "writes", "В цикле меняется локальное значение.", "изменение состояния"},
		{"func freshEachIteration", "freshEachIteration", "writes", "Каждая запись меняет только новый объект.", ""},
		{"func rebindOnlyInLoop", "rebindOnlyInLoop", "writes", "Указатель заменяется до записи.", "изменение состояния"},
		{"func updateRangedAliases", "updateRangedAliases", "writes", "Цикл изменяет только копии локальных значений.", "изменение состояния"},
		{"func updateRangedCopies", "updateRangedCopies", "writes", "Цикл изменяет значения отдельных локальных копий.", ""},
		{"func updateVariadicSecond", "updateVariadicSecond", "writes", "Помощник меняет только локальный объект.", "изменение состояния"},
		{"func updateVariadicSpread", "updateVariadicSpread", "writes", "Помощник меняет только локальный срез.", "изменение состояния"},
		{"func updateVariadicLocalSpread", "updateVariadicLocalSpread", "writes", "Меняется объект из локального среза.", ""},
		{"func updateVariadicEmpty", "updateVariadicEmpty", "writes", "Вариадические аргументы отсутствуют.", ""},
		{"func replaceLocalVariadicSlot", "replaceLocalVariadicSlot", "writes", "Замена слота изменяет только срез, созданный вызовом.", ""},
		{"func replaceSpreadVariadicSlot", "replaceSpreadVariadicSlot", "writes", "Замена слота не достигает исходного среза.", "изменение состояния"},
		{"func replaceVariadicSlotAfterLocalCall", "replaceVariadicSlotAfterLocalCall", "writes", "Оба вызова заменяют слоты локального среза.", "изменение состояния"},
		{"func replaceReboundVariadicSlot", "replaceReboundVariadicSlot", "writes", "Первоначальный вариадический срез остаётся локальным.", "изменение состояния"},
		{"func replaceLoopReboundVariadicSlot", "replaceLoopReboundVariadicSlot", "writes", "Ни одна итерация не пишет в исходный срез.", "изменение состояния"},
		{"func writeStoredVariadicElement", "writeStoredVariadicElement", "writes", "Изменения ограничены локальным слотом.", "изменение состояния"},
		{"func TestLen", "TestLen", "result", "У теста нет возвращаемых значений.", ""},
		{"func TestLen", "TestLen", "writes", "Тест сравнивает вычисление без записи.", ""},
		{"func fixture()", "fixture", "writes", "Фикстура не записывает файл.", "WriteFile"},
		{"func verifyFixture", "verifyFixture", "writes", "Обёртка только проверяет вход.", "WriteFile"},
	} {
		t.Run(tc.symbol+"/"+tc.check, func(t *testing.T) {
			for i, line := range strings.Split(code, "\n") {
				if !strings.Contains(line, tc.line) {
					continue
				}
				location := "sample.go:" + strconv.Itoa(i+1)
				object := location + "#" + tc.symbol
				rule := Rule{
					Targets: []Target{{Object: object, Symbol: tc.symbol, Location: location}},
					Evidence: []Evidence{{Object: object, Check: tc.check, Result: "not_applicable",
						Location: location, Observation: tc.reason}},
				}
				assertTargetCheck(t, checkNameEvidence(root, report, "", "", "XR-1", rule), tc.want)
				return
			}
			t.Fatalf("нет строки %q", tc.line)
		})
	}
}

func TestNameApplicabilityRejectsFalseResultInRecordProgressAndGate(t *testing.T) {
	root, path := fixture(t)
	write(t, filepath.Join(root, "sample.go"), "package sample\nfunc sample() int { return 4 }\n")
	report := completed(t, root, path)
	rule := findTargetRule(t, &report, namingRule)
	target := rule.Targets[0]
	rule.Objects, rule.Result = []string{target.Object}, "pending"
	rule.Evidence = []Evidence{
		{Object: target.Object, Check: "meaning", Symbol: target.Symbol, Location: target.Location,
			Observation: "Функция выдаёт число для пробы.", Result: "checked",
			WordChecks: []WordCheck{{Word: "sample", Meaning: "проба", Fact: "возвращает 4",
				Location: target.Location, Result: "checked"}}},
		{Object: target.Object, Check: "writes", Result: "not_applicable",
			Location: target.Location, Observation: "Тело состоит из возврата константы."},
	}
	save(t, path, report)
	proposal := Evidence{Object: target.Object, Check: "result", Result: "not_applicable",
		Location: target.Location, Observation: "Заявлено отсутствие возвращаемых данных."}
	input, err := json.Marshal([]Evidence{proposal})
	if err != nil {
		t.Fatal(err)
	}
	inputPath := filepath.Join(t.TempDir(), "proposal.json")
	write(t, inputPath, string(input))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := RecordNameEvidenceBatch(root, path, "XR-1", inputPath, "", "")
	if err != nil || got.Saved || len(got.Issues) != 1 || !strings.Contains(got.Issues[0].Message, "объявляет возвращаемое значение") {
		t.Fatalf("пакет с ложной неприменимостью: %+v, %v", got, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("отклонённый пакет изменил отчёт: %v", err)
	}
	rule.Result = "checked"
	rule.Evidence = append(rule.Evidence, proposal)
	save(t, path, report)
	state, err := NameProgress(root, path, "XR-1", "", "")
	if err != nil || state.Closed != 0 || state.Rejected != 1 {
		t.Fatalf("ложная отметка не попала в отклонённые: %+v, %v", state, err)
	}
	assertTargetCheck(t, Validate(root, path, "XR-1"), "объявляет возвращаемое значение")
}

func TestNameApplicabilityTemplateKeepsMeaningRequired(t *testing.T) {
	const object = "sample.go:3#fixture"
	rows, err := EvidenceTemplates("", "STYLE-001", "", object, "not_applicable", "")
	if err != nil || len(rows) != 2 || rows[0].Check != "result" || rows[1].Check != "writes" {
		t.Fatalf("ожидались только result и writes: %+v, %v", rows, err)
	}
	for _, row := range rows {
		if row.Location != "sample.go:3" || row.Observation != "" {
			t.Fatalf("основание неприменимости надо заполнить: %+v", row)
		}
	}
	if _, err := EvidenceTemplates("", "STYLE-001", "meaning", object, "not_applicable", ""); err == nil {
		t.Fatal("шаблон разрешил пропустить смысловую проверку имени")
	}
}
