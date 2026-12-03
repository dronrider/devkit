package reviewaudit

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestNameHTTPHTMLResponse(t *testing.T) {
	const helper = "s.tpl.ExecuteTemplate(w, name, data)"
	const site = `s.render(w, "express.html", data)`
	const fixture = `package sample
import (
	"html/template"
	"log"
	"net/http"
)
type Server struct {
	tpl *template.Template
	routes []string
}
var other http.ResponseWriter
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Cache-Control", "no-store")
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}
func (s *Server) cookie(w http.ResponseWriter, r *http.Request) string {
	http.SetCookie(w, &http.Cookie{Name: "token", Value: "value"})
	return "value"
}
func (s *Server) expressPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "" {
		http.NotFound(w, r)
		return
	}
	data := map[string]any{"cookie": s.cookie(w, r)}
	for _, route := range s.routes {
		data[route] = route
	}
	s.render(w, "express.html", data)
}
`
	for _, tc := range []struct {
		name, from, to, actual, siteWriter, renderExpr, variant, want string
	}{
		{name: "rendered page with auxiliary headers and early error"},
		{name: "content length suppresses body", from: `"Cache-Control", "no-store"`, to: `"content-length", "0"`, want: "proof.effect"},
		{name: "conflicting content type", from: `"Cache-Control", "no-store"`, to: `"Content-Type", "application/json"`, want: "proof.effect"},
		{name: "explicit HTML content type", from: `"Cache-Control", "no-store"`, to: `"Content-Type", "text/html; charset=utf-8"`},
		{name: "template field declared in another file", variant: "split"},
		{name: "ambiguous render between build targets", variant: "alternate", want: "proof.effect"},
		{name: "nonerror status in http.Error", from: "http.NotFound(w, r)", to: `http.Error(w, "old page", http.StatusOK)`, want: "proof.effect"},
		{name: "client error in another branch", from: "http.NotFound(w, r)", to: `http.Error(w, "forbidden", http.StatusForbidden)`},
		{name: "wrong actual template", actual: "other.html", want: "proof.effect"},
		{name: "wrong template type", from: `"html/template"`, to: `"text/template"`, want: "proof.effect"},
		{name: "different handler writer", from: site, to: `s.render(other, "express.html", data)`, siteWriter: "other", want: "proof.effect"},
		{name: "different body writer", from: helper, to: "s.tpl.ExecuteTemplate(other, name, data)", renderExpr: "s.tpl.ExecuteTemplate(other, name, data)", want: "proof.effect"},
		{name: "different template argument", from: helper, to: `s.tpl.ExecuteTemplate(w, "other.html", data)`, renderExpr: `s.tpl.ExecuteTemplate(w, "other.html", data)`, want: "proof.effect"},
		{name: "different payload argument", from: helper, to: "s.tpl.ExecuteTemplate(w, name, nil)", renderExpr: "s.tpl.ExecuteTemplate(w, name, nil)", want: "proof.effect"},
		{name: "reassigned payload", from: "if err := ", to: "data = nil\n\tif err := ", want: "proof.effect"},
		{name: "writer committed through auxiliary method", from: "return \"value\"", to: "w.WriteHeader(http.StatusOK)\n\treturn \"value\"", want: "proof.effect"},
		{name: "nonterminal error use", from: "http.NotFound(w, r)\n\t\treturn", to: "http.NotFound(w, r)", want: "proof.effect"},
		{name: "statement after render", from: site, to: site + "\n\tlog.Print(data)", want: "proof.effect"},
		{name: "wrong method receiver binding", from: site, to: "if r != nil {\n\t\ts := &Server{}\n\t\t" + site + "\n\t\treturn\n\t}", want: "proof.effect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixture
			if tc.from != "" {
				code = strings.Replace(fixture, tc.from, tc.to, 1)
			}
			if tc.variant == "split" {
				code = strings.Replace(code, "\t\"html/template\"\n", "", 1)
				start, end := strings.Index(code, "type Server"), strings.Index(code, "var other")
				code = code[:start] + code[end:]
			}
			source, at := nameCurrentProofFixture(t, code)
			switch tc.variant {
			case "split":
				write(t, filepath.Join(source.root, "server.go"), `package sample
import html "html/template"
type Server struct { tpl *html.Template; routes []string }
`)
				source.names["server.go"] = true
			case "alternate":
				write(t, filepath.Join(source.root, "render_windows.go"), `package sample
import "net/http"
func (s *Server) render(w http.ResponseWriter, name string, data any) {}
`)
				source.names["render_windows.go"] = true
			}
			renderExpr := tc.renderExpr
			if renderExpr == "" {
				renderExpr = helper
			}
			actual := tc.actual
			if actual == "" {
				actual = "express.html"
			}
			siteWriter := tc.siteWriter
			if siteWriter == "" {
				siteWriter = "w"
			}
			siteExpression := strings.Replace(site, "(w,", "("+siteWriter+",", 1)
			cite := ReviewFact{Location: at(siteExpression), Quote: siteExpression, Value: "express", Text: "Рендерит страницу экспресс-курса."}
			assertTargetCheck(t, checkNameEntry(Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{
					Expected: []string{"express", "Page"}, Actual: actual, ActualAt: cite.Location,
					Proof: &NameObjectProof{Expression: renderExpr, Effect: &NameSystemWrite{Kind: "http_html"}, Words: []NameProofWord{
						{Word: "express", Role: "context", Fact: cite}, {Word: "Page", Role: "context", Fact: cite},
					}},
				},
				WriteEvidence: &WriteEvidence{
					Word: new("Page"), Target: "w", Value: "data", WriteAt: at(renderExpr),
					Calls: []NameWriteCall{{At: cite.Location, Declaration: at("func (s *Server) render"), Bindings: []NameCallBinding{
						{"w", siteWriter}, {"name", `"express.html"`}, {"data", "data"},
					}}},
				},
			}, at("func (s *Server) expressPage"), identifierWords("expressPage"), source), tc.want)
		})
	}
}

