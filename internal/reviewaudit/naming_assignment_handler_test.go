package reviewaudit

import (
	"path/filepath"
	"strings"
	"testing"
)

const nameHandlerFixture = `package sample
import ("fmt"; "net/http")
type server struct {
 catalog []string
 mux *http.ServeMux
}
func New(extra []string) (*server, error) {
 for _, entry := range extra { _ = entry }
 s := &server{mux: http.NewServeMux()}
 s.catalog = []string{"core"}
 s.catalog = append(s.catalog, extra...)
 s.mux.HandleFunc("GET /", s.auth(s.show))
 return s, nil
}
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
 s.mux.ServeHTTP(w, r)
}
func (s *server) auth(next func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
 return func(w http.ResponseWriter, r *http.Request) {
  if r.URL == nil { return }
  next(w, r)
 }
}
func (s *server) show(w http.ResponseWriter, r *http.Request) {
 fmt.Fprint(w, map[string]any{"catalog": s.catalog})
}
func (s *server) other(w http.ResponseWriter, r *http.Request) {}
`

func TestNameAssignmentHandlerReadsTheConstructedInstance(t *testing.T) {
	for _, tc := range []struct {
		name, old, replacement, want string
	}{
		{name: "wrapped_handler"},
		{"direct_handler", "s.auth(s.show)", "s.show", ""},
		{"wrong_callback", "s.auth(s.show)", "s.auth(s.other)", "свяжите обработчик"},
		{"wrong_instance", "s.auth(s.show)", "s.auth((&server{}).show)", "свяжите обработчик"},
		{"callback_not_called", "next(w, r)", "_ = next", "свяжите обработчик"},
		{"callback_called_with_other_request", "next(w, r)", "next(w, nil)", "свяжите обработчик"},
		{"wrong_dispatch", "s.mux.ServeHTTP(w, r)", "http.DefaultServeMux.ServeHTTP(w, r)", "покажите ServeHTTP"},
		{"mux_replaced", "return s, nil", "s.mux = http.NewServeMux()\n return s, nil", "сохраните поле и mux"},
		{"mux_passed_to_another_function", "return s, nil", "fmt.Println(s.mux)\n return s, nil", "сохраните поле и mux"},
		{"field_replaced", "return s, nil", "s.catalog = nil\n return s, nil", "сохраните поле и mux"},
		{"field_reset_in_append", "append(s.catalog, extra...)", "append(s.catalog[:0], extra...)", "сохраните поле и mux"},
		{"field_replaced_in_range", "return s, nil", "for _, s.catalog = range [][]string{nil} {}\n return s, nil", "сохраните поле и mux"},
		{"field_pointer_escapes", "return s, nil", "fmt.Println(&s.catalog)\n return s, nil", "сохраните поле и mux"},
		{"field_writes_outside_constructor", "fmt.Fprint(w,", "s.catalog = nil; fmt.Fprint(w,", "сохраните поле и mux"},
		{"instance_escapes", "return s, nil", "fmt.Println(s)\n return s, nil", "сохраните поле и mux"},
		{"other_instance_returned", "return s, nil", "return &server{}, nil", "верните зарегистрированный экземпляр"},
		{"initialization_after_infinite_loop", "s.catalog = []string", "for {}\n s.catalog = []string", "достижимую инициализацию"},
		{"unreachable_handler", "fmt.Fprint(w,", "return; fmt.Fprint(w,", "чтение записанного поля"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := nameHandlerFixture
			if tc.old != "" {
				code = strings.Replace(code, tc.old, tc.replacement, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			handler := &NameAssignmentHandler{RegisterAt: at("s.mux.HandleFunc"), Middleware: at("func (s *server) auth"), ServeHTTP: at("func (s *server) ServeHTTP")}
			if tc.name == "direct_handler" {
				handler.Middleware = ""
			}
			word, target, value := "", "s.catalog", `[]string{"core"}`
			write := at("s.catalog = []string")
			entry := Evidence{
				Object: at("func New") + "#New", Check: "writes", Result: "checked", Location: write,
				Observation: "Конструктор заполняет каталог, обработчик читает его у этого экземпляра.",
				ObjectComparison: &NameObjectComparison{
					Expected: []string{}, Actual: "catalog", ActualAt: write, NoExpectationReason: "New не называет поле.",
					Proof: &NameObjectProof{Expression: target, Words: []NameProofWord{}, Assignment: &NameAssignmentWrite{
						Writes:  []NameAssignmentSite{{At: write, Target: target, Value: value}},
						Use:     NameCodeUse{Declaration: at("func (s *server) show"), At: at(`"catalog": s.catalog`), Expression: target},
						Handler: handler,
					}},
				},
				WriteEvidence: &WriteEvidence{Word: &word, Target: target, Value: value, WriteAt: write},
			}
			assertTargetCheck(t, checkNameEntry(entry, at("func New"), []string{"New"}, source), tc.want)
			gitT(t, source.root, "init", "-q")
			rows, err := EvidenceTemplates(source.root, "STYLE-001", "writes", entry.Object, "checked", "http_handler")
			if err != nil || len(rows) != 1 {
				t.Fatalf("шаблон из исходника: %+v, %v", rows, err)
			}
			if tc.want != "" {
				if rows[0].Observation != "" {
					t.Fatalf("для испорченного исходника заполнено доказательство: %+v", rows[0])
				}
				return
			}
			if rows[0].WriteEvidence.WriteAt != write || rows[0].Observation == "" {
				t.Fatalf("шаблон не нашёл инициализацию: %+v", rows[0])
			}
			assertTargetCheck(t, checkNameEntry(rows[0], at("func New"), []string{"New"}, source), "")
		})
	}
}

func TestNameAssignmentHandlerSkipsFilesOutsideItsPackage(t *testing.T) {
	source, at := nameCurrentProofFixture(t, nameHandlerFixture)
	const foreign = "outside/handler.go"
	write(t, filepath.Join(source.root, foreign), "package outside\nfunc ServeHTTP() {}\n")
	source.names[foreign] = true
	g := newQueryGoSource(source)
	constructor, err := g.declaration(at("func New"))
	if err != nil {
		t.Fatal(err)
	}
	scope, err := g.nameStateSource(constructor)
	if err != nil {
		t.Fatal(err)
	}
	ref := at("func (s *server) ServeHTTP")
	server, err := g.declaration(ref)
	if err != nil {
		t.Fatal(err)
	}
	owner := scope.TypeOf(server.node.Recv.List[0].Names[0])
	if !scope.assignmentHandlerServe(constructor, owner, "mux", ref) {
		t.Fatal("отклонён обработчик проверяемого пакета")
	}
	if scope.assignmentHandlerServe(constructor, owner, "mux", foreign+":2") {
		t.Fatal("принято объявление чужого пакета")
	}
	if g.files[foreign] != nil {
		t.Fatal("проверка обработчика разобрала исходник чужого пакета")
	}
}

func TestNameAssignmentHandlerTemplateIncludesRegistration(t *testing.T) {
	entries, err := EvidenceTemplates("", "STYLE-001", "writes", "sample.go:3#New", "checked", "http_handler")
	if err != nil || len(entries) != 1 {
		t.Fatalf("шаблон HTTP-чтения: %+v, %v", entries, err)
	}
	pair := entries[0].ObjectComparison
	if pair == nil || pair.Proof == nil || pair.Proof.Assignment == nil || pair.Proof.Assignment.Handler == nil ||
		pair.Proof.Assignment.Handler.RegisterAt == "" || pair.Proof.Assignment.Handler.ServeHTTP == "" ||
		pair.Proof.Words == nil || len(pair.Proof.Words) != 0 {
		t.Fatalf("поля шаблона HTTP-чтения: %+v", pair)
	}
}
