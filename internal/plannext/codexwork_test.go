package plannext

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/tasklink"
)

const parentChat = "11111111-2222-4333-8444-555555555555"
const separateChat = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

const editorStage = `
[copydesk]
title = "текст"
by = "субагент"
confirm = "auto"
agent = "proofread"
trace = "stage:вычитка"
`

func TestCodexWork(t *testing.T) {
	if testing.Short() {
		t.Skip("интеграция с локальным Git")
	}
	t.Run("worktree", func(t *testing.T) { checkCodexWork(t, false) })
	t.Run("linked", func(t *testing.T) { checkCodexWork(t, true) })
}

func checkCodexWork(t *testing.T, linked bool) {
	root, tree := fixture(t, editorStage, true)
	put(t, root, "README.md", "# Исходный текст\n")
	put(t, root, "OLD.md", "# Текст для переноса\n")
	g(t, root, "add", "README.md", "OLD.md")
	g(t, root, "commit", "-qm", "Исходные документы")
	g(t, tree, "merge", "--ff-only", "main")
	put(t, tree, "README.md", "# Временная редакция\n")
	g(t, tree, "commit", "-qam", "Промежуточная редакция")
	if linked {
		chat := filepath.Join(t.TempDir(), "chat")
		g(t, root, "clone", "--local", "--no-hardlinks", root, chat)
		link, err := tasklink.Prepare(chat, root, sampleID, parentChat)
		if err != nil {
			t.Fatal(err)
		}
		path, _ := plans.TaskPath(sampleID)
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		if err := tasklink.Expect(root, sampleID, link.Token, data); err != nil {
			t.Fatal(err)
		}
		if err := link.Activate(); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	run := func(thread, action string, success bool) string {
		t.Helper()
		t.Setenv("CODEX_THREAD_ID", thread)
		out, err := CodexWork(root, sampleID, "copydesk", action, "passed", "Проверена постановка")
		if (err == nil) != success {
			t.Fatalf("%s / %s: %q, ошибка %v", thread, action, out, err)
		}
		return out
	}
	d := want(t, root, Ready, "copydesk")
	run(parentChat, "dispatch", true)
	want(t, root, Waiting, "copydesk")
	run(parentChat, "dispatch", false)
	run(parentChat, "report", false)
	run(parentChat, "collect", false)
	if err := Record(root, sampleID, Result{StepKey: "copydesk", Progress: d.Progress, Outcome: "passed", Note: "сам"}); err == nil {
		t.Fatal("диспетчер засчитал свой отчёт")
	}
	s, err := load(root, sampleID)
	if err != nil {
		t.Fatal(err)
	}
	a := s.facts.Assignments["copydesk"]
	// Временный профиль проверяет разбор событий. Живой прогон идёт отдельно.
	log := func(parent, work, events string) {
		meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"source":{"subagent":{"thread_spawn":{"parent_thread_id":%q,"agent_path":"/root/%s"}}}}}`, separateChat, parent, work)
		start := `{"type":"event_msg","payload":{"type":"task_started","turn_id":"turn"}}`
		put(t, os.Getenv("CODEX_HOME"), filepath.Join("sessions/2026/12/01", "rollout-test-"+separateChat+".jsonl"), meta+"\n"+start+"\n"+events)
	}
	log(parentChat, "other", "")
	run(separateChat, "report", false)
	log(separateChat, a.Work, "")
	run(separateChat, "report", false)
	log(parentChat, a.Work, "")
	if err := os.MkdirAll(a.replyPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_THREAD_ID", parentChat)
	if _, err := CodexWork(root, sampleID, "copydesk", "collect", "", ""); err == nil ||
		!strings.Contains(err.Error(), "не удалось прочитать отчёт") {
		t.Fatalf("ожидалась ошибка чтения отчёта, получено %v", err)
	}
	if err := os.Remove(a.replyPath()); err != nil {
		t.Fatal(err)
	}
	history := stage.Path(stage.Home(), s.root, sampleID)
	put(t, filepath.Dir(history), filepath.Base(history), "этап = разработка | нарушена запись\n")
	t.Setenv("CODEX_THREAD_ID", separateChat)
	if _, err := CodexWork(root, sampleID, "copydesk", "report", "passed", "Проверена постановка"); err == nil ||
		!strings.Contains(err.Error(), "сверить состав участников разработки") {
		t.Fatalf("проверка приняла повреждённую историю: %v", err)
	}
	if err := os.Remove(history); err != nil {
		t.Fatal(err)
	}
	put(t, tree, "docs/tasks/"+sampleID+".md", "# Стенд\n\n## Чего хотим\n\nПравка редактора.\n")
	put(t, tree, "GUIDE.md", "# Вычитанный текст\n")
	put(t, tree, "README.md", "# Исходный текст\n")
	if err := os.Rename(filepath.Join(tree, "OLD.md"), filepath.Join(tree, "NEW.md")); err != nil {
		t.Fatal(err)
	}
	answer := run(separateChat, "report", true)
	run(separateChat, "collect", false)
	run(parentChat, "collect", false)
	want(t, root, Waiting, "copydesk")
	put(t, tree, "docs/tasks/drafts/XR-006.md", "новая версия после отчёта\n")
	log(parentChat, a.Work, fmt.Sprintf(`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn","last_agent_message":%q}}`, answer))
	run(parentChat, "collect", false)
	if err := os.Remove(filepath.Join(tree, "docs/tasks/drafts/XR-006.md")); err != nil {
		t.Fatal(err)
	}
	for _, tail := range []string{
		`{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"turn"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"old","last_agent_message":"старый"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn","last_agent_message":"другой"}}`,
	} {
		log(parentChat, a.Work, tail)
		run(parentChat, "collect", false)
	}
	log(parentChat, a.Work, fmt.Sprintf(`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn","last_agent_message":%q}}`, answer))
	run(parentChat, "collect", true)
	if _, err := os.Stat(a.replyPath()); !os.IsNotExist(err) {
		t.Fatalf("ответ остался после зачёта: %v", err)
	}
	run(parentChat, "collect", true)
	want(t, root, Done, "")
	g(t, tree, "add", "-A")
	g(t, tree, "commit", "-qm", "Записать вычитанный текст")
	want(t, root, Done, "")
	rec, err := stage.Load(stage.Path(stage.Home(), s.root, sampleID))
	if err != nil || len(rec.Stages) != 1 || rec.Stages[0].Session != separateChat {
		t.Fatalf("круг: %+v %v", rec, err)
	}
	put(t, tree, "docs/tasks/"+sampleID+".md", "# Стенд\n\n## Чего хотим\n\nДругая редакция.\n")
	want(t, root, Ready, "copydesk")
	run(parentChat, "dispatch", true)
	run(separateChat, "report", false)
	run(parentChat, "cancel", true)
	run(parentChat, "collect", false)
	want(t, root, Ready, "copydesk")
}