func TestNameHTTPRedirectResponse(t *testing.T) {
	const uri = `"/express/" + id + "?" + next.Encode()`
	for _, tc := range []struct {
		name, before, args, evidenceURI, status, wrap, packageDecl, want string
	}{
		{name: "redirect with dynamic URI and early error"},
		{name: "different URI in proof", evidenceURI: `"/other"`, want: "proof.effect"},
		{name: "different status in proof", status: "http.StatusFound", want: "proof.effect"},
		{name: "nonredirect status", args: "w, r, " + uri + ", http.StatusOK", status: "http.StatusOK", want: "proof.effect"},
		{name: "different writer", args: "other, r, " + uri + ", http.StatusSeeOther", want: "proof.effect"},
		{name: "different request", args: "w, another, " + uri + ", http.StatusSeeOther", want: "proof.effect"},
		{name: "writer reassigned", before: "w = other", want: "proof.effect"},
		{name: "request reassigned", before: "r = another", want: "proof.effect"},
		{name: "already wrote the status", before: "w.WriteHeader(http.StatusOK)", want: "proof.effect"},
		{name: "unreachable redirect", before: "if true { return }", want: "proof.effect"},
		{name: "range exits before redirect", before: "for range 1 { return }", want: "proof.effect"},
		{name: "constant skips redirect", before: "const never = false", wrap: "if never { %s; return }", want: "proof.effect"},
		{name: "early redirect on another path", before: `if r.URL.Path == "/" { http.Redirect(w, r, "/entry", http.StatusSeeOther); return }`},
		{name: "implicit exit from a switch case", wrap: `switch { case r.URL.Path == "": http.NotFound(w, r); default: %s }`},
		{name: "matched case makes default unreachable", wrap: `switch { default: %s; case true: http.NotFound(w, r) }`, want: "proof.effect"},
		{name: "tagged switch case makes default unreachable", wrap: `switch "a" { case "b", "a": http.NotFound(w, r); default: %s }`, want: "proof.effect"},
		{name: "tagged switch with converted case", wrap: `switch 200 { case 200.0: return; default: %s }`, want: "proof.effect"},
		{name: "opposite comparisons make default unreachable", wrap: `switch { case r.URL.Path == "": return; case r.URL.Path != "": return; default: %s }`, want: "proof.effect"},
		{name: "constant in another file makes selected case unreachable", packageDecl: "const never = false", wrap: `switch {case never: %s; default: return }`, want: "proof.effect"},
		{name: "fallthrough enters claimed branch", wrap: `switch { case r.URL.Path == "": http.NotFound(w, r); fallthrough; default: %s }`, want: "proof.effect"},
		{name: "another response after switch", wrap: `switch { case r.URL.Path == "": return; default: %s }; http.NotFound(w, r)`, want: "proof.effect"},
		{name: "rounded typed constant blocks redirect", before: "const limit float32 = 16777217; if limit == 16777216 { return }", want: "proof.effect"},
		{name: "both branches return before the selected redirect", before: `if r.URL.Path == "/" { return } else { return }`, want: "proof.effect"},
		{name: "deferred cookie uses the writer", before: `defer http.SetCookie(w, &http.Cookie{Name: "test"})`, want: "proof.effect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := tc.args
			if args == "" {
				args = "w, r, " + uri + ", http.StatusSeeOther"
			}
			status := tc.status
			if status == "" {
				status = "http.StatusSeeOther"
			}
			evidenceURI := tc.evidenceURI
			if evidenceURI == "" {
				evidenceURI = uri
			}
			call := "http.Redirect(" + args + ")"
			statement := call
			if tc.wrap != "" {
				statement = fmt.Sprintf(tc.wrap, call)
			}
			source, at := nameCurrentProofFixture(t, `package sample
import ("net/http"; "net/url")
var other http.ResponseWriter
var another *http.Request
func expressAnswer(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "" {
		http.NotFound(w, r)
		return
	}
	`+tc.before+`
	id := r.PathValue("role")
	next := url.Values{"answers": {"1"}}
	`+statement+`
}
`)
			if tc.packageDecl != "" {
				write(t, filepath.Join(source.root, "guards.go"), "package sample\n"+tc.packageDecl+"\n")
				source.names["guards.go"] = true
			}
			e := namingWire(t, `{"check":"writes","result":"checked","object_comparison":{
				"expected":["express","Answer"],"actual":"Location","actual_at":`+strconvQuote("@"+call)+`,
				"proof":{"expression":`+strconvQuote(call)+`,"effect":{"kind":"http_redirect","status":`+strconvQuote(status)+`},
				"words":[{"word":"express","role":"context","fact":{"location":`+strconvQuote("@"+call)+`,"quote":`+strconvQuote(call)+`,"value":"express","text":"Путь экспресс-курса."}},
				{"word":"Answer","role":"context","fact":{"location":`+strconvQuote("@"+call)+`,"quote":`+strconvQuote(call)+`,"value":"next","text":"Ответ передаётся в URL."}}]}},
				"write_evidence":{"word":"Answer","target":"w","value":`+strconvQuote(evidenceURI)+`,"write_at":`+strconvQuote("@"+call)+`}}`, at)
			assertTargetCheck(t, checkNameEntry(e, at("func expressAnswer"), identifierWords("expressAnswer"), source), tc.want)
		})
	}
}

