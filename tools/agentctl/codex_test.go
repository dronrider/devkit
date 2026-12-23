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
