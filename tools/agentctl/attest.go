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
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/sessions"
	"github.com/dronrider/devkit/internal/stage"
)

// Настройки принадлежат диспетчеру. В задаче, флагах CLI и ответе наблюдателя
// не выбирают ни подписанта, ни исполняемый файл.
type runtimePolicy struct {
	Root      string `json:"root"`
	Observer  string `json:"observer"`
	Runner    string `json:"runner"`
	PublicKey string `json:"public_key"`
}

type runtimeRequest struct {
	ProjectID  string                      `json:"project,omitempty"`
	Probe      bool                        `json:"probe,omitempty"`
	Assignment string                      `json:"assignment"`
	Role       string                      `json:"role"`
	Task       string                      `json:"task"`
	Commit     string                      `json:"commit"`
	Model      string                      `json:"model"`
	Harness    string                      `json:"harness"`
	Effort     string                      `json:"effort"`
	Targets    []reviewaudit.RuntimeTarget `json:"targets"`
}

type runtimeResponse struct {
	ProjectID  string          `json:"project,omitempty"`
	Task       string          `json:"task,omitempty"`
	Commit     string          `json:"commit,omitempty"`
	Assignment string          `json:"assignment"`
	Role       string          `json:"role"`
	Session    string          `json:"session"`
	Evidence   json.RawMessage `json:"evidence"`
	Error      string          `json:"error,omitempty"`
}

func externalRuntimeFile(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("для проверяющего нужен абсолютный путь вне репозитория")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	for _, candidate := range []string{path, resolved} {
		rel, err := filepath.Rel(root, candidate)
		if err != nil || filepath.IsLocal(rel) {
			return "", errors.New("файлы диспетчера должны находиться вне репозитория")
		}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return "", fmt.Errorf("нужен обычный файл без записи для группы и остальных: %s", resolved)
	}
	return resolved, nil
}

func loadRuntimePolicy(home, root string) (runtimePolicy, error) {
	var p runtimePolicy
	dir, err := filepath.EvalSymlinks(root)
	if err != nil {
		return p, err
	}
	file, err := externalRuntimeFile(dir, filepath.Join(home, ".devkit", "style-runtime.json"))
	if err != nil {
		return p, fmt.Errorf("настройте независимого проверяющего в ~/.devkit/style-runtime.json: %w", err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return p, err
	}
	if err = decodeRuntimeJSON(data, &p); err != nil {
		return p, err
	}
	main, err := filepath.EvalSymlinks(stage.MainRoot(dir))
	if err != nil {
		return p, err
	}
	if _, err = externalRuntimeFile(main, file); err != nil {
		return p, err
	}
	if p.Root != main {
		return p, fmt.Errorf("style-runtime.json: для root укажите физический путь основного клона %q", main)
	}
	if p.Runner == "" || strings.ContainsAny(p.Runner, " \t\r\n,*?!") {
		return p, errors.New("style-runtime.json: для runner укажите имя проверяющего из allowed_signers без пробелов и шаблонов")
	}
	for _, field := range []struct {
		name  string
		value *string
	}{{"observer", &p.Observer}, {"public_key", &p.PublicKey}} {
		for _, tree := range []string{dir, main} {
			resolved, err := externalRuntimeFile(tree, *field.value)
			if err != nil {
				return p, fmt.Errorf("style-runtime.json: %s: %w", field.name, err)
			}
			*field.value = resolved
		}
	}
	// ssh-keygen -Y sign с открытым ключом обращается к агенту диспетчера.
	// Приватный ключ из файла этой команде не передаём.
	key, err := os.ReadFile(p.PublicKey)
	if err != nil {
		return p, err
	}
	if !bytes.HasPrefix(key, []byte("ssh-ed25519 ")) || bytes.ContainsAny(bytes.TrimSpace(key), "\n\r") {
		return p, errors.New("public_key должен содержать один открытый ключ ssh-ed25519")
	}
	return p, nil
}

func decodeRuntimeJSON(data []byte, target any) error {
	if err := reviewaudit.CheckRuntimeJSON(data); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(target)
}

// Наблюдатель получает задание по закрытому каналу процесса. Ввод оператора,
// переменные назначения родителя и дескрипторы агента ему не передаются.
func observeRuntime(ctx context.Context, observer string, a runtimeRequest, authors ...stage.Author) (json.RawMessage, error) {
	request, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, observer)
	cmd.Dir = filepath.Dir(observer)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stdin = bytes.NewReader(request)
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("независимый прогон: %w", err)
	}
	return runtimeResponseEvidence(a, out, authors)
}

func runtimeResponseEvidence(a runtimeRequest, out []byte, authors []stage.Author) (json.RawMessage, error) {
	r, err := checkedRuntimeResponse(a, out, authors)
	return r.Evidence, err
}

