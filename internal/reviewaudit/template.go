package reviewaudit

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// EvidenceTemplates returns examples that use the same types as the audit reader.
// Empty fields are slots for evidence, not completed checks.
func EvidenceTemplates(dir, id, check, object, result, kind string) ([]Evidence, error) {
	if !strings.Contains(id, ":") {
		switch {
		case strings.HasPrefix(id, "ARCH-"):
			id = "common-architecture:" + id
		case strings.HasPrefix(id, "STYLE-"):
			id = "common-style:" + id
		case strings.HasPrefix(id, "TEST-"):
			id = "common-tests:" + id
		}
	}
	checks := objectChecks(id)
	if len(checks) == 0 {
		if _, known := reviewFactRoles[id]; !known && !tracksObjects(id) {
			return nil, fmt.Errorf("для %s нет шаблона доказательств", id)
		}
		checks = []string{""}
	}
	if check != "" {
		if !slices.Contains(checks, check) {
			return nil, fmt.Errorf("у %s нет подпроверки %s", id, check)
		}
		checks = []string{check}
	}
	if !slices.Contains([]string{"checked", "violated", "pending", "not_applicable"}, result) {
		return nil, fmt.Errorf("укажите checked, violated, pending или not_applicable")
	}
	var templates []Evidence
	for _, name := range checks {
		entry := Evidence{Object: object, Check: name, Result: result}
		entryKind := kind
		if id == configOptionRule && check == "" && entryKind == "" {
			entryKind = "list"
		}
		if result == "violated" || result == "pending" {
			entry.Heading = "### "
		}
		if result != "not_applicable" && requiresReviewFacts(id, name) {
			if err := fillFactTemplate(id, &entry, entryKind); err != nil {
				return nil, err
			}
		}
		if id == namingRule && name == "writes" && entryKind == "git_tag" && (result == "checked" || result == "violated") {
			entry = gitTagEvidenceTemplate(entry)
		} else {
			fillEvidenceTemplate(id, &entry, entryKind)
		}
		if id == namingRule && entry.ObjectComparison != nil {
			fillNameExpectationTemplate(&entry)
		}
		if id == commentRule && object != "" && result != "not_applicable" {
			if err := fillCommentTemplate(dir, &entry); err != nil {
				return nil, err
			}
		}
		templates = append(templates, entry)
	}
	return templates, nil
}

func gitTagEvidenceTemplate(entry Evidence) Evidence {
	const at = "файл:строка вызова gitrun.Run"
	word := ""
	return Evidence{
		Object: entry.Object, Check: entry.Check, Result: entry.Result, Heading: entry.Heading,
		ObjectComparison: &NameObjectComparison{
			Expected: []string{}, NoExpectationReason: "основание пустого expected, если применимо",
			Actual: "tag", ActualAt: at,
			Proof: &NameObjectProof{
				Expression: `gitrun.Run(root, []string{"push", "--force-with-lease=" + ref + ":", "--", remote, commit + ":" + ref}, limit)`,
				Effect:     &NameSystemWrite{Kind: "git_tag", Remote: "remote"},
				Words:      []NameProofWord{{Word: "слово из expected", Role: "object", Fact: ReviewFact{Value: "выражение из цитаты"}}},
			},
		},
		WriteEvidence: &WriteEvidence{Word: &word, Target: "ref", Value: "commit", WriteAt: at},
	}
}

func fillNameExpectationTemplate(entry *Evidence) {
	symbol := nameObjectSymbol(entry.Object)
	if symbol == "" {
		entry.ObjectComparison.Expected = []string{"полный состав слов по symbol; укажите --object с #именем"}
		return
	}
	expected := expectedNameWords(identifierWords(symbol))
	entry.ObjectComparison.Expected = append([]string{}, expected...)
	if len(expected) == 0 {
		return
	}
	entry.ObjectComparison.NoExpectationReason = ""
	word := expected[len(expected)-1]
	if entry.ResultEvidence != nil {
		entry.ResultEvidence.Word = &word
	}
	if entry.WriteEvidence != nil {
		entry.WriteEvidence.Word = &word
	}
	if proof := entry.ObjectComparison.Proof; proof != nil {
		proof.Words = nil
		for _, word := range expected {
			proof.Words = append(proof.Words, NameProofWord{Word: word, Role: "object", Fact: ReviewFact{Value: "выражение из цитаты"}})
		}
	}
}

