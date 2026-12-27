package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func relayStream(attempt string) string {
	return fmt.Sprintf(`{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","phase":"commentary","text":"срочный сигнал"}}
{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"лишний вывод"}}
{"type":"item.completed","item":{"type":"agent_message","phase":"final_answer","text":"{\"attempt\":\"%s\",\"assessment\":\"факт\",\"gaps\":[\"пробел\"]}"}}
{"type":"turn.completed"}`, attempt)
}

func TestReviewRelayDelivery(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	job := startReviewJob(t, s, "test", "worker", "")
	path := s.jobPath(job.Review.Attempt)
	input := relayStream(job.Review.Attempt)
	deliver := func() (string, error) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		old := os.Stdin
		os.Stdin = r
		defer func() { os.Stdin = old }()
		if _, err := w.WriteString(input); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return cmdReviewWork([]string{"relay", path, "--owner", "editor", "--include", "docs/tasks/T-001.md", "--include", "./docs/tasks/T-001.md"}, s.tree)
	}
	packet, err := deliver()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"1\t# Задача", "SHA-256", job.Review.Attempt, `"факт"`, `"пробел"`, `"code.go"`} {
		if strings.Count(packet, part) != 1 {
			t.Fatalf("нет единственного %q в %s", part, packet)
		}
	}
	if strings.Contains(packet, "срочный сигнал") || strings.Contains(packet, "лишний вывод") {
		t.Fatal(packet)
	}
	if _, err := deliver(); err == nil {
		t.Fatal("повторное событие снова запустило бы ведущего")
	}
	state, err := s.load()
	if err != nil || len(state.Accepted) != 0 || len(state.Active) != 1 {
		t.Fatalf("доставка изменила покрытие: %v %+v", err, state)
	}
}

func TestReviewRelayRejectsInvalidStream(t *testing.T) {
	stream := relayStream("current")
	for _, input := range []string{relayStream("obsolete"), stream + stream, strings.Split(stream, `{"type":"turn.completed"}`)[0], strings.Replace(stream, "turn.completed", "turn.failed", 1), "not json"} {
		if packet, err := awaitReviewReply(strings.NewReader(input), &bytes.Buffer{}, "current"); err == nil || packet != "" {
			t.Fatalf("принят поток %q", input)
		}
	}
	var urgent bytes.Buffer
	reply, err := awaitReviewReply(strings.NewReader(stream), &urgent, "current")
	if err != nil || urgent.String() != "срочный сигнал\n" || !strings.Contains(reply, "пробел") {
		t.Fatalf("%v %s %s", err, urgent.String(), reply)
	}
}

func TestReviewRelayColonSignal(t *testing.T) {
	input := strings.Replace(relayStream("current"), "срочный сигнал", "BLOCKER: авария", 1)
	var urgent bytes.Buffer
	packet, err := awaitReviewReply(strings.NewReader(input), &urgent, "current")
	if err != nil || urgent.String() != "BLOCKER: авария\n" || !strings.Contains(packet, "BLOCKER: авария") {
		t.Fatalf("%v %s %s", err, urgent.String(), packet)
	}
}

func TestReviewRelaySignalSurvivesIncompleteSummary(t *testing.T) {
	input := strings.Replace(relayStream("current"), "срочный сигнал", "BLOCKER условие", 1)
	var urgent bytes.Buffer
	packet, err := awaitReviewReply(strings.NewReader(input), &urgent, "current")
	if err != nil || urgent.String() != "BLOCKER условие\n" || !strings.Contains(packet, "BLOCKER условие") || !strings.Contains(packet, "пробел") {
		t.Fatalf("%v %s %s", err, urgent.String(), packet)
	}
}

func TestReviewRelayFreshness(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	path, err := s.assign("test", "editor", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := cmdReviewWork([]string{"prompt", path, "--include", "docs/tasks/T-001.md"}, s.tree)
	if err != nil || !strings.Contains(prompt, "3\t## DoD") {
		t.Fatalf("%v %s", err, prompt)
	}
	job := loadJob(t, s, path)
	deliver := func(owner string) error {
		_, err := s.relay(job, owner, nil, strings.NewReader(relayStream(job.Review.Attempt)), &bytes.Buffer{})
		return err
	}
	if deliver("other") == nil {
		t.Fatal("чужой ведущий")
	}
	writeFile(t, s.tree, "code.go", "package sample\nconst n = 2\n")
	reviewGit(t, s.tree, "commit", "-qam", "new code")
	if deliver("editor") == nil {
		t.Fatal("устаревшее поручение")
	}
	if err := s.cancel(job, "editor", "остановка"); err != nil {
		t.Fatal(err)
	}
	if deliver("editor") == nil {
		t.Fatal("поздняя доставка")
	}
}
