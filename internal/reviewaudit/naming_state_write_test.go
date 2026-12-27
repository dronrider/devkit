package reviewaudit

import (
	"strings"
	"testing"
)

func stateWriteEvidence(write, actual, field, target, value string, use NameCodeUse, state *NameStateWrite) Evidence {
	return Evidence{
		Check: "writes", Result: "checked",
		ObjectComparison: &NameObjectComparison{
			Actual: actual, ActualAt: field, Proof: &NameObjectProof{
				Expression: target, Assignment: &NameAssignmentWrite{
					Writes: []NameAssignmentSite{{At: write, Target: target, Value: value}},
					Use:    use, State: state,
				},
			},
		},
		WriteEvidence: &WriteEvidence{WriteAt: write, Target: target, Value: value},
	}
}

func runStateWrite(t *testing.T, fixture string, mutations map[string][2]string, check func(*queryGoSource, func(string) string) error) {
	t.Helper()
	for label, mutation := range mutations {
		t.Run(label, func(t *testing.T) {
			code := fixture
			if mutation[0] != "" {
				if !strings.Contains(code, mutation[0]) {
					t.Fatalf("нет фрагмента %q", mutation[0])
				}
				code = strings.Replace(code, mutation[0], mutation[1], 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			err := check(newQueryGoSource(source), at)
			if mutation[0] == "" && err != nil || mutation[0] != "" && err == nil {
				t.Fatalf("проверка: %v", err)
			}
		})
	}
}

func TestNameStateWriteFollowsSamePointer(t *testing.T) {
	runStateWrite(t, `package sample
type client struct {
 banner *int
}
func (c *client) open() {
 if c.banner != nil { return }
 banner := new(int)
 c.banner = banner
}
func show(c, other *client) *int {
 c.open()
 return c.banner
}
`, map[string][2]string{
		"accepted":             {},
		"always-skipped-write": {"c.banner != nil", "c.banner == c.banner"},
		"panic-before-return":  {"c.banner = banner", "c.banner = banner\n panic(\"broken\")"},
		"different-pointer":    {"c.open()", "other.open()"},
		"rebound-pointer":      {"return c.banner", "c = other\n return c.banner"},
		"unreachable-write":    {"c.banner = banner", "if false {\n c.banner = banner\n }"},
	}, func(g *queryGoSource, at func(string) string) error {
		entry, _ := g.declaration(at("func (c *client) open"))
		caller := at("func show")
		e := stateWriteEvidence(at("c.banner ="), "banner", at("banner *int"), "c.banner", "banner",
			NameCodeUse{caller, at("return c.banner"), "c.banner"},
			&NameStateWrite{Kind: "field", GuardAt: at("if c.banner"), Calls: []NameStateCall{{caller, at(".open()")}}})
		return g.checkNameWriteProof(e, entry)
	})
}

func TestNameStateWriteBindsMapReceiverAndKey(t *testing.T) {
	runStateWrite(t, `package sample
type client struct{}
type registry struct {
 entries map[string]*client
}
func (s *registry) register(key string) *client {
 if s.entries[key] != nil { return nil }
 c := &client{}
 s.entries[key] = c
 return c
}
func (s *registry) lookup(key string) *client {
 c := s.entries[key]
 return c
}
func inspect(s, other *registry, key, different string) *client {
 s.register(key)
 return s.lookup(key)
}
`, map[string][2]string{
		"accepted":                                 {},
		"stale-read-before-registration":           {"s.register(key)\n return s.lookup(key)", "old := s.lookup(key)\n s.register(key)\n return old"},
		"discarded-lookup-value":                   {"c := s.entries[key]\n return c", "c := s.entries[key]\n _ = c\n return &client{}"},
		"registry-write-overwritten-through-alias": {"s.entries[key] = c\n return c", "s.entries[key] = c\n alias := s.entries\n alias[key] = &client{}\n return c"},
		"different-receiver":                       {"return s.lookup(key)", "return other.lookup(key)"},
		"different-key":                            {"return s.lookup(key)", "return s.lookup(different)"},
		"replaced-map":                             {"return s.lookup(key)", "s.entries = other.entries\n return s.lookup(key)"},
		"rebound-key":                              {"return s.lookup(key)", "key = different\n return s.lookup(key)"},
		"wrong-return":                             {"s.entries[key] = c\n return c", "s.entries[key] = c\n return &client{}"},
		"replace-after-write":                      {"s.entries[key] = c\n return c", "s.entries[key] = c\n s.entries[key] = &client{}\n return c"},
	}, func(g *queryGoSource, at func(string) string) error {
		entry, _ := g.declaration(at("func (s *registry) register"))
		consumer := at("func (s *registry) lookup")
		caller := at("func inspect")
		e := stateWriteEvidence(at("s.entries[key] = c"), "entries", at("entries map"), "s.entries[key]", "c",
			NameCodeUse{consumer, at("c := s.entries[key]"), "s.entries[key]"},
			&NameStateWrite{Kind: "map_lookup", GuardAt: at("if s.entries"), Calls: []NameStateCall{{caller, at("s.register(key)")}}, ReadCallAt: at(".lookup(")})
		return g.checkNameWriteProof(e, entry)
	})
}

func TestNameStateWriteFollowsNestedMapIntoJSON(t *testing.T) {
	runStateWrite(t, "package sample\n"+`import "encoding/json"
type wire struct{}
func (*wire) Write(p []byte) (int, error) { return len(p), nil }
func add(enabled bool, params map[string]any) {
 if !enabled { return }
 details, _ := params["details"].(map[string]any)
 if details == nil {
  details = map[string]any{}
  params["details"] = details
 }
 details["notice"] = 42
 params["schema"] = map[string]any{"type": "object", "values": []string{"wait"}, "strict": true}
}
func settings() map[string]any {
 params := map[string]any{}
 add(true, params)
 label, _ := params["label"].(string)
 params["tag"] = label
 return params
}
func start(p *wire) {
 p.deliver("start", settings())
}
func (p *wire) deliver(method string, params any) {
 body, err := json.Marshal(struct {
  Method string `+"`json:\"method\"`"+`
  Params any `+"`json:\"params\"`"+`
 }{method, params})
 if err != nil { return }
 p.Write(body)
}
`, map[string][2]string{
		"accepted":                {},
		"caller-disables-write":   {"add(true, params)", "add(false, params)"},
		"success-skips-transport": {"if err != nil", "if err == nil"},
		"different-map":           {`params["details"] = details`, `params["elsewhere"] = details`},
		"discarded-map":           {"return params", "return map[string]any{}"},
		"potential-aliased-map": {`label, _ := params["label"].(string)`, `label, _ := params["label"].(map[string]any)
 label["notice"] = nil`},
		"overwrites outer key":          {`params["schema"] =`, `params["details"] =`},
		"overwrites inner key on alias": {`params["schema"] =`, `params["notice"] =`},
		"computed sibling":              {`"strict": true`, `"strict": func() bool { return true }()`},
		"parenthesized nested entry": {"return params", `((params)["details"]) = nil
 return params`},
		"overwritten-nested-entry": {"return params", `params["details"] = nil
 return params`},
		"wrong-stream-bytes": {"p.Write(body)", "body[0] = 0\n p.Write(body)"},
	}, func(g *queryGoSource, at func(string) string) error {
		entry, _ := g.declaration(at("func add"))
		consumer := at("func (p *wire) deliver")
		e := stateWriteEvidence(at(`details["notice"]`), "details", at(`details["notice"]`), `details["notice"]`, "42",
			NameCodeUse{consumer, at("body, err := json.Marshal"), "json.Marshal(struct { Method string `json:\"method\"`; Params any `json:\"params\"` }{method, params})"},
			&NameStateWrite{Kind: "map_payload", GuardAt: at("if !enabled"), Method: "start",
				Calls:  []NameStateCall{{at("func settings"), at(", params)\n label")}, {at("func start"), at("p.deliver(")}},
				Output: &NameCodeUse{consumer, at("p.Write(body)"), "p.Write(body)"},
			})
		return g.checkNameWriteProof(e, entry)
	})
}

func TestNameStateDeleteChecksOriginalLookup(t *testing.T) {
	runStateWrite(t, `package sample
type client struct {
 id string
}
type registry struct {
 entries map[string]*client
}
func (s *registry) register(id string) *client {
 client := &client{id: id}
 s.entries[id] = client
 return client
}
func (s *registry) retire(c *client) {
 if s.entries[c.id] == c {
  delete(s.entries, c.id)
 }
}
func (s *registry) lookup(id string) *client {
 c := s.entries[id]
 return c
}
func (s *registry) recover(c *client) {
 s.retire(c)
}
func run(s, other *registry, id, different string) *client {
 old := s.lookup(id)
 s.recover(old)
 return s.lookup(id)
}
`, map[string][2]string{
		"accepted":                   {},
		"unreachable-registration":   {"s.entries[id] = client", "if false {\n  s.entries[id] = client\n }"},
		"contradictory-delete-guard": {"if s.entries[c.id] == c", "if s.entries[c.id] == c && c.id != c.id"},
		"different-client":           {"s.recover(old)", "s.recover(&client{})"},
		"different-receiver":         {"s.recover(old)", "other.recover(old)"},
		"different-key":              {"return s.lookup(id)", "return s.lookup(different)"},
		"wrong-register-key":         {"&client{id: id}", `&client{id: "foreign"}`},
		"extra-setter": {"s.retire(c)", `s.entries["foreign"] = c
 s.retire(c)`},
	}, func(g *queryGoSource, at func(string) string) error {
		entry, _ := g.declaration(at("func (s *registry) retire"))
		caller := at("func run")
		e := stateWriteEvidence(at("delete(s.entries"), "entries", at("entries map"), "s.entries", "c.id",
			NameCodeUse{at("func (s *registry) lookup"), at("c := s.entries[id]"), "s.entries[id]"},
			&NameStateWrite{Kind: "map_delete", GuardAt: at("if s.entries[c.id]"), OriginAt: at("old := s.lookup"),
				ReadCallAt: at("return s.lookup("), Calls: []NameStateCall{{caller, at(".recover(")}, {at("func (s *registry) recover"), at("s.retire(c)")}},
				Registration: &NameCodeUse{at("func (s *registry) register"), at("s.entries[id] = client"), "s.entries[id] = client"},
			})
		e.ObjectComparison.Proof.Expression = "delete(s.entries, c.id)"
		return g.checkNameWriteProof(e, entry)
	})
}

func TestNameStateCleanupConsumesRegisteredPointer(t *testing.T) {
	runStateWrite(t, `package sample
import "sync"
type client struct{}
type pausedGroup struct{}
func (pausedGroup) Go(func()) {}
type registry struct {
 workers sync.WaitGroup
 entries map[string]*client
}
func (s *registry) register(key string) *client {
 if s.entries[key] != nil { return nil }
 c := &client{}
 s.entries[key] = c
 s.workers.Go(func() {
  s.cleanup(key, c)
 })
 return c
}
func (s *registry) cleanup(key string, expected *client) {
 c := s.entries[key]
 if c != expected { return }
 delete(s.entries, key)
}
`, map[string][2]string{
		"accepted":                   {},
		"wrong-key":                  {"s.cleanup(key, c)", `s.cleanup("other", c)`},
		"wrong-client":               {"s.cleanup(key, c)", "s.cleanup(key, &client{})"},
		"abandoned-callback":         {"workers sync.WaitGroup", "workers pausedGroup"},
		"dispatched-before-write":    {"s.entries[key] = c\n s.workers.Go(func() {\n  s.cleanup(key, c)\n })", "s.workers.Go(func() {\n  s.cleanup(key, c)\n })\n s.entries[key] = c"},
		"skips-on-matching-value":    {"if c != expected", "if c == expected"},
		"deletes-in-either-scenario": {"if c != expected { return }", "_ = c"},
	}, func(g *queryGoSource, at func(string) string) error {
		registration := at("func (s *registry) register")
		entry, _ := g.declaration(registration)
		read := NameCodeUse{at("func (s *registry) cleanup"), at("c := s.entries[key]"), "s.entries[key]"}
		e := stateWriteEvidence(at("s.entries[key] = c"), "entries", at("entries map"), "s.entries[key]", "c", read,
			&NameStateWrite{Kind: "map_cleanup", GuardAt: at("if s.entries"), Calls: []NameStateCall{{registration, at("s.workers.Go(")}},
				ReadCallAt: at("s.cleanup(")})
		return g.checkNameWriteProof(e, entry)
	})
}

func TestNameStateWriteReadsFieldAfterPassingLocalAddress(t *testing.T) {
	const code = `package sample
type report struct {
 failures []string
 count int
}
var alias *report
var progress report
func apply(progress *report, failures []string) {
 progress.failures = failures
 progress.count = len(failures)
}
func inspect(failures []string) bool {
 progress := report{}
 other := report{}
 _ = other
 alias = &progress
 apply(&progress, failures)
 return len(progress.failures) == 0
}
`
	check := func(g *queryGoSource, at func(string) string, guard string) error {
		writer, _ := g.declaration(at("func apply"))
		caller := at("func inspect")
		e := stateWriteEvidence(at("progress.failures = failures"), "failures", at("failures []string"), "progress.failures", "failures",
			NameCodeUse{caller, at("len(progress.failures)"), "progress.failures"},
			&NameStateWrite{Kind: "field", GuardAt: guard, Calls: []NameStateCall{{caller, at("apply(&")}}})
		return g.checkNameWriteProof(e, writer)
	}
	runStateWrite(t, code, map[string][2]string{
		"accepted":                        {},
		"other-receiver":                  {"apply(&progress", "apply(&other"},
		"read-before-write":               {"apply(&progress, failures)\n return len(progress.failures) == 0", "prior := len(progress.failures)\n apply(&progress, failures)\n return prior == 0"},
		"conditional-write-without-guard": {"progress.failures = failures", "if len(failures) > 0 { progress.failures = failures }"},
		"early-return-without-guard":      {"progress.failures = failures", "if len(failures) > 0 { return }\n progress.failures = failures"},
		"aliased-field-replaced":          {"progress.count = len(failures)", "progress.count = len(failures)\n alias.failures = nil"},
		"address-of-global":               {"progress := report{}", "_ = progress"},
		"field-replaced-after-write":      {"progress.count = len(failures)", "progress.failures = nil"},
		"receiver-used-after-write":       {"progress.count = len(failures)", "progress = nil\n progress.count = len(failures)"},
		"shadowed-builtin-after-write":    {"progress.count = len(failures)", "len := func([]string) int { return 42 }\n progress.count = len(failures)"},
	}, func(g *queryGoSource, at func(string) string) error {
		return check(g, at, "")
	})

	t.Run("guarded-write-through-alias", func(t *testing.T) {
		guarded := strings.Replace(code, "progress.failures = failures", "if len(failures) == 0 { return }\n progress.failures = failures", 1)
		guarded = strings.Replace(guarded, "progress.count = len(failures)", "alias.failures = nil", 1)
		source, at := nameCurrentProofFixture(t, guarded)
		if err := check(newQueryGoSource(source), at, at("if len(failures)")); err == nil {
			t.Fatal("принята запись через адрес локальной переменной с неподтверждённой подменой поля")
		}
	})
}