func TestNameHTTPResponseTemplates(t *testing.T) {
	for _, kind := range []string{"http_html", "http_redirect"} {
		t.Run(kind, func(t *testing.T) {
			templates, err := EvidenceTemplates("", "STYLE-001", "writes", "sample.go:1#expressPage", "checked", kind)
			if err != nil {
				t.Fatal(err)
			}
			if p := templates[0].ObjectComparison.Proof; p == nil || p.Effect == nil || p.Effect.Kind != kind || p.Expression == "" {
				t.Fatalf("нет заполненной формы %s: %+v", kind, p)
			}
		})
	}
}

func TestNameHTTPResponseChain(t *testing.T) {
	const first = "s.renderAccount(w, r, data, http.StatusOK)"
	const second = `s.render(w, "account.html", data)`
	const execute = "s.tpl.ExecuteTemplate(out, name, payload)"
	const fixture = `package sample
import (
	"html/template"
	"log"
	"net/http"
)
type Server struct { tpl *template.Template }
var other http.ResponseWriter
var another *http.Request
func (s *Server) accountPage(w http.ResponseWriter, r *http.Request, data map[string]any, err error) {
	if r.URL.Path == "" {
		http.Redirect(w, r, "/register", http.StatusSeeOther)
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	` + first + `
}
func (s *Server) renderAccount(w http.ResponseWriter, r *http.Request, data map[string]any, status int) {
	data["csrf"] = s.cookie(w, r)
	if status != http.StatusOK {
		w.WriteHeader(status)
	}
	` + second + `
}
func (s *Server) render(out http.ResponseWriter, name string, payload any) {
	out.Header().Set("Cache-Control", "no-store")
	if err := ` + execute + `; err != nil {
		log.Print(err)
	}
}
func (s *Server) cookie(w http.ResponseWriter, r *http.Request) string {
	if r.URL.Path == "" { return "" }
	http.SetCookie(w, &http.Cookie{Name: "csrf", Value: "token"})
	return "token"
}
func (s *Server) fail(w http.ResponseWriter, err error) {
	log.Print(err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}
`
	for _, tc := range []struct {
		name, from, to, request, status, want string
	}{
		{name: "terminal redirect and fail, headers and cookies"},
		{name: "request substituted at wrapper", from: first, to: "s.renderAccount(w, another, data, http.StatusOK)", request: "another", want: "proof.effect"},
		{name: "request alias obscures wrapper signature", from: "func (s *Server) renderAccount(w http.ResponseWriter, r *http.Request", to: "type Request = http.Request\nfunc (s *Server) renderAccount(w http.ResponseWriter, r *Request", want: "proof.effect"},
		{name: "request substituted at cookie", from: "s.cookie(w, r)", to: "s.cookie(w, another)", want: "proof.effect"},
		{name: "template substituted", from: second, to: `s.render(w, "wrong.html", data)`, want: "proof.effect"},
		{name: "writer substituted by fail", from: "http.Error(w,", to: "http.Error(other,", want: "proof.effect"},
		{name: "writer substituted at fail", from: "s.fail(w, err)", to: "s.fail(other, err)", want: "proof.effect"},
		{name: "status substituted at fail", from: "http.StatusInternalServerError", to: "http.StatusOK", want: "proof.effect"},
		{name: "another error code at fail", from: "http.StatusInternalServerError", to: "http.StatusBadGateway", want: "proof.effect"},
		{name: "payload reassigned by wrapper", from: second, to: "data = nil\n\t" + second, want: "proof.effect"},
		{name: "non-OK header before template", from: first, to: "s.renderAccount(w, r, data, http.StatusCreated)", status: "http.StatusCreated", want: "proof.effect"},
		{name: "mutated status before condition", from: "if status !=", to: "status = http.StatusCreated\n\tif status !=", want: "proof.effect"},
		{name: "body written by cookie helper", from: "return \"token\"", to: "w.Write([]byte(\"extra\"))\n\treturn \"token\"", want: "proof.effect"},
		{name: "error falls through to template", from: "s.fail(w, err)\n\t\treturn", to: "s.fail(w, err)", want: "proof.effect"},
		{name: "wrong argument in proof", request: "another", want: "write_evidence.calls"},
		{name: "no template on branch", from: second, to: "if r.URL.Path == \"/\" { " + second + " }", want: "proof.effect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixture
			if tc.from != "" {
				code = strings.Replace(code, tc.from, tc.to, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			request, status := tc.request, tc.status
			if request == "" {
				request = "r"
			}
			if status == "" {
				status = "http.StatusOK"
			}
			quote := second
			if tc.name == "template substituted" {
				quote = tc.to
			}
			actualAt := at(quote)
			fact := ReviewFact{Location: actualAt, Quote: quote, Value: "w", Text: "Показывает страницу аккаунта."}
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{
					Expected: []string{"account", "Page"}, Actual: "account.html", ActualAt: actualAt,
					Proof: &NameObjectProof{Expression: execute, Effect: &NameSystemWrite{Kind: "http_html"}, Words: []NameProofWord{
						{Word: "account", Role: "context", Fact: fact}, {Word: "Page", Role: "context", Fact: fact},
					}},
				},
				WriteEvidence: &WriteEvidence{
					Word: new("Page"), Target: "out", Value: "payload", WriteAt: at(execute),
					Calls: []NameWriteCall{
						{At: at("s.renderAccount(w,"), Declaration: at("func (s *Server) renderAccount"), Bindings: []NameCallBinding{
							{"w", "w"}, {"r", request}, {"data", "data"}, {"status", status},
						}},
						{At: actualAt, Declaration: at("func (s *Server) render("), Bindings: []NameCallBinding{
							{"out", "w"}, {"name", `"account.html"`}, {"payload", "data"},
						}},
					},
				},
			}
			if tc.name == "template substituted" {
				e.WriteEvidence.Calls[1].Bindings[1].Argument = `"wrong.html"`
			}
			assertTargetCheck(t, checkNameEntry(e, at("func (s *Server) accountPage"), identifierWords("accountPage"), source), tc.want)
		})
	}
}
