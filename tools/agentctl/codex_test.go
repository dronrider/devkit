package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/continuation"
)

func TestCodexQuestionWithoutReceipt(t *testing.T) {
	var session codexSession
	res := continuation.Response{
		Outcome: "question", ReasonCode: "human_acceptance",
		Reason: "Задача ждёт приёмки человеком.", Resume: "Ответить в исходном чате.",
	}
	out, changed := codexQuestion(&session, res, "")
	if !changed || out.Decision != "" || !strings.Contains(out.Message, res.Reason) || session.Question != "" {
		t.Fatalf("question=%+v session=%+v", out, session)
	}
	if out, changed := codexQuestion(&session, res, ""); changed || out.Message != "" {
		t.Fatal("question shown twice")
	}
}

func TestCodexQuestionKeepsPublicationText(t *testing.T) {
	var session codexSession
	const question = "Опубликовать origin/main?\nСостав: aaaa -> bbbb\n- XR-005"
	res := continuation.Response{
		Outcome: "question", ReasonCode: "open_question",
		Question: &continuation.Question{Kind: "push", ID: "q1", Text: question},
	}
	out, changed := codexQuestion(&session, res, "Опубликовать origin/main?")
	if !changed || out.Message != question || session.Question != "q1" {
		t.Fatalf("question=%+v session=%+v", out, session)
	}
}

func TestCodexPublicationReplyRequiresDisplayedCode(t *testing.T) {
	session := codexSession{Question: "q1", Shown: "q1"}
	question := continuation.Response{Outcome: "question",
		Question: &continuation.Question{Kind: "publication", ID: "q1", Text: "Опубликовать первый состав?"}}
	if deliver, repeat := codexReplyDisposition(session, question, "да"); deliver || !repeat {
		t.Fatal("legacy publication notice accepted an unaddressed answer")
	}
	out, changed := codexQuestion(&session, question, "")
	code := session.PublicationCode
	if !changed || code == "" || !strings.Contains(out.Message, code) {
		t.Fatalf("code absent from question: %+v", out)
	}
	if deliver, repeat := codexReplyDisposition(session, question, "да"); deliver || !repeat {
		t.Fatal("an unaddressed answer after a lost Stop output was accepted or failed to request a repeat")
	}
	session.Shown = ""
	if retry, changed := codexQuestion(&session, question, ""); !changed || retry.Message != out.Message {
		t.Fatalf("lost question was not redisplayed with its original code: %+v", retry)
	}
	question.Question.ID = "q2"
	question.Question.Text = "Опубликовать второй состав?"
	if deliver, repeat := codexReplyDisposition(session, question, "да "+code); deliver || repeat {
		t.Fatal("Q1 code approved Q2 before display")
	}
	second, changed := codexQuestion(&session, question, "")
	if !changed || session.PublicationCode == code || !strings.Contains(second.Message, session.PublicationCode) {
		t.Fatalf("new question reused the old code: %+v", second)
	}
	if deliver, repeat := codexReplyDisposition(session, question, "да "+code); deliver || !repeat {
		t.Fatal("Q2 accepted the wrong code or failed to request a repeat")
	}
	if deliver, repeat := codexReplyDisposition(session, question, "да "+session.PublicationCode); !deliver || repeat {
		t.Fatal("Q2 rejected its own code or requested a repeat")
	}
	question.Question.Kind = "question"
	if deliver, repeat := codexReplyDisposition(session, question, "обычный ответ"); !deliver || repeat {
		t.Fatal("ordinary question stopped accepting conversation text")
	}
}