func fillCommentTemplate(dir string, entry *Evidence) error {
	root, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer files.Close()
	source := &evidenceSource{root: root, files: files, cache: make(map[string][]string)}
	block, err := readCommentBlock(source, entry.Object, make(map[string]goCommentEvidence))
	if err != nil {
		return err
	}
	entry.CommentQuote = block.fragments[0]
	claims := make([]ReviewFact, len(block.fragments))
	for i, fragment := range block.fragments {
		claims[i].Quote = fragment
		claims[i].Verdict = "вывод"
		claims[i].Value = "фрагмент строки реализации"
		if commentNamedSource.MatchString(fragment) {
			claims[i].Case = "конкретный вход"
			claims[i].Via = "файл:строка чтения источника"
		}
	}
	entry.Facts["claim"] = claims
	return nil
}

func fillFactTemplate(id string, entry *Evidence, kind string) error {
	switch {
	case id == configOptionRule && entry.Check == "behavior":
		entry.Kind = "list"
	case id == testStrengthRule && entry.Check == "overlap":
		entry.Kind = "pair"
	case id == commentRule && entry.Result == "violated":
		entry.Kind = "contradiction"
	case id == configOptionRule && entry.Check == "basis" && kind == "derived":
		entry.Kind = "derived"
	}
	if entry.Kind != "" && kind != "" {
		entry.Kind = kind
	}
	roles, err := reviewEntryRoles(id, *entry)
	if err != nil {
		return err
	}
	if entry.Result == "pending" {
		roles = []string{"question"}
		if id == failureRule {
			roles = append(roles, "origin")
		}
		if id == commentRule {
			roles = append(roles, "claim")
		}
	}
	if id == configOptionRule && entry.Check == "basis" && entry.Kind == "derived" && entry.Result == "checked" {
		roles = append(slices.Clone(roles), "necessity")
	}
	if len(roles) == 0 {
		return nil
	}
	entry.Facts = make(map[string][]ReviewFact, len(roles))
	for _, role := range roles {
		fact := ReviewFact{}
		switch role {
		case "filter", "argument", "first", "second", "use":
			fact.Related = "файл:строка"
		}
		switch role {
		case "contract", "statement", "repeat", "assertion", "first", "second", "schema", "claim",
			"implementation", "classification", "classification_definition", "derive", "necessity":
			fact.Quote = "точная цитата"
		case "step":
			failure := false
			fact.Failure = &failure
		}
		switch role {
		case "schema", "input", "output", "contract", "question":
			if id == contractRule {
				fact.Case = "проверяемый вход"
				if role == "schema" || role == "output" {
					fact.Forms = []string{"форма результата"}
				}
			}
		case "claim":
			fact.Verdict = entry.Result
		case "first_level", "second_level", "search", "placement", "derive", "omitted", "incompatible", "boundary", "return_value", "return_error":
			fact.Value = "значение"
		case "use", "classification":
			fact.Value, fact.Verdict = "значение", "вывод"
		case "cause", "message", "dependency":
			fact.Verdict = "вывод"
		}
		entry.Facts[role] = []ReviewFact{fact}
	}
	return nil
}

