package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
)

type attemptRecord struct {
	ID    string   `json:"id"`
	Tasks []string `json:"tasks"`
	Base  string   `json:"base"`
	SHA   string   `json:"sha"`
	Step  string   `json:"step"`
}

func testAttemptPath(root string) string {
	return filepath.Join(root, ".git", "devkit", "ship-attempt.json")
}
func testReadAttempt(root string) (attemptRecord, error) {
	var a attemptRecord
	data, err := os.ReadFile(testAttemptPath(root))
	if err != nil {
		return a, err
	}
	err = json.Unmarshal(data, &a)
	return a, err
}

func TestShipDeployAttemptRejectsInvalidRecord(t *testing.T) {
	valid := deployAttempt{ID: "attempt", Tasks: []string{"XR-001"}, Base: "base", SHA: "release", Step: "installing"}
	if err := validateAttempt(valid); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*deployAttempt)
	}{
		{"id", func(a *deployAttempt) { a.ID = "" }},
		{"tasks", func(a *deployAttempt) { a.Tasks = nil }},
		{"base", func(a *deployAttempt) { a.Base = "" }},
		{"sha", func(a *deployAttempt) { a.SHA = "" }},
		{"step", func(a *deployAttempt) { a.Step = "unknown" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := valid
			test.mutate(&a)
			if err := validateAttempt(a); err == nil || !strings.Contains(err.Error(), "некорректная запись попытки") {
				t.Fatalf("повреждённая запись не отклонена: %v", err)
			}
		})
	}
}

func TestShipDeployAttemptHelper(t *testing.T) {
	root := os.Getenv("SHIP_ATTEMPT_TEST_ROOT")
	if root == "" {
		return
	}
	_, err := cmdShip(root, ShipParams{Deploy: os.Getenv("SHIP_ATTEMPT_TEST_COMMAND")})
	if err != nil {
		t.Fatal(err)
	}
}

