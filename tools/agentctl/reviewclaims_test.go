package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

func claimReviewFixture(t *testing.T) (reviewStore, reviewAssignment) {
	t.Helper()
	goal := reviewGoal{ID: "size", Question: "Как определяется размер выдачи?", RequireClaims: true,
		Read: []string{"code.go"}, Verification: []string{"Сверить границы"}, ReturnIf: []string{"Не найдено значение"},
		Checks: []reviewCheck{{Rule: "TEST-001"}}}
	dependent := goal
	dependent.ID = "consumer"
	dependent.Checks = []reviewCheck{{Rule: "ARCH-001"}}
	dependent.Depends = []string{"size"}
	s, _, _ := reviewWorkFixtureWithPlan(t, &reviewWorkPlan{Owner: "editor", Author: "author", Goals: []reviewGoal{goal, dependent}})
	return s, startReviewJob(t, s, "size", "helper", "")
}

func TestReviewClaimDeliveryAndDependency(t *testing.T) {
	s, job := claimReviewFixture(t)
	result := reviewResult(job, 0, "pass")
	result.Claims = []reviewClaim{
		{Statement: "Задано значение 1", When: "Настройки нет", Open: []reviewPremise{}},
		{Statement: "Верхняя граница равна 1", When: "Режим по умолчанию", Open: []reviewPremise{{Fact: "Потребитель применяет значение", Check: "Проследить передачу аргумента"}, {Fact: "Нет внешней подстановки", Check: "Проверить источники данных"}}},
	}
	reply := reviewReply{Attempt: job.Review.Attempt, Results: []reviewFinding{result}}
	data, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := s.reviewRoutes(job, string(data))
	if err != nil || !strings.Contains(routes, "open или оставь вопрос открытым (results[0].claims[1])") || !strings.Contains(routes, "контрпример (results[0].claims[0], results[0].claims[1])") {
		t.Fatalf("маршруты %s %v", routes, err)
	}
	replyReviewJob(t, s, job, reply)
	if _, err := s.accept(job, "editor", ""); err != nil {
		t.Fatal(err)
	}
	progress, err := s.resume("editor")
	if err != nil || len(progress.FollowUps) != 1 || len(progress.FollowUps[0].Items) != 2 {
		t.Fatalf("открытые условия %+v %v", progress, err)
	}
	var audit reviewaudit.Report
	if err := readReviewJSON(s.audit, &audit); err != nil {
		t.Fatal(err)
	}
	for i, item := range progress.FollowUps[0].Items {
		if !strings.Contains(item.Text, result.Claims[1].When) || !strings.Contains(item.Text, result.Claims[1].Statement) || !strings.Contains(item.Text, result.Claims[1].Open[i].Fact) || !strings.Contains(item.Text, result.Claims[1].Open[i].Check) || len(item.Evidence) != 1 {
			t.Fatalf("потеря предпосылки %+v", item)
		}
		if _, err := s.assign("consumer", "editor", "worker", ""); err == nil {
			t.Fatal("выдача до закрытия всех предпосылок")
		}
		reason := []string{"Потребитель использует константу", "Внешнего входа нет"}[i]
		if err := s.resolve(job, "editor", i+1, []string{"code.go:3"}, reason); err == nil {
			t.Fatal("условие закрыто без свидетельства общего аудита")
		}
		for j, rule := range audit.Rules {
			if rule.ID == "common-style:STYLE-001" {
				audit.Rules[j].Applicability = "applicable"
				audit.Rules[j].Evidence = append(rule.Evidence, reviewaudit.Evidence{
					Object: item.Text, Location: "code.go:3", Observation: reason, Result: "checked",
					FollowUps: []reviewaudit.FollowUpReference{{Attempt: job.Review.Attempt, Item: i + 1, Question: item.Text}},
				})
			}
		}
		if err := writeReviewJSON(s.audit, audit); err != nil {
			t.Fatal(err)
		}
		if err := s.resolve(job, "editor", i+1, []string{"code.go:3"}, reason); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.assign("consumer", "editor", "worker", ""); err != nil {
		t.Fatal(err)
	}
}

func TestReviewClaimIncompleteReply(t *testing.T) {
	s, job := claimReviewFixture(t)
	if !job.Review.RequireClaims {
		t.Fatal("признак потерян при выдаче")
	}
	for _, claims := range [][]reviewClaim{nil, {{Statement: "размер", When: "обычный режим"}}, {{Statement: "размер", Open: []reviewPremise{}}}, {{When: "обычный режим", Open: []reviewPremise{}}}, {{Statement: "размер", When: "обычный режим", Open: []reviewPremise{{Fact: " ", Check: "Проследить вход"}}}}} {
		result := reviewResult(job, 0, "pass")
		result.Claims = claims
		r := reviewReply{Attempt: job.Review.Attempt, Results: []reviewFinding{result}}
		if r.validate(s, job) == nil || !strings.Contains(r.claimRoutes(job), "восстанови") {
			t.Fatalf("неполный ответ %+v", claims)
		}
	}
	result := reviewResult(job, 0, "pass")
	result.Claims = []reviewClaim{{Statement: "значение задано", When: "без настройки", Open: []reviewPremise{}}}
	r := reviewReply{Attempt: job.Review.Attempt, Results: []reviewFinding{result}, Findings: []reviewObservation{{Finding: "Не проверена граница", Evidence: result.Evidence}}}
	if r.validate(s, job) == nil || !strings.Contains(r.claimRoutes(job), "findings[0]") {
		t.Fatal("попутное замечание без условий потеряно")
	}
}

func TestReviewClaimConflictingConditions(t *testing.T) {
	s, job := claimReviewFixture(t)
	for i, condition := range []string{"При любом входе", "Только без настройки"} {
		if i > 0 {
			job = startReviewJob(t, s, "size", "second", "проверка границы")
		}
		result := reviewResult(job, 0, "pass")
		result.Claims = []reviewClaim{{Statement: "Размер равен единице", When: condition, Open: []reviewPremise{}}}
		replyReviewJob(t, s, job, reviewReply{Results: []reviewFinding{result}})
		if _, err := s.accept(job, "editor", ""); err != nil {
			t.Fatal(err)
		}
	}
	state, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Conflicts[job.Review.Checks[0].Key()]) != 2 {
		t.Fatal("совпадение ссылок скрыло разные условия")
	}
}