func fillEvidenceTemplate(id string, entry *Evidence, kind string) {
	if id == readRule && entry.Result != "pending" {
		entry.ReadScenario = &ReadScenario{CallAt: entry.Object, Consumers: []string{}}
		if entry.Check == "with_consumer" || entry.Result == "not_applicable" {
			entry.ReadScenario.Consumers = []string{""}
		}
	}
	if entry.Result == "not_applicable" {
		return
	}
	if id == commentRule {
		entry.CommentQuote = "точная цитата"
	}
	if id == moduleRule {
		entry.Symbol = "точное_имя"
	}
	if entry.Result == "pending" && id != queryRule {
		if id == configOptionRule && entry.Check == "basis" && kind == "list" {
			entry.ListDecision = "undecided"
		}
		if id == namingRule {
			entry.Kind = "flow"
			if kind == "contract" || kind == "missing_file" {
				entry.Kind = kind
			}
			if kind == "missing_file" {
				entry.MissingFile = &MissingFileEvidence{Revision: "head"}
			}
			entry.Facts = map[string][]ReviewFact{"question": {{}}}
			if entry.Kind == "flow" {
				entry.Facts["question"][0].Value = "идентификатор последнего перехода"
			}
		}
		return
	}
	switch id {
	case configOptionRule:
		if entry.Check == "basis" && kind == "list" {
			entry.ListDecision = "explicit"
		}
	case dataBoundaryRule:
		switch entry.Check {
		case "parameters":
			change := entry.Result == "violated" || kind == "collection" || kind == "scalar"
			entry.BindingChange = &change
			if change {
				entry.Kind = "collection"
				if kind == "scalar" {
					entry.Kind = kind
				}
				entry.Facts["filter"][0].Parameter = "имя_параметра"
			}
			if entry.Result == "violated" {
				entry.Facts["filter"][0].Quote = "'значение'"
				entry.Facts["filter"][0].SQLLiteral = &SQLFilterLiteral{
					Source: "constant", SourceQuote: "объявление константы",
				}
			}
		case "proposed_binding":
			entry.SQLProposal = &SQLBindingProposal{
				SQL: "... {{1:parameter}} ...", Style: "positional",
				Arguments: []SQLBindingArgument{{Parameter: "parameter", Value: "значение"}},
				Expected:  []SQLBindingResult{{}},
			}
			if entry.Result == "checked" {
				entry.SQLProposal.ProbeFile = "binding-probe.json"
			}
			if kind == "collection" {
				entry.SQLProposal.SQL = "... {{1:status}} ... IN ({{2:id}}, {{3:id}})"
				entry.SQLProposal.Arguments = []SQLBindingArgument{
					{Parameter: "status", Value: "значение"},
					{Parameter: "id", IDs: []string{"A"}},
					{Parameter: "id", IDs: []string{"B"}},
				}
				entry.SQLProposal.Expected = []SQLBindingResult{{ID: "A"}, {ID: "B"}}
			}
		}
	case namingRule:
		word := ""
		switch entry.Check {
		case "meaning":
			entry.Symbol = "точное_имя"
			entry.WordChecks = []WordCheck{{Result: "checked"}}
		case "result":
			entry.ResultEvidence = &ResultEvidence{Word: &word}
			switch kind {
			case "implementation":
				entry.ResultEvidence.Implementation = "файл:строка объявления реализации"
			case "source":
				entry.Kind = "source"
				entry.ResultEvidence.Implementation = "файл:строка одноимённой реализации на Go"
				entry.ResultEvidence.Facts = []ReviewFact{{Location: "файл:строка исходного объявления"}}
				entry.ResultEvidence.Flow = &NameResultFlow{UseExpression: "выражение использования"}
			case "use":
				entry.ResultEvidence.Flow = &NameResultFlow{UseExpression: "точное выражение использования"}
			case "boolean":
				entry.ResultEvidence.Flow = &NameResultFlow{UseExpression: "полное условие, которое использует результат"}
			case "assignment", "field_read":
				entry.ResultEvidence.Flow = &NameResultFlow{UseKind: kind}
			case "facts":
				entry.ResultEvidence.Facts = []ReviewFact{{}}
			case "forward":
				entry.ResultEvidence.Flow = &NameResultFlow{Forward: []NameResultHop{{}}}
			case "projection":
				entry.ResultEvidence.Flow = &NameResultFlow{Projection: &NameProjection{}}
			}
		case "writes":
			entry.WriteEvidence = &WriteEvidence{Word: &word}
			switch kind {
			case "channel":
				entry.WriteEvidence.Channel = &NameChannelWrite{}
				entry.WriteEvidence.Calls = []NameWriteCall{{}}
			case "atomic_json", "durable_json":
				entry.WriteEvidence.File = &NameFileWrite{Role: "content", TemporaryAt: "файл:строка создания временного файла", EncodeAt: "файл:строка кодирования"}
				if kind == "durable_json" {
					entry.WriteEvidence.File.PayloadAt = "файл:строка объявления исходного параметра"
					entry.WriteEvidence.File.EncodeAt = "файл:строка json.Marshal"
				}
			case "joined_removals":
				entry.WriteEvidence.File = &NameFileWrite{Role: "destination", Removals: []NameFileRemoval{{}, {}}}
			}
			if kind == "callback" {
				entry.WriteEvidence.Callback = &NameCallbackWrite{}
			}
			if isNamePythonStateWriteKind(kind) {
				entry.WriteEvidence.Python = &NamePythonWrite{Kind: kind}
			}
			if kind == "directory_set" || kind == "destination" || kind == "content" {
				entry.WriteEvidence.File = &NameFileWrite{Role: kind}
				if kind == "directory_set" {
					entry.WriteEvidence.File.Directories = []string{"имя каталога из списка"}
					entry.WriteEvidence.File.Observer = &NameDirectoryObserver{}
				}
				if kind == "content" {
					entry.WriteEvidence.File.PayloadAt = "файл:строка сериализации"
					entry.WriteEvidence.File.EncodeAt = "файл:строка кодирования"
				}
			}
		}
		if entry.Check != "meaning" {
			entry.ObjectComparison = &NameObjectComparison{Expected: []string{}, NoExpectationReason: "основание пустого expected, если применимо"}
			if (entry.Check == "result" && slices.Contains([]string{"proof", "use", "guard", "implementation", "source", "boolean", "runtime"}, kind)) ||
				(entry.Check == "writes" && (entry.WriteEvidence.Python != nil || slices.Contains([]string{"reference", "assignment", "api", "cli", "sql", "setting", "effect", "git_fast_forward", "git_bare_init", "atomic_bool", "unix_socket_write", "json_stream", "signal_group", "process_stdin", "http_html", "http_redirect", "http_sse", "stdin_jsonl", "destination", "content", "directory_set", "atomic_json", "durable_json", "joined_removals", "field", "map_lookup", "map_payload", "map_delete", "map_cleanup", "field_test", "map_delete_test", "callback", "runtime"}, kind))) {
				entry.ObjectComparison.Proof = &NameObjectProof{Words: []NameProofWord{{Word: "слово из expected", Role: "object", Fact: ReviewFact{Value: "выражение из цитаты"}}}}
				p := entry.ObjectComparison.Proof
				switch kind {
				case "durable_json":
					p.Expression = "полный вызов json.Marshal"
				case "boolean":
					p.Type = "bool"
				case "guard":
					p.Guards = []NameCodeUse{{}}
					p.Type = "объявленный тип результата"
				case "proof", "use", "implementation", "source":
					entry.ObjectComparison.Proof.Type = "объявленный тип результата"
				case "atomic_bool":
					p.Expression = "полный вызов Store"
					p.Effect = &NameSystemWrite{Kind: kind, Use: &NameCodeUse{}}
				case "unix_socket_write":
					p.Expression = "conn.Write(body)"
					p.Effect = &NameSystemWrite{Kind: kind, OpenAt: "файл:строка DialContext", Path: "socket", Use: &NameCodeUse{}}
				case "json_stream":
					p.Expression = "json.NewEncoder(stream).Encode(value)"
					p.Effect = &NameSystemWrite{Kind: kind}
				case "git_fast_forward":
					p.Expression = `git(root, "merge", "--ff-only", revision)`
					p.Effect = &NameSystemWrite{Kind: kind, FastForward: &NameFastForward{Root: "root", BeforeRef: `"HEAD"`}}
					entry.ObjectComparison.Actual = "HEAD"
					entry.WriteEvidence.Target = "HEAD"
				case "git_bare_init":
					p.Expression = `exec.Command("/usr/bin/git", "init", "-q", "--bare", "--template=", "--", path)`
					p.Effect = &NameSystemWrite{Kind: kind, OpenAt: "файл:строка CombinedOutput", Path: "path",
						Use: &NameCodeUse{Expression: `os.ReadFile(filepath.Join(path, "HEAD"))`}}
					entry.ObjectComparison.Actual = "path"
					entry.WriteEvidence.Target = "path"
					entry.WriteEvidence.Value = `"--bare"`
				case "signal_group":
					p.Expression = "syscall.Kill(-group, syscall.SIGKILL)"
					p.Effect = &NameSystemWrite{Kind: kind, Group: &NameSignalGroup{Calls: []string{"файл:строка вызова замыкания"}}}
				case "process_stdin":
					p.Expression = "cmd.Run()"
					p.Effect = &NameSystemWrite{Kind: kind, OpenAt: "файл:строка CommandContext", Path: "исполнимая команда", StdinAt: "файл:строка присваивания Stdin"}
				case "effect":
					p.Expression = "полный вызов системной операции"
					p.Effect = &NameSystemWrite{Kind: "unsetenv или signal"}
				case "http_html":
					p.Expression = "s.tpl.ExecuteTemplate(w, name, data)"
					p.Effect = &NameSystemWrite{Kind: kind}
					entry.ObjectComparison.Actual = "express.html"
					entry.ObjectComparison.ActualAt = "файл:строка вызова render"
					entry.WriteEvidence.Target = "w"
					entry.WriteEvidence.Value = "data"
					entry.WriteEvidence.WriteAt = "файл:строка вызова ExecuteTemplate"
					entry.WriteEvidence.Calls = []NameWriteCall{{
						At: entry.ObjectComparison.ActualAt, Declaration: "файл:строка объявления render",
						Bindings: []NameCallBinding{{"w", "w"}, {"name", `"express.html"`}, {"data", "data"}},
					}}
				case "http_redirect":
					p.Expression = `http.Redirect(w, r, "/express", http.StatusSeeOther)`
					p.Effect = &NameSystemWrite{Kind: kind, Status: "http.StatusSeeOther"}
					entry.ObjectComparison.Actual = "Location"
					entry.ObjectComparison.ActualAt = "файл:строка вызова http.Redirect"
					entry.WriteEvidence.Target = "w"
					entry.WriteEvidence.Value = `"/express"`
					entry.WriteEvidence.WriteAt = entry.ObjectComparison.ActualAt
				case "http_sse":
					p.Expression = `fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)`
					p.Effect = &NameSystemWrite{Kind: kind, Stream: &NameEventStream{
						Events: []string{"имена событий по порядку"}, PayloadPath: []string{"путь к финалу"},
						InputFields: []NameEventStreamField{{Field: "Text", JSON: "text"}},
						Handler: &NameEventStreamHandler{
							Declaration: "файл:строка объявления теста", RegisterAt: "файл:строка вызова httptest.NewServer",
							CallAt: "файл:строка вызова отправителя из обработчика", Input: "reply", InputValue: "<-request.answer",
						},
					}}
					entry.ObjectComparison.Actual = "w"
					entry.ObjectComparison.ActualAt = "файл:строка записи кадра"
					entry.WriteEvidence.Target = "w"
					entry.WriteEvidence.Value = "data"
					entry.WriteEvidence.WriteAt = entry.ObjectComparison.ActualAt
				case "stdin_jsonl":
					p.Expression = `p.in.Write(append(body, '\n'))`
					p.Effect = &NameSystemWrite{Kind: kind, Stdin: &NameProcessInput{
						Receiver: "client.process", Method: "request/start",
						Params: "payload", MethodKey: "method", ParamsKey: "params",
						Peer: &NameProcessInputPeer{
							Test: "файл:строка объявления теста", CallAt: "файл:строка запуска запроса", CommandAt: "файл:строка exec.Command",
							StdinAt: "файл:строка StdinPipe", StdoutAt: "файл:строка StdoutPipe", StartAt: "файл:строка Start",
							ReadAt: "файл:строка запуска чтения stdout", HistoryAt: "файл:строка чтения истории",
							HistoryCheckAt: "файл:строка сравнения финала из истории", ModeAt: "файл:строка записи режима",
							Reader: "файл:строка объявления чтения stdout", Receipt: "файл:строка объявления проверки квитанции",
							Reply:   &Evidence{Check: "writes", Result: "checked", WriteEvidence: &WriteEvidence{Channel: &NameChannelWrite{}}},
							KeepKey: "keepOpen", FinalKey: "final", StatusKey: "status", TextKey: "text", ControlMode: "имя контрольного режима",
						},
					}}
					entry.ObjectComparison.Actual = "in"
					entry.ObjectComparison.ActualAt = "файл:строка записи в stdin"
					entry.WriteEvidence.Target = "p.in"
					entry.WriteEvidence.Value = `append(body, '\n')`
					entry.WriteEvidence.WriteAt = entry.ObjectComparison.ActualAt
					entry.WriteEvidence.Calls = []NameWriteCall{{Bindings: []NameCallBinding{{"method", `"request/start"`}, {"params", "payload"}}}}
				case "setting":
					p.Setting = &NameSettingWrite{}
				case "sql":
					p.SQL = &NameSQLWrite{Arguments: []string{}}
				case "reference":
					p.Reference = &NameReferenceWrite{}
				case "assignment":
					p.Assignment = &NameAssignmentWrite{Writes: []NameAssignmentSite{{}}}
				case "field", "map_lookup", "map_payload", "map_delete", "map_cleanup", "field_test", "map_delete_test":
					state := &NameStateWrite{Kind: kind, GuardAt: "файл:строка условия записи", Calls: []NameStateCall{{}}}
					if kind == "map_delete_test" {
						state.GuardAt = ""
					}
					if kind == "map_lookup" || kind == "map_delete" || kind == "map_cleanup" {
						state.ReadCallAt = "файл:строка вызова чтения"
					}
					if kind == "map_payload" {
						state.Calls = append(state.Calls, NameStateCall{})
						state.Method = "метод протокола"
						state.Output = &NameCodeUse{}
					}
					if kind == "map_delete" {
						state.OriginAt = "файл:строка получения объекта"
						state.Registration = &NameCodeUse{}
					}
					p.Assignment = &NameAssignmentWrite{Writes: []NameAssignmentSite{{}}, State: state}
				case "api":
					p.API = &NameAPIWrite{}
				case "runtime":
					p.Runtime = &NameRuntimeProof{}
				case "cli":
					p.CLI = &NameCLIWrite{
						Command:       []string{"буквальное слово подкоманды"},
						SuccessCodeAt: "файл:строка объявления, если код задан константой",
						CountAt:       "файл:строка проверки, если имя обещает один артефакт",
						Count:         "полный вызов проверки одного артефакта",
						ContentChecks: []NameCodeUse{{}},
					}
				}
			}
			if entry.Check == "result" && entry.Result == "checked" && kind == "flow" {
				entry.ObjectComparison.EquivalentFlow = &NameResultFlow{}
			}
		}
	case queryRule:
		switch entry.Check {
		case "calls":
			one := 1
			entry.QueryCalls = &QueryCalls{One: &one, Paths: []QueryPath{{Steps: []QueryStep{{}}}}}
			if entry.Result == "pending" {
				entry.Facts = map[string][]ReviewFact{"question": {{}}}
			} else if kind == "loop" {
				two := 2
				entry.QueryCalls.Two, entry.QueryCalls.Repeat = &two, &one
				entry.QueryCalls.Probe = &QueryProbe{File: "driver-calls.json"}
			}
		case "inputs":
			entry.QueryInputs = &QueryInputs{Locations: []string{}, Entries: []QueryEntryReview{{Result: "inspected"}}}
			if entry.Result == "pending" {
				entry.QueryInputs.Gap = &QueryInputGap{Kind: "contract"}
				if kind == "missing_file" {
					entry.QueryInputs.Gap.Kind = kind
					entry.MissingFile = &MissingFileEvidence{Revision: "head"}
				}
			} else {
				entry.QueryInputs.One = []string{""}
				entry.QueryInputs.Two = []string{"", ""}
				entry.QueryInputs.Repeat = []string{""}
				if kind == "two_limit" {
					entry.QueryInputs.Two = nil
					entry.QueryInputs.TwoLimits = []QueryInputLimit{{}}
				} else {
					entry.QueryInputs.TwoScenario = &QueryTwoScenario{
						Parameters: map[string]string{"parameter": "value"}, IDs: []string{"A", "B"},
					}
				}
			}
		case "batch":
			if entry.Result == "checked" {
				entry.QueryJustification = "основание поштучного чтения, если оно есть"
			}
		}
	}
}