func TestCodexReviewNeedsAudit(t *testing.T) {
	if testing.Short() {
		t.Skip("интеграция с локальным Git")
	}
	root, _ := fixture(t, strings.NewReplacer("copydesk", "independent", "proofread", "review-*", "stage:вычитка", "review").Replace(editorStage), true)
	t.Setenv("CODEX_THREAD_ID", parentChat)
	if _, err := CodexWork(root, sampleID, "independent", "dispatch", "", ""); err != nil {
		t.Fatal(err)
	}
	want(t, root, Waiting, "independent")
	if _, err := CodexWork(root, sampleID, "independent", "report", "passed", "Вердикт автора"); err == nil {
		t.Fatal("автор подменил ревьювера")
	}
	s, err := load(root, sampleID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.validateReview(false); err == nil {
		t.Fatal("ревью без уровня и аудита прошло")
	}
}

func TestRecordFailedWorkAfterJournalTransfer(t *testing.T) {
	if testing.Short() {
		t.Skip("интеграция с локальным Git")
	}
	root, _ := fixture(t, editorStage, false)
	s, err := load(root, sampleID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Minute)
	a := &assignment{
		Work: "editor", Role: stage.Proof, Start: now, End: now.Add(time.Minute),
		workerReply: workerReply{Child: separateChat, Outcome: "failed", Note: "Нужны правки"},
	}
	if err := s.recordWork(a); err != nil {
		t.Fatal(err)
	}
	docPath := filepath.Join(root, "docs", "tasks", sampleID+".md")
	_, err = stage.FlushTo(stage.Home(), s.root, s.id, func(batch stage.Record) error {
		doc, err := os.ReadFile(docPath)
		if err != nil {
			return err
		}
		next := stage.InsertIntoSection(string(doc), "## Ход работы", stage.Lines(batch.Stages, now)...)
		return os.WriteFile(docPath, []byte(next), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordWork(a); err != nil {
		t.Fatal(err)
	}
	if completedStage(s, stage.Proof) {
		t.Fatal("замечание редактора засчитано как успешная вычитка")
	}
	if _, err := os.Stat(stage.Path(stage.Home(), s.root, s.id)); !os.IsNotExist(err) {
		t.Fatalf("повтор создал дубликат перенесённого неуспешного этапа: %v", err)
	}
}

func TestProofreadKeepsLegacyCompletion(t *testing.T) {
	if testing.Short() {
		t.Skip("интеграция с локальным Git")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	root, _ := fixture(t, editorStage, true)
	d := want(t, root, Ready, "copydesk")
	if d.Resume == nil || !strings.Contains(*d.Resume, "plan record") {
		t.Fatal(d.Text())
	}
	s, err := load(root, sampleID)
	if err != nil {
		t.Fatal(err)
	}
	if err := stage.Put(stage.Home(), s.root, sampleID, stage.Stage{
		Kind: stage.Proof, Session: "editor", Work: "legacy", Start: time.Unix(1, 0), End: time.Unix(2, 0),
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_THREAD_ID", parentChat)
	d = want(t, root, Ready, "copydesk")
	if d.Resume == nil || !strings.Contains(*d.Resume, "plan record") {
		t.Fatal(d.Text())
	}
	if err := Record(root, sampleID, Result{StepKey: "copydesk", Progress: d.Progress, Outcome: "passed", Note: "Редактор сверил текст"}); err != nil {
		t.Fatal(err)
	}
	want(t, root, Done, "")
}
