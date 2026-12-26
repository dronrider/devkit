package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskstate"
)

func TestAttestRequiredTargetsExcludeLegacyAndUnrequestedObjects(t *testing.T) {
	first := reviewaudit.RuntimeTarget{Object: "code.go:3#publish", Check: "writes", Observation: "hard_link_publication", Location: "code.go:5"}
	second := reviewaudit.RuntimeTarget{Object: "code.go:7#publishAgain", Check: "writes", Observation: "hard_link_publication", Location: "code.go:9"}
	legacy := reviewaudit.RuntimeTarget{Object: first.Object, Check: "result"}
	targets := []reviewaudit.RuntimeTarget{legacy, first, second}
	all := requiredRuntimeTargets(targets, nil)
	if !slices.Equal(targets, []reviewaudit.RuntimeTarget{legacy, first, second}) {
		t.Fatalf("отбор изменил входные цели: %v", targets)
	}
	selected := requiredRuntimeTargets(targets, []string{first.Object})
	missing := requiredRuntimeTargets(targets, []string{"unknown"})
	if !slices.Equal(all, []reviewaudit.RuntimeTarget{first, second}) ||
		!slices.Equal(selected, []reviewaudit.RuntimeTarget{first}) || len(missing) != 0 {
		t.Fatalf("неверная выборка целей: все %v, выбранные %v, неизвестные %v", all, selected, missing)
	}
}

func TestObserverFailureKeepsCausesOutOfDiagnostic(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	const id = "XR-1"
	path, _, err := taskstate.Path(home, root, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("private synthetic observer response")
	batch := runtimeRequest{Task: id, Targets: []reviewaudit.RuntimeTarget{{Observation: "hard_link_publication"}}}
	err = recordObserverFailure(home, root, "", batch, reviewaudit.ObserverResponseRejected, cause)
	if !errors.Is(err, cause) || !errors.Is(err, syscall.EISDIR) {
		t.Fatalf("не сохранены причины наблюдения и записи диагноза: %v", err)
	}
	message := err.Error()
	if !strings.Contains(message, "Не удалось сохранить исход наблюдения.") ||
		strings.Contains(message, cause.Error()) || strings.Contains(message, syscall.EISDIR.Error()) {
		t.Fatalf("неверная диагностика: %s", message)
	}
}

func TestObserverSigningFailureRespectsOverallDeadline(t *testing.T) {
	signing := fmt.Errorf("вызов подписанта: %w", reviewaudit.ErrRuntimeSigning)
	active := context.Background()
	if code := observationReceiptFailureCode(active, signing); code != reviewaudit.ObservationSigningFailed {
		t.Fatalf("отказ подписанта до общего срока: %s", code)
	}
	expired, cancel := context.WithDeadline(active, time.Now().Add(-time.Second))
	defer cancel()
	if code := observationReceiptFailureCode(expired, signing); code != reviewaudit.ObserverTimeout {
		t.Fatalf("подпись после общего срока: %s", code)
	}
	if code := observationReceiptFailureCode(expired, reviewaudit.ErrRuntimeReceiptSave); code != reviewaudit.ObservationSaveFailed {
		t.Fatalf("файловый отказ после подписания: %s", code)
	}
}

func TestAttestBatchesContinueAfterFailure(t *testing.T) {
	request := runtimeRequest{
		Role: roleReview, Task: "XR-1", Commit: strings.Repeat("a", 40),
		Model: "reviewer", Harness: "fixture", Effort: "high",
		Targets: []reviewaudit.RuntimeTarget{
			{Object: "code.go:3#openRecord", Check: "writes"},
			{Object: "code.go:9#readRecord", Check: "result"},
			{Object: "link.go:5#publishProfile", Check: "writes", Observation: "hard_link_publication", Location: "link.go:7"},
			{Object: "link.go:10#publishOther", Check: "writes", Observation: "hard_link_publication", Location: "link.go:12"},
			{Object: "link.go:15#publishIndex", Check: "writes", Observation: "hard_link_publication", Location: "link.go:17"},
		},
	}
	want := reviewaudit.RuntimeBatches(request.Targets)
	if len(want) != 4 {
		t.Fatalf("ожидалась одна общая и три отдельные партии: %v", want)
	}
	offline := errors.New("наблюдатель недоступен")
	assignments := make(map[string]bool)
	var prior context.Context
	var sharedDeadline time.Time
	calls, confirmed := 0, 0
	started := time.Now()
	msg, err := runAttestBatches(request, "runner", func(ctx context.Context, req runtimeRequest) (reviewaudit.NameEvidenceBatchResult, error) {
		index := calls
		calls++
		if index >= len(want) || !slices.Equal(req.Targets, want[index]) {
			t.Fatalf("состав партии %d: %v", calls, req.Targets)
		}
		if req.Task != request.Task || req.Commit != request.Commit || req.Role != request.Role ||
			req.Model != request.Model || req.Harness != request.Harness || req.Effort != request.Effort {
			t.Fatalf("изменилась основа назначения: %+v", req)
		}
		if req.Assignment == "" || assignments[req.Assignment] {
			t.Fatalf("партии нужно отдельное назначение: %+v", req)
		}
		assignments[req.Assignment] = true
		deadline, ok := ctx.Deadline()
		if !ok || prior != nil && !errors.Is(prior.Err(), context.Canceled) {
			t.Fatalf("неверный срок партии %d", calls)
		}
		if prior == nil {
			if deadline.Before(started.Add(30*time.Minute)) || deadline.After(time.Now().Add(30*time.Minute)) {
				t.Fatalf("первой партии назначен неверный общий срок: %v", deadline.Sub(started))
			}
			sharedDeadline = deadline
		} else if !deadline.Equal(sharedDeadline) {
			t.Fatalf("партия %d продлила общий срок наблюдения", calls)
		}
		prior = ctx
		switch index {
		case 0:
			return reviewaudit.NameEvidenceBatchResult{}, offline
		case 1:
			return reviewaudit.NameEvidenceBatchResult{Submitted: len(req.Targets), Issues: []reviewaudit.NameEvidenceBatchIssue{{Message: "контроль не различает"}}}, nil
		}
		confirmed += len(req.Targets)
		return reviewaudit.NameEvidenceBatchResult{Saved: true, Submitted: len(req.Targets)}, nil
	})
	if calls != len(want) || !errors.Is(prior.Err(), context.Canceled) {
		t.Fatalf("завершено партий: %d из %d", calls, len(want))
	}
	if msg != "" || !errors.Is(err, offline) {
		t.Fatalf("частичный итог должен идти через ошибку CLI: %q, %v", msg, err)
	}
	for _, part := range []string{"подтверждено " + strconv.Itoa(confirmed) + " из 5", "наблюдатель недоступен", "контроль не различает"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("в частичном итоге нет %q: %v", part, err)
		}
	}
}

