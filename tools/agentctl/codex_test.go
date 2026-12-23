package main

import (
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