func TestCodexLateTrust(t *testing.T) {
	home := fakeKit(t)
	writeProfile(t, home, "codex", echoProfile+`
[continuation]
adapter = "codex"
modes = ["standalone"]
`)
	writeMachine(t, home, `enabled = ["codex"]`)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	planBoard(t, root, "XR-001 | Проба | task | P2 | 39 (25+8+1+0+4) | M | -")
	planGitRepo(t, root)
	const id = "aaaaaaaa-1111-2222-3333-444444444444"
	t.Setenv("CODEX_THREAD_ID", id)
	t.Setenv("DEVKIT_TASK_HEAD_SESSION", "")
	path, err := codexSessionPath(root, id)
	if err != nil {
		t.Fatal(err)
	}
	input := codexInput{Cwd: root, Session: id, Turn: "first", Event: "UserPromptSubmit"}
	hook := func() {
		t.Helper()
		if out, err := codexHook(input); err != nil || out != (codexOutput{}) {
			t.Fatalf("hook %+v: %v", out, err)
		}
	}
	for _, event := range []string{"Stop", "Interrupt", "UserPromptSubmit"} {
		input.Event = event
		if event == "UserPromptSubmit" {
			input.Turn = ""
		}
		hook()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected session for %s: %v", event, err)
		}
	}
	for _, key := range []string{"DEVKIT_RUN_DEPTH", "DEVKIT_TASK_HEAD_SESSION"} {
		t.Setenv(key, "nested")
		input.Turn = "first"
		hook()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("nested session %s: %v", key, err)
		}
		t.Setenv(key, "")
	}
	input.Turn = "first"
	hook()
	session, err := readCodexSession(path)
	if err != nil || session.Turn != "first" || session.Task != "" || session.Binding != nil {
		t.Fatalf("late prompt %+v: %v", session, err)
	}
	session.Client = os.Getpid()
	if err := session.save(path); err != nil {
		t.Fatal(err)
	}
	input.Turn = "foreign"
	hook()
	if _, err := cmdCodex(root, []string{"bind", "XR-001"}, nil); err == nil {
		t.Fatal("wrong client bound")
	}
	if result, err := readCodexSession(path); err != nil || result.Turn != "first" {
		t.Fatalf("foreign prompt replaced turn %+v %v", result, err)
	}
	session.Client = 0
	input.Turn = session.Turn
	session.Question, session.Shown, session.PublicationCode = "q", "q", "code"
	session.Binding = &continuation.Binding{ProjectID: "project", RunID: "run"}
	session.Task = "XR-001"
	if err := session.save(path); err != nil {
		t.Fatal(err)
	}
	input.Prompt = "да code"
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	hook()
	replayed, err := os.Stat(path)
	if err != nil || !os.SameFile(before, replayed) {
		t.Fatalf("replayed prompt rewrote session: %v", err)
	}

	after, err := readCodexSession(path)
	if err != nil || after.Shown != "q" || after.PublicationCode != "code" || after.Question != "q" || after.Binding == nil || *after.Binding != *session.Binding {
		t.Fatalf("replay %+v: %v", after, err)
	}
	input.Event = "SessionStart"
	hook()
	session, err = readCodexSession(path)
	if err != nil || session.Question != "q" || session.Binding == nil {
		t.Fatalf("replayed start %+v: %v", session, err)
	}
	input.Event = "UserPromptSubmit"
	writeMachine(t, home, `enabled = []`)
	input.Session = "bbbbbbbb-1111-2222-3333-444444444444"
	hook()
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), input.Session+".json")); !os.IsNotExist(err) {
		t.Fatalf("disabled: %v", err)
	}
}

func TestCodexMissingTurnFailsClosed(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	planBoard(t, root)
	planGitRepo(t, root)
	const id = "aaaaaaaa-1111-2222-3333-444444444444"
	t.Setenv("CODEX_THREAD_ID", id)
	t.Setenv("DEVKIT_RUN_DEPTH", "")
	t.Setenv("DEVKIT_TASK_HEAD_SESSION", "")
	path, err := codexSessionPath(root, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range []codexSession{{}, {Client: os.Getpid()}} {
		if session.Client != 0 {
			if err := session.save(path); err != nil {
				t.Fatal(err)
			}
		}
		if msg, err := cmdCodex(root, []string{"bind", "XR-001"}, nil); err == nil || msg != "" || !strings.Contains(err.Error(), "agentctl codex bind XR-001") {
			t.Fatalf("bind without trusted turn: %s %v", msg, err)
		}
	}
}