func TestAttestBatchesPreserveLegacySuccessOutput(t *testing.T) {
	request := runtimeRequest{Task: "XR-1", Commit: strings.Repeat("a", 40), Targets: []reviewaudit.RuntimeTarget{
		{Object: "code.go:3#openRecord", Check: "writes"},
		{Object: "code.go:9#readRecord", Check: "result"},
	}}
	calls := 0
	msg, err := runAttestBatches(request, "runner", func(_ context.Context, batch runtimeRequest) (reviewaudit.NameEvidenceBatchResult, error) {
		calls++
		if !slices.Equal(batch.Targets, request.Targets) {
			t.Fatalf("прежний пакет разделён: %v", batch.Targets)
		}
		return reviewaudit.NameEvidenceBatchResult{Saved: true, Submitted: len(batch.Targets)}, nil
	})
	want := "XR-1: проверяющий runner подтвердил 2 наблюдений для " + request.Commit + ". Дальше taskctl review audit-check XR-1"
	if err != nil || msg != want || calls != 1 {
		t.Fatalf("прежний итог изменился: %q, %v, партий %d", msg, err, calls)
	}
}

func TestReviewAttestationIsBoundToAssignment(t *testing.T) {
	dir := t.TempDir()
	observer := filepath.Join(dir, "observer")
	// A standalone observer sees only the assignment on stdin.
	script := `#!/bin/sh
test -z "$SSH_AUTH_SOCK$HOME$DEVKIT_STYLE_RUN_ALLOWED_SIGNERS" || exit 2
test "$#" -eq 0 || exit 3
cat > request
printf '{"assignment":"r1","role":"review","session":"child","evidence":[{"object":"test"}]}'
`
	if err := os.WriteFile(observer, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", "parent")
	a := runtimeRequest{Assignment: "r1", Role: roleReview, Task: "T-001", Commit: strings.Repeat("a", 40)}
	got, err := observeRuntime(context.Background(), observer, a)
	if err != nil || !bytes.Contains(got, []byte("test")) {
		t.Fatalf("%s %v", got, err)
	}
	request, err := os.ReadFile(filepath.Join(dir, "request"))
	if err != nil {
		t.Fatal(err)
	}
	var sent runtimeRequest
	if err = json.Unmarshal(request, &sent); err != nil || sent.Task != a.Task || sent.Commit != a.Commit {
		t.Fatalf("bad request %s", request)
	}
	if _, err = observeRuntime(context.Background(), observer, a, stage.Author{Session: "child"}); err == nil {
		t.Fatal("accepted author")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "child")
	if _, err = observeRuntime(context.Background(), observer, a); err == nil {
		t.Fatal("accepted dispatcher")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "parent")
	a.Role = "exec"
	if _, err = observeRuntime(context.Background(), observer, a); err == nil {
		t.Fatal("accepted exec role")
	}
	a.Role = roleReview
	a.Assignment = "next"
	if _, err = observeRuntime(context.Background(), observer, a); err == nil {
		t.Fatal("accepted old observation")
	}
}

func TestAttestationCannotLoadProjectPolicy(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	path := filepath.Join(home, ".devkit")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "policy"), filepath.Join(path, "style-runtime.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "policy"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRuntimePolicy(home, root); err == nil || !strings.Contains(err.Error(), "вне") {
		t.Fatalf("project policy: %v", err)
	}
}

