package plannext

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/taskhead"
)

func TestCodexReviewAcceptsCurrentAudit(t *testing.T) {
	if testing.Short() {
		t.Skip("интеграционный тест с рабочим деревом Git")
	}
	root, tree := fixture(t, `
[independent]
title = "ревью"
by = "субагент"
confirm = "auto"
agent = "review-high"
trace = "review"
`, true)
	profile := t.TempDir()
	t.Setenv("CODEX_HOME", profile)

	const expected = "updated\n"
	put(t, tree, "src.txt", expected)
	g(t, tree, "commit", "-qam", "Обновить проверяемое значение")
	head, err := git(tree, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(tree, "src.txt")); err != nil || string(data) != expected {
		t.Fatalf("проверяемое значение %q: %v", data, err)
	}

	t.Setenv("CODEX_THREAD_ID", parentChat)
	if _, err := CodexWork(root, sampleID, "independent", "dispatch", "", ""); err != nil {
		t.Fatal(err)
	}
	s, err := load(root, sampleID)
	if err != nil {
		t.Fatal(err)
	}
	a := s.facts.Assignments["independent"]

	put(t, tree, "docs/tasks/"+sampleID+".md", "# Карточка\n\n## Ревью\n\n"+
		"Уровень 1 до "+head+": проверка значения\n\n"+
		"- Вердикт: без замечаний до "+head+".\n")
	writeCodexFixtureJournal(t, profile, parentChat, separateChat, a.Work, fixtureTurnStarted)
	t.Setenv("CODEX_THREAD_ID", separateChat)

	const note = "Значение сверено на текущей редакции"
	if _, err := CodexWork(root, sampleID, "independent", "report", "passed", note); err == nil ||
		!strings.Contains(err.Error(), "отчёт ревью не читается") {
		t.Fatalf("при отсутствии аудита ожидался отказ, получено %v", err)
	}

	createCodexReviewFixtureAudit(t, tree)
	answer, err := CodexWork(root, sampleID, "independent", "report", "passed", note)
	if err != nil {
		t.Fatal(err)
	}
	writeCodexFixtureJournal(t, profile, parentChat, separateChat, a.Work, fixtureTurnStarted,
		fmt.Sprintf(`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"review-turn","last_agent_message":%q}}`, answer))
	t.Setenv("CODEX_THREAD_ID", parentChat)
	if _, err := CodexWork(root, sampleID, "independent", "collect", "", ""); err != nil {
		t.Fatal(err)
	}
	want(t, root, Done, "")
}

func createCodexReviewFixtureAudit(t *testing.T, tree string) {
	t.Helper()
	standards := t.TempDir()
	t.Setenv("DEVKIT_HOME", standards)
	put(t, standards, taskhead.TaskRunRel, "# Локальный тестовый комплект\n")
	put(t, standards, "RULES.architecture.md", "- **ARCH-901.** Значение хранится в одном файле.\n")
	put(t, standards, "RULES.style.md", "- **STYLE-901.** Значение занимает одну строку.\n")
	put(t, standards, "RULES.md", "## Тесты обязательны\n\n- **TEST-901.** Тест сверяет точное значение.\n")

	path, err := reviewaudit.Path(tree, sampleID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reviewaudit.Create(tree, path, sampleID, "main", false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var report reviewaudit.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	report.Architecture = reviewaudit.Architecture{
		Goal:          "Сохранить обновлённое значение",
		Decision:      "Одна запись в src.txt",
		Boundaries:    "Значение принадлежит рабочему дереву задачи",
		Alternative:   "Хранить значение вместе с журналом ревью",
		Justification: "Отдельный исходник сохраняет значение при изменении журнала",
		Result:        "checked",
		Evidence:      []string{"src.txt:1 содержит обновлённое значение"},
	}
	observations := map[string]string{
		"common-architecture:ARCH-901": "Изменение значения находится в src.txt.",
		"common-style:STYLE-901":       "Файл содержит одну строку updated с завершающим переводом строки.",
		"common-tests:TEST-901":        "Тест сравнивает весь прочитанный файл со строкой updated и переводом строки.",
	}
	if len(report.Rules) != len(observations) {
		t.Fatalf("число тестовых правил = %d, ожидается %d", len(report.Rules), len(observations))
	}
	for i := range report.Rules {
		rule := &report.Rules[i]
		observation, ok := observations[rule.ID]
		if !ok {
			t.Fatalf("неизвестное тестовое правило %s", rule.ID)
		}
		rule.Applicability, rule.Result, rule.Reason = "applicable", "checked", observation
		rule.Evidence = []reviewaudit.Evidence{{
			Object: "Значение", Location: "src.txt:1", Observation: observation, Result: "checked",
		}}
	}
	data, err = json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := reviewaudit.Validate(tree, path, sampleID); err != nil {
		t.Fatalf("полный тестовый аудит не принят: %v", err)
	}
}