func attemptTrain(t *testing.T) string {
	t.Helper()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	branchFor(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	taskWithScenario(t, root, "XR-003")
	branchFor(t, root, "XR-003", "xr-003-fix", "b.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-003", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	return root
}

func attachAttemptOrigin(t *testing.T, root string) {
	t.Helper()
	bare := addRemote(t, root)
	base := gitT(t, root, "rev-parse", "deployed^{commit}")
	gitT(t, bare, "update-ref", "refs/heads/main", base)
	write(t, root, ".devkit/deploy.local", "autonomous = true\n")
}

func TestShipDeployAttemptCrash(t *testing.T) {
	root := attemptTrain(t)
	base := gitT(t, root, "rev-parse", "deployed^{commit}")
	sha := gitT(t, root, "rev-parse", "HEAD^{commit}")
	marker := filepath.Join(root, ".git", "install-count")
	// Проверка выполняется внутри установки, до её эффекта и гибели shipctl.
	script := `python3 -c 'import json; a=json.load(open(".git/devkit/ship-attempt.json")); assert a["tasks"] == ["XR-001", "XR-003"] and a["base"] == "` + base + `" and a["sha"] == "` + sha + `" and a["step"] == "installing"' && echo installed >> "` + marker + `" && kill -KILL $PPID`
	cmd := exec.Command(os.Args[0], "-test.run=^TestShipDeployAttemptHelper$")
	cmd.Env = append(os.Environ(), "SHIP_ATTEMPT_TEST_ROOT="+root, "SHIP_ATTEMPT_TEST_COMMAND="+script)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("процесс не прерван: %s", out)
	}
	a, err := testReadAttempt(root)
	if err != nil {
		t.Fatal(err)
	}
	if a.Step != "installing" || a.ID == "" {
		t.Fatalf("попытка: %+v", a)
	}
	_, err = cmdShip(root, ShipParams{Deploy: "echo repeated >> " + marker})
	if err == nil || !strings.Contains(err.Error(), a.ID) || !strings.Contains(err.Error(), "исход установки неизвестен") || !strings.Contains(err.Error(), sha) {
		t.Fatalf("повтор: %v", err)
	}
	a.ID = ""
	corrupt, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testAttemptPath(root), corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = cmdShip(root, ShipParams{Deploy: "echo repeated >> " + marker})
	if err == nil || !strings.Contains(err.Error(), "некорректная запись попытки") {
		t.Errorf("повреждённая попытка не отклонена: %v", err)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "installed\n" {
		t.Fatalf("установка повторена или не выполнена: %q %v", data, err)
	}
}

func TestShipDeployAttemptWriteFailure(t *testing.T) {
	root := attemptTrain(t)
	path := filepath.Join(root, ".git", "devkit", "releases")
	attachAttemptOrigin(t, root)
	hook := filepath.Join(root, ".git", "hooks", "pre-push")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+path+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, ".git", "install-count")
	_, err := cmdShip(root, ShipParams{Deploy: "touch " + marker, Push: true})
	if err == nil || !strings.Contains(err.Error(), "releases") {
		t.Fatalf("ошибка записи не обнаружена: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("установка запущена: %v", err)
	}
}

func TestShipDeployAttemptSuccess(t *testing.T) {
	root := attemptTrain(t)
	marker := filepath.Join(root, ".git", "install-count")
	if _, err := cmdShip(root, ShipParams{Deploy: "echo installed >> " + marker}); err != nil {
		t.Fatal(err)
	}
	a, err := testReadAttempt(root)
	if err != nil {
		t.Fatal(err)
	}
	if a.Step != "complete" || len(a.Tasks) != 2 {
		b, _ := json.Marshal(a)
		t.Fatalf("попытка: %s", b)
	}
	a.Step = "installed"
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testAttemptPath(root), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(root, ShipParams{Deploy: "echo repeated >> " + marker}); err == nil || !strings.Contains(err.Error(), "установка подтверждена") {
		t.Fatalf("нет подтверждённого исхода: %v", err)
	}
}

func TestShipDeployAttemptFailedCommand(t *testing.T) {
	root := attemptTrain(t)
	marker := filepath.Join(root, ".git", "install-count")
	_, err := cmdShip(root, ShipParams{Deploy: "echo installed >> " + marker + "; exit 1"})
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("потеряна причина сбоя установки: %v", err)
	}
	a, err := testReadAttempt(root)
	if err != nil || a.Step != "installing" {
		t.Fatalf("попытка: %+v %v", a, err)
	}
	if _, err := cmdShip(root, ShipParams{Deploy: "echo repeated >> " + marker}); err == nil || !strings.Contains(err.Error(), "исход установки неизвестен") {
		t.Fatalf("повтор: %v", err)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "installed\n" {
		t.Fatalf("повтор установки: %q %v", data, err)
	}
}

func TestShipDeployAttemptTagPushFailure(t *testing.T) {
	root := attemptTrain(t)
	attachAttemptOrigin(t, root)
	bare := gitT(t, root, "remote", "get-url", "origin")
	hook := filepath.Join(bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nwhile read old new ref; do case \"$ref\" in refs/tags/*) exit 1;; esac; done\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(root, ShipParams{Deploy: "true", Push: true}); err == nil || !strings.Contains(err.Error(), "deployed не принят") {
		t.Fatalf("нет отказа origin на тег: %v", err)
	}
	all, err := publication.ForBranch(root, "refs/heads/main")
	if err != nil || len(all) != 1 {
		t.Fatalf("публикации: %+v %v", all, err)
	}
	a, err := release.Read(root, all[0])
	if err != nil || a == nil || a.Complete || a.Apps[0].State != release.Confirmed {
		t.Fatalf("попытка: %+v %v", a, err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdShip(root, ShipParams{Deploy: "false", Push: true}); err != nil {
		t.Fatalf("повтор должен довести записи без установки: %v", err)
	}
}

func TestShipDeployAttemptKeepsSHA(t *testing.T) {
	root := attemptTrain(t)
	sha := gitT(t, root, "rev-parse", "HEAD")
	if _, err := cmdShip(root, ShipParams{Deploy: `git -c commit.gpgsign=false commit --allow-empty -m "test: changed head"`}); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, root, "rev-parse", "deployed^{commit}"); got != sha {
		t.Fatalf("тег изменил SHA попытки: %s, ожидалось %s", got, sha)
	}
	a, err := testReadAttempt(root)
	if err != nil || a.SHA != sha {
		t.Fatalf("попытка: %+v %v", a, err)
	}
}
