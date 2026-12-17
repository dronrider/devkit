package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/stage"
)

type deployAttempt struct {
	ID    string   `json:"id"`
	Tasks []string `json:"tasks"`
	Base  string   `json:"base"`
	SHA   string   `json:"sha"`
	Step  string   `json:"step"`
}

func attemptPath(root string) (string, error) {
	return deployJournalPath(root, "ship-attempt.json")
}

func deployJournalPath(root, name string) (string, error) {
	p, err := git(root, "rev-parse", "--git-path", "devkit/"+name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return p, nil
}

func readAttempt(root string) (deployAttempt, error) {
	var a deployAttempt
	p, err := attemptPath(root)
	if err != nil {
		return a, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if err = json.Unmarshal(data, &a); err != nil {
		return a, err
	}
	if err = validateAttempt(a); err != nil {
		return a, err
	}
	return a, nil
}

func saveAttempt(root string, a deployAttempt) error {
	p, err := attemptPath(root)
	if err != nil {
		return err
	}
	return writeDeployJournal(p, a)
}

func writeDeployJournal(p string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "ship-attempt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), p); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

const firstDeployJournal = "first-deploy-result.json"

type firstDeployResult struct {
	Task, Base, SHA, Outcome string
	Decision                 bool               `json:",omitempty"`
	Commit                   *firstDeployCommit `json:",omitempty"`
}

type firstDeployCommit struct {
	Parent  string
	SHA     string `json:",omitempty"`
	Changes []drafttx.Change
	Stages  []stage.Stage
}

func saveFirstDeployResult(root string, result firstDeployResult) error {
	path, err := deployJournalPath(root, firstDeployJournal)
	if err != nil {
		return err
	}
	return writeDeployJournal(path, result)
}

func readFirstDeployResult(root string) (firstDeployResult, error) {
	var result firstDeployResult
	path, err := deployJournalPath(root, firstDeployJournal)
	if err != nil {
		return result, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return result, err
	}
	switch result.Outcome {
	case "prepared", "installing", "installed", "not-installed", "unknown":
	default:
		return result, fmt.Errorf("некорректный исход первого выката")
	}
	if !touchIDRe.MatchString(result.Task) {
		return result, fmt.Errorf("некорректный результат первого выката")
	}
	if result.Commit != nil && (!result.Decision || len(result.Commit.Changes) == 0) {
		return result, fmt.Errorf("неподдерживаемый снимок решения первого выката, журнал сохранён")
	}
	return result, nil
}

func clearFirstDeployResult(root string) error {
	path, err := deployJournalPath(root, firstDeployJournal)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

func clearPreparedFirstDeploy(root, id, sha string) error {
	result, err := readFirstDeployResult(root)
	if err != nil {
		return err
	}
	if result.Task != id || result.SHA != sha || result.Outcome != "prepared" {
		return fmt.Errorf("%s: подготовленная запись первого выката изменилась", id)
	}
	return clearFirstDeployResult(root)
}

func newAttempt(base, sha string, tasks []string) (deployAttempt, error) {
	var a deployAttempt
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return a, err
	}
	return deployAttempt{ID: hex.EncodeToString(id), Tasks: append([]string(nil), tasks...), Base: base, SHA: sha, Step: "installing"}, nil
}

func guardAttempt(root string) error {
	a, err := readAttempt(root)
	if err != nil {
		return fmt.Errorf("журнал попытки не прочитан: %w", err)
	}
	if a.ID == "" || a.Step == "complete" {
		return nil
	}
	outcome := "исход установки неизвестен"
	if a.Step == "installed" {
		outcome = "установка подтверждена"
	}
	return fmt.Errorf("незавершённая попытка %s: состав %s, база %s, SHA %s, шаг %s, %s; сверить состояние среды и завершить восстановление вручную до повторного выката", a.ID, strings.Join(a.Tasks, ", "), a.Base, a.SHA, a.Step, outcome)
}

func validateAttempt(a deployAttempt) error {
	if a.ID == "" || len(a.Tasks) == 0 || a.Base == "" || a.SHA == "" || (a.Step != "installing" && a.Step != "installed" && a.Step != "complete") {
		return fmt.Errorf("некорректная запись попытки")
	}
	return nil
}