func checkedRuntimeResponse(a runtimeRequest, out []byte, authors []stage.Author) (runtimeResponse, error) {
	var r runtimeResponse
	if err := decodeRuntimeJSON(out, &r); err != nil {
		return r, err
	}
	return r, checkRuntimeResponseBinding(a, r, authors)
}

func checkRuntimeResponseBinding(a runtimeRequest, r runtimeResponse, authors []stage.Author) error {
	if r.Error != "" && a.ProjectID != "" {
		return fmt.Errorf("независимая проверка: %s", r.Error)
	}
	if a.Role != roleReview || a.Assignment == "" || r.Assignment != a.Assignment || r.Role != roleReview || strings.TrimSpace(r.Session) == "" {
		return errors.New("нет ответа независимой сессии на текущее назначение ревью")
	}
	if a.ProjectID != "" && (r.ProjectID != a.ProjectID || r.Task != a.Task || r.Commit != a.Commit) {
		return errors.New("ответ службы относится к другому проекту, задаче или ревизии")
	}
	if r.Session != strings.TrimSpace(r.Session) || r.Session == sessions.Own() {
		return errors.New("необходима отдельная сессия ревью")
	}
	for _, author := range authors {
		if author.Session == r.Session {
			return errors.New("автор задачи не может подтвердить собственный прогон")
		}
	}
	return nil
}

func signRuntimePayload(ctx context.Context, key, socket string, data []byte) (string, error) {

	if !filepath.IsAbs(socket) {
		return "", errors.New("для подписи нужен SSH-агент доверенного диспетчера")
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-Y", "sign", "-f", key, "-n", "devkit-style-001")
	cmd.Dir = filepath.Dir(key)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "SSH_AUTH_SOCK=" + socket}
	cmd.Stdin = bytes.NewReader(data)
	signature, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("подпись проверяющего через SSH-агент: %w", err)
	}
	return string(signature), nil
}

func cmdAttest(root, id, signingSocket string) (string, error) {
	if err := draftmeta.GuardRecord(root, id); err != nil {
		return "", err
	}
	commit, targets, err := reviewaudit.RuntimeTargets(root, id)
	if err != nil {
		return "", err
	}
	if len(targets) == 0 {
		return fmt.Sprintf("%s: открытых проверок записи или результата нет", id), nil
	}
	client, err := reviewaudit.ManagedRuntimeClient(root)
	if err != nil {
		return "", err
	}
	var policy runtimePolicy
	main := stage.MainRoot(root)
	if client == nil {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		policy, err = loadRuntimePolicy(home, root)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(signingSocket) {
			return "", errors.New("до прогона запустите SSH-агент доверенного диспетчера")
		}
		main = policy.Root
	}
	pick, err := pickVerdict(root, id, roleReview, "")
	if err != nil {
		return "", err
	}
	v := pick.V
	if v.Groom || v.Model == "" || v.Model == "-" || v.Via == "" || v.Via == "-" {
		return "", fmt.Errorf("%s: проверяющий не назначен: %s", id, v.Reason)
	}
	assignment, err := newSessionID()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req := runtimeRequest{Assignment: assignment, Role: roleReview, Task: id, Commit: commit, Model: v.Model, Harness: v.Via, Effort: v.Effort, Targets: targets}
	record, err := stage.Load(stage.Path(stage.Home(), main, id))
	if err != nil {
		return "", err
	}
	card, err := os.ReadFile(filepath.Join(root, "docs", "tasks", id+".md"))
	if err != nil {
		return "", err
	}
	authors := stage.CircleAuthors(strings.Split(string(card), "\n"), record.Stages)
	var result reviewaudit.NameEvidenceBatchResult
	runner := policy.Runner
	if client != nil {
		req.ProjectID, runner = client.ProjectID, client.Runner
		packet, err := requestManagedRuntime(ctx, *client, signingSocket, req, authors)
		if err != nil {
			return "", err
		}
		result, err = reviewaudit.RecordRuntimeAttestation(root, id, commit, runner, targets, packet)
		if err != nil {
			return "", err
		}
	} else {
		evidence, err := observeRuntime(ctx, policy.Observer, req, authors...)
		if err != nil {
			return "", err
		}
		result, err = reviewaudit.AttestRuntime(root, id, commit, runner, targets, evidence, func(data []byte) (string, error) {
			return signRuntimePayload(ctx, policy.PublicKey, signingSocket, data)
		})
		if err != nil {
			return "", err
		}
	}
	if !result.Saved {
		return "", fmt.Errorf("пакет независимой проверки отклонён: %v", result.Issues)
	}
	return fmt.Sprintf("%s: проверяющий %s подтвердил %d наблюдений для %s. Дальше taskctl review audit-check %s", id, runner, result.Submitted, commit, id), nil
}
