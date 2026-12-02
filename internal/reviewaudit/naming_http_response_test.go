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
		name, before, args, evidenceURI, status, wrap, want string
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