func TestAttestSignsWithAgentOnly(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "a")
	// Keep the socket name within the platform limit even in a long TMPDIR.
	if len(socket) >= 100 {
		short, err := os.MkdirTemp("/tmp", "dk-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(short)
		socket = filepath.Join(short, "a")
	}
	t.Setenv("SSH_AUTH_SOCK", socket)
	agent := exec.Command("ssh-agent", "-D", "-a", socket)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { agent.Process.Kill(); agent.Wait() }()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	key := filepath.Join(dir, "fixture")
	for _, cmd := range []*exec.Cmd{exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key), exec.Command("ssh-add", key)} {
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	payload := []byte("observed bytes")
	sig, err := signRuntimePayload(context.Background(), key+".pub", os.Getenv("SSH_AUTH_SOCK"), payload)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	allowed := filepath.Join(dir, "allowed")
	proof := filepath.Join(dir, "signature")
	if err = os.WriteFile(allowed, append([]byte("test "), pub...), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(proof, []byte(sig), 0600); err != nil {
		t.Fatal(err)
	}
	verify := exec.Command("ssh-keygen", "-Y", "verify", "-f", allowed, "-I", "test", "-n", "devkit-style-001", "-s", proof)
	verify.Stdin = bytes.NewReader(payload)
	if out, err := verify.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err = signRuntimePayload(context.Background(), key+".pub", os.Getenv("SSH_AUTH_SOCK"), payload); err == nil {
		t.Fatal("подпись без агента")
	}
}

func TestAttestRejectsAmbiguousObserver(t *testing.T) {
	for _, response := range []string{
		`{"assignment":"old","assignment":"current","role":"review"}`,
		`{"role":"exec","ROLE":"review"}`,
		`{"session":"parent","\u0073ession":"reviewer"}`,
		`{"session":"reviewer"}{}`,
	} {
		if err := decodeRuntimeJSON([]byte(response), &runtimeResponse{}); err == nil {
			t.Errorf("неоднозначный ответ принят %s", response)
		}
	}
}

func TestAttestIdentifiesMissingSetting(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".devkit")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := runtimePolicy{}
	for _, name := range []string{"root", "runner", "observer", "public_key"} {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "style-runtime.json")
		if err = os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = loadRuntimePolicy(home, root); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("настройка %q: %v", name, err)
		}
		switch name {
		case "root":
			p.Root = root
		case "runner":
			p.Runner = "test"
		case "observer":
			p.Observer = "/bin/sh"
		}
	}
}
