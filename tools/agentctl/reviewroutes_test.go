package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReviewRoutesByVersion(t *testing.T) {
	s, _, _ := reviewWorkFixture(t)
	job := startReviewJob(t, s, "test", "worker", "")
	head := job.Review.Scope.HeadSHA
	current := assignmentInput{Source: "code.go:3", Version: head}
	old := assignmentInput{Source: "code.go:2", Version: job.Review.Scope.BaseSHA}
	unrelated := assignmentInput{Source: "other.go:4", Version: head}
	reply := reviewReply{Attempt: job.Review.Attempt,
		Results:  []reviewFinding{{Evidence: []assignmentInput{current, old, unrelated}}},
		Findings: []reviewObservation{{Evidence: []assignmentInput{{Source: "code.go:1", Version: head}, current}}}}
	data, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := s.reviewRoutes(job, string(data)+"\nBLOCKER signal")
	if err != nil || !strings.Contains(routes, `"code.go" [1 3]`) || strings.Contains(routes, "other.go") || strings.Count(routes, "code.go") != 1 {
		t.Fatalf("маршруты: %v %q", err, routes)
	}
	for _, input := range []string{`{"results":"неверный формат"}`, `{}`, `{"results":[{"evidence":[{"source":"code.go:1","version":"old"}]}]}`} {
		result, err := s.reviewRoutes(job, input)
		if err != nil || !strings.Contains(result, "\"code.go\"\n") || strings.Contains(result, "[1]") {
			t.Fatalf("потеря участка без ссылок: %v %q", err, result)
		}
	}
}
