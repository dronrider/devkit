package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

func TestCLIIRC126InsertReturningID(t *testing.T) {
	root := setup(t)
	const (
		id          = "IRC-126"
		file        = "express.go"
		symbol      = "ExpressStart"
		declaration = file + ":5"
		object      = declaration + "#Store." + symbol
		writeAt     = file + ":17"
		statement   = "INSERT INTO express_attempts(user_id, route_id, questions) VALUES (?, ?, ?) RETURNING id"
		query       = "tx.QueryRow(`" + statement + "`, userID, routeID, string(raw))"
	)
	const source = `package store

const expressLatestSQL = "SELECT id FROM express_attempts WHERE user_id = ? AND route_id = ?"

func (s *Store) ExpressStart(userID int64, routeID string, previousID int64, raw []byte) (ExpressAttempt, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ExpressAttempt{}, err
	}
	defer tx.Rollback()

	latest, err := scanExpressAttempt(tx.QueryRow(expressLatestSQL, userID, routeID))
	if err == nil && latest.ID != previousID {
		return latest, nil
	}
	var attemptID int64
	err = ` + query + `.Scan(&attemptID)
	if err != nil {
		return ExpressAttempt{}, err
	}
	return ExpressAttempt{ID: attemptID, Questions: raw}, tx.Commit()
}
`
	put := func(path string, content []byte) {
		t.Helper()
		if err := os.WriteFile(path, content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	board, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	put(boardPath(root), []byte(strings.ReplaceAll(string(board), "XR-005", id)))
	if err = os.Rename(filepath.Join(root, "docs", "tasks", "XR-005.md"), filepath.Join(root, "docs", "tasks", id+".md")); err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(root, "store.go"), []byte(`package store

import "database/sql"

type Store struct { db *sql.DB }
type ExpressAttempt struct { ID int64; Questions []byte }

func scanExpressAttempt(row *sql.Row) (ExpressAttempt, error) {
	var a ExpressAttempt
	err := row.Scan(&a.ID)
	return a, err
}

func expressAttemptID(s *Store, userID int64, routeID string, previousID int64, raw []byte) (int64, error) {
	attempt, err := s.ExpressStart(userID, routeID, previousID, raw)
	return attempt.ID, err
}
`))
	gitSetup(t, root)
	reportPath := completeReviewAudit(t, root, id)
	artifact := os.Getenv("DEVKIT_TASKCTL_ARTIFACT")
	if artifact == "" {
		artifact = filepath.Join(t.TempDir(), "taskctl")
		if out, err := exec.Command("go", "build", "-o", artifact, ".").CombinedOutput(); err != nil {
			t.Fatalf("сборка taskctl: %s %v", out, err)
		}
	}
	cli := func(args ...string) (string, error) {
		t.Helper()
		args = append([]string{"-C", root, "review"}, args...)
		out, err := exec.Command(artifact, args...).CombinedOutput()
		return string(out), err
	}
	prepare := func(t *testing.T, code string) {
		t.Helper()
		put(filepath.Join(root, file), []byte(code))
		if out, err := cli("audit", id, "--refresh"); err != nil {
			t.Fatalf("audit: %s %v", out, err)
		}
		fillReviewAudit(t, reportPath)
		var report reviewaudit.Report
		body, err := os.ReadFile(reportPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body, &report); err != nil {
			t.Fatal(err)
		}
		for i := range report.Rules {
			rule := &report.Rules[i]
			if rule.ID == "common-style:STYLE-001" {
				rule.Applicability = "applicable"
				rule.Evidence = nil
				rule.Reason = "Добавляется Store.ExpressStart."
				rule.Objects = []string{object}
				rule.Files = []reviewaudit.FileReview{{Path: file, Objects: []string{object}}}
			}
		}
		put(reportPath, marshalRuntimeResult(t, report))
	}
	prepare(t, source)

	word := "Start"
	words := []string{"Express", word}
	quote := "err = " + query + ".Scan(&attemptID)"
	meaning := reviewaudit.Evidence{
		Object: object, Check: "meaning", Result: "checked", Symbol: symbol, Location: declaration,
		Observation: "Начинает попытку экспресс-курса.",
		WordChecks: []reviewaudit.WordCheck{
			{Word: "Express", Result: "checked", Meaning: "экспресс-курс", Fact: "Попытка пишется в express_attempts.", Location: writeAt},
			{Word: "Start", Result: "checked", Meaning: "начать", Fact: "Функция создаёт попытку при первом запуске.", Location: writeAt},
		},
	}
	writes := reviewaudit.Evidence{
		Object: object, Check: "writes", Result: "checked", Location: writeAt, Observation: "Начинает попытку экспресс-курса.",
		ObjectComparison: &reviewaudit.NameObjectComparison{
			Expected: words, Actual: "express_attempts", ActualAt: writeAt,
			Proof: &reviewaudit.NameObjectProof{
				Expression: query,
				SQL:        &reviewaudit.NameSQLWrite{Table: "express_attempts", Statement: statement, Arguments: []string{"userID", "routeID", "string(raw)"}},
			},
		},
		WriteEvidence: &reviewaudit.WriteEvidence{Word: &word, Target: "express_attempts", Value: query, WriteAt: writeAt},
	}
	for _, w := range words {
		writes.ObjectComparison.Proof.Words = append(writes.ObjectComparison.Proof.Words, reviewaudit.NameProofWord{
			Word: w, Role: "context", Fact: reviewaudit.ReviewFact{
				Location: writeAt, Quote: quote, Value: "express_attempts", Text: "Начинает попытку экспресс-курса.",
			},
		})
	}
	const returnAt = file + ":14"
	result := reviewaudit.Evidence{
		Object: object, Check: "result", Result: "checked", Location: returnAt,
		Observation: "При начале экспресс-курса возвращается найденная попытка, вызывающий читает её идентификатор.",
		ObjectComparison: &reviewaudit.NameObjectComparison{
			Expected: words, Actual: "latest", ActualAt: returnAt,
			Proof: &reviewaudit.NameObjectProof{
				Expression: "latest", Type: "ExpressAttempt",
				Words: []reviewaudit.NameProofWord{
					{Word: "Express", Role: "source", Fact: reviewaudit.ReviewFact{
						Location: file + ":12", Quote: "tx.QueryRow(expressLatestSQL, userID, routeID)",
						Value: "expressLatestSQL", Text: "Источник возвращаемой попытки экспресс-курса.",
					}},
					{Word: word, Role: "condition", Fact: reviewaudit.ReviewFact{
						Location: file + ":13", Quote: "latest.ID != previousID",
						Value: "latest.ID != previousID", Text: "При начале возвращается уже открытая попытка, если её ID отличается от предыдущего.",
					}},
				},
			},
		},
		ResultEvidence: &reviewaudit.ResultEvidence{
			Word: &word, Returned: "latest", ReturnAt: returnAt, Consumer: "attempt.ID", ConsumerAt: "store.go:16",
			Flow: &reviewaudit.NameResultFlow{
				Caller: "store.go:14", CallAt: "store.go:15", Value: "attempt", UseExpression: "attempt.ID",
			},
		},
	}
	input := filepath.Join(t.TempDir(), "evidence.json")
	record := func(t *testing.T, entries ...reviewaudit.Evidence) string {
		t.Helper()
		put(input, marshalRuntimeResult(t, entries))
		out, err := cli("audit-record", id, "--rule", "STYLE-001", "--object", object, "--input", input)
		if err != nil {
			t.Fatalf("audit-record: %s %v", out, err)
		}
		return out
	}
	summary := filepath.Join(t.TempDir(), "review.md")
	put(summary, []byte("# IRC-126\n\nЗапись попытки проверена.\n"))
	check := func(t *testing.T, expected string) {
		t.Helper()
		out, err := cli("audit-check", id, "--coverage", summary)
		if expected == "" && err == nil {
			t.Log(strings.TrimSpace(out))
			return
		}
		if expected != "" && err != nil && strings.Contains(out, expected) {
			t.Logf("Отклонено: %s", expected)
			return
		}
		t.Fatalf("audit-check, ожидалось %q: %s %v", expected, out, err)
	}
	if out := record(t, meaning, writes, result); !strings.Contains(out, "writes: checked") || !strings.Contains(out, "result: checked") {
		t.Fatalf("audit-record не подтвердил запись и возврат:\n%s", out)
	}
	check(t, "")
	proof := writes.ObjectComparison.Proof
	for _, tc := range []struct {
		name, want string
		change     func() func()
	}{
		{"таблица", "proof.sql.table", func() func() {
			proof.SQL.Table = "express_question_history"
			return func() { proof.SQL.Table = "express_attempts" }
		}},
		{"запрос", "proof.sql.statement", func() func() {
			proof.SQL.Statement = strings.Replace(statement, "RETURNING id", "RETURNING route_id", 1)
			return func() { proof.SQL.Statement = statement }
		}},
		{"аргумент", "proof.sql.arguments[1]", func() func() {
			proof.SQL.Arguments[1] = "previousID"
			return func() { proof.SQL.Arguments[1] = "routeID" }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restore := tc.change()
			defer restore()
			if out := record(t, writes); !strings.Contains(out, tc.want) || strings.Contains(out, "writes: checked") {
				t.Fatalf("audit-record должен отклонить подмену:\n%s", out)
			}
			check(t, tc.want)
		})
	}
	for _, tc := range []struct{ name, from, to, want string }{
		{"другой столбец RETURNING", "RETURNING id", "RETURNING user_id", "QueryRow требует один INSERT INTO"},
		{"обновление при конфликте", "RETURNING id", "ON CONFLICT(user_id) DO UPDATE SET questions = excluded.questions RETURNING id", "QueryRow требует один INSERT INTO"},
		{"несколько строк", "VALUES (?, ?, ?)", "VALUES (?, ?, ?), (?, ?, ?)", "QueryRow требует один INSERT INTO"},
		{"источник Scan", ".Scan(&attemptID)", ".Err()", "Scan должен читать ID из этого QueryRow"},
		{"назначение Scan", ".Scan(&attemptID)", ".Scan(&previousID)", "для Scan непосредственно перед запросом"},
		{"возвращаемый ID", "ID: attemptID", "ID: previousID", "возвращаемый ID должен быть получен из Scan"},
		{"ошибка Scan", "if err != nil {\n\t\treturn ExpressAttempt{}, err\n\t}\n\treturn ExpressAttempt{", "if err != nil {\n\t\treturn ExpressAttempt{}, nil\n\t}\n\treturn ExpressAttempt{", "при ошибке Scan верните"},
		{"ошибка Commit", "}, tx.Commit()", "}, nil", "верните ошибку Commit той же транзакции"},
		{"другой получатель Commit", "}, tx.Commit()", "}, s.db.Close()", "верните ошибку Commit той же транзакции"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(source, tc.from, tc.to, 1)
			if code == source {
				t.Fatalf("замена %q не найдена", tc.from)
			}
			prepare(t, code)
			proof.Expression = strings.Replace(query, tc.from, tc.to, 1)
			proof.SQL.Statement = strings.Replace(statement, tc.from, tc.to, 1)
			writes.WriteEvidence.Value = proof.Expression
			for i := range proof.Words {
				proof.Words[i].Fact.Quote = strings.Replace(quote, tc.from, tc.to, 1)
			}
			if out := record(t, meaning, writes, result); !strings.Contains(out, tc.want) || strings.Contains(out, "writes: checked") {
				t.Fatalf("audit-record должен отклонить подмену:\n%s", out)
			}
			check(t, tc.want)
		})
	}
}
