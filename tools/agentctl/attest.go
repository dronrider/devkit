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
	Assignment string                      `json:"assignment"`
	Role       string                      `json:"role"`
	Task       string                      `json:"task"`
	Commit     string                      `json:"commit"`
	Model      string                      `json:"model"`
	Harness    string                      `json:"harness"`
	Effort     string                      `json:"effort"`
	Targets    []reviewaudit.RuntimeTarget `json:"targets"`
}

var errRuntimeObserverUnavailable = errors.New("независимый наблюдатель недоступен")

type runtimeResponse struct {
	Assignment string          `json:"assignment"`
	Role       string          `json:"role"`
	Session    string          `json:"session"`
	Evidence   json.RawMessage `json:"evidence"`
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
				if field.name == "observer" {
					err = fmt.Errorf("%w: %w", errRuntimeObserverUnavailable, err)
				}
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
		return nil, fmt.Errorf("%w: %w", errRuntimeObserverUnavailable, err)
	}
	var r runtimeResponse
	if err = decodeRuntimeJSON(out, &r); err != nil {
		return nil, err
	}
	if a.Role != roleReview || a.Assignment == "" || r.Assignment != a.Assignment || r.Role != roleReview || strings.TrimSpace(r.Session) == "" {
		return nil, errors.New("нет ответа независимой сессии на текущее назначение ревью")
	}
	if r.Session != strings.TrimSpace(r.Session) || r.Session == sessions.Own() {
		return nil, errors.New("необходима отдельная сессия ревью")
	}
	for _, author := range authors {
		if author.Session == r.Session {
			return nil, errors.New("автор задачи не может подтвердить собственный прогон")
		}
	}
	return r.Evidence, nil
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

func cmdAttest(root, id, signingSocket string, required bool, objects []string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	policy, policyErr := loadRuntimePolicy(home, root)
	observerUnavailable := errors.Is(policyErr, errRuntimeObserverUnavailable)
	if policyErr != nil && (!required || !observerUnavailable) {
		return "", policyErr
	}
	if !observerUnavailable && !filepath.IsAbs(signingSocket) {
		return "", errors.New("до прогона запустите SSH-агент доверенного диспетчера")
	}
	if err = draftmeta.GuardRecord(root, id); err != nil {
		return "", err
	}
	pick, err := pickVerdict(root, id, roleReview, "")
	if err != nil {
		return "", err
	}
	v := pick.V
	if v.Groom || v.Model == "" || v.Model == "-" || v.Via == "" || v.Via == "-" {
		return "", fmt.Errorf("%s: проверяющий не назначен: %s", id, v.Reason)
	}
	commit, stamp, targets, err := reviewaudit.RuntimeObservationTargets(home, root, id)
	if err != nil {
		return "", err
	}
	if required {
		targets = requiredRuntimeTargets(targets, objects)
		if len(targets) == 0 {
			return "", errors.New("для выбранных целей нет открытых проверок с ограничением анализатора")
		}
	}
	if len(targets) == 0 {
		return "", errors.New("нет открытых проверок записи или результата")
	}
	request := runtimeRequest{Role: roleReview, Task: id, Commit: commit, Model: v.Model, Harness: v.Via, Effort: v.Effort, Targets: targets}
	if observerUnavailable {
		return runAttestBatches(request, policy.Runner, func(_ context.Context, batch runtimeRequest) (reviewaudit.NameEvidenceBatchResult, error) {
			return reviewaudit.NameEvidenceBatchResult{}, recordObserverFailure(home, root, stamp, batch, reviewaudit.ObserverUnavailable, policyErr)
		})
	}
	record, err := stage.Load(stage.Path(stage.Home(), policy.Root, id))
	if err != nil {
		return "", err
	}
	card, err := os.ReadFile(filepath.Join(root, "docs", "tasks", id+".md"))
	if err != nil {
		return "", err
	}
	authors := stage.CircleAuthors(strings.Split(string(card), "\n"), record.Stages)
	return runAttestBatches(request, policy.Runner, func(ctx context.Context, batch runtimeRequest) (reviewaudit.NameEvidenceBatchResult, error) {
		return attestRuntimeBatch(ctx, home, root, stamp, policy, batch, func(data []byte) (string, error) {
			return signRuntimePayload(ctx, policy.PublicKey, signingSocket, data)
		}, authors...)
	})
}

func attestRuntimeBatch(ctx context.Context, home, root, stamp string, policy runtimePolicy, batch runtimeRequest, sign func([]byte) (string, error), authors ...stage.Author) (reviewaudit.NameEvidenceBatchResult, error) {
	required := batch.Targets[0].Observation != ""
	evidence, err := observeRuntime(ctx, policy.Observer, batch, authors...)
	if err != nil {
		if required {
			code := reviewaudit.ObserverResponseRejected
			switch {
			case errors.Is(ctx.Err(), context.DeadlineExceeded):
				code = reviewaudit.ObserverTimeout
			case errors.Is(err, errRuntimeObserverUnavailable):
				code = reviewaudit.ObserverUnavailable
			}
			err = recordObserverFailure(home, root, stamp, batch, code, err)
		}
		return reviewaudit.NameEvidenceBatchResult{}, err
	}
	result, err := reviewaudit.AttestRuntime(root, batch.Task, batch.Commit, policy.Runner, batch.Targets, evidence, sign)
	if !required {
		return result, err
	}
	if err == nil && result.Saved {
		// A cache failure cannot undo a receipt that the audit already accepted.
		_ = reviewaudit.RecordObservationFailure(home, root, batch.Task, stamp, batch.Targets[0], "")
		return result, nil
	}
	code := observationReceiptFailureCode(ctx, err)
	return result, recordObserverFailure(home, root, stamp, batch, code, err)
}

func observationReceiptFailureCode(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, reviewaudit.ErrRuntimeSigning):
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return reviewaudit.ObserverTimeout
		}
		return reviewaudit.ObservationSigningFailed
	case errors.Is(err, reviewaudit.ErrRuntimeReceiptSave):
		return reviewaudit.ObservationSaveFailed
	case errors.Is(err, reviewaudit.ErrRuntimeNegativeControl):
		return reviewaudit.NegativeControlRejected
	default:
		return reviewaudit.ObservationRejected
	}
}

type runtimeObservationFailure struct {
	message string
	cause   error
}

func (err runtimeObservationFailure) Error() string { return err.message }
func (err runtimeObservationFailure) Unwrap() error { return err.cause }

// recordObserverFailure returns the observation failure even when saving its
// diagnostic succeeds. If saving fails, both causes are retained.
func recordObserverFailure(home, root, stamp string, batch runtimeRequest, code string, cause error) error {
	target := batch.Targets[0]
	reason := reviewaudit.ObservationFailure(batch.Task, target, code)
	message := reason.Message + " " + reason.Next
	if err := reviewaudit.RecordObservationFailure(home, root, batch.Task, stamp, target, code); err != nil {
		return runtimeObservationFailure{message: message + " Не удалось сохранить исход наблюдения.", cause: errors.Join(cause, err)}
	}
	return runtimeObservationFailure{message: message, cause: cause}
}

func requiredRuntimeTargets(targets []reviewaudit.RuntimeTarget, objects []string) []reviewaudit.RuntimeTarget {
	return slices.DeleteFunc(slices.Clone(targets), func(target reviewaudit.RuntimeTarget) bool {
		return target.Observation == "" || len(objects) != 0 && !slices.Contains(objects, target.Object)
	})
}

const runtimeAttestTimeout = 30 * time.Minute

func runAttestBatches(request runtimeRequest, runner string, run func(context.Context, runtimeRequest) (reviewaudit.NameEvidenceBatchResult, error)) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), runtimeAttestTimeout)
	defer cancel()
	batches := reviewaudit.RuntimeBatches(request.Targets)
	confirmed := 0
	var failures []error
	for i, targets := range batches {
		if err := ctx.Err(); err != nil {
			failures = append(failures, fmt.Errorf("общий срок наблюдения истёк до запуска оставшихся партий (%d): %w", len(batches)-i, err))
			break
		}
		batch := request
		batch.Targets = targets
		assignment, err := newSessionID()
		if err != nil {
			failures = append(failures, fmt.Errorf("партия %d: создание назначения: %w", i+1, err))
			continue
		}
		batch.Assignment = assignment
		batchCtx, cancelBatch := context.WithCancel(ctx)
		result, err := run(batchCtx, batch)
		cancelBatch()
		if err == nil && !result.Saved {
			err = fmt.Errorf("пакет независимой проверки отклонён: %v", result.Issues)
		}
		if err != nil {
			if len(targets) == 1 {
				err = fmt.Errorf("%q / %s: %w", targets[0].Object, targets[0].Check, err)
			}
			failures = append(failures, fmt.Errorf("партия %d: %w", i+1, err))
			continue
		}
		confirmed += result.Submitted
	}
	if err := errors.Join(failures...); err != nil {
		// main prints only the error on failure, including partial results.
		return "", fmt.Errorf("%s: подтверждено %d из %d наблюдений для %s\n%w", request.Task, confirmed, len(request.Targets), request.Commit, err)
	}
	return fmt.Sprintf("%s: проверяющий %s подтвердил %d наблюдений для %s. Дальше taskctl review audit-check %s", request.Task, runner, confirmed, request.Commit, request.Task), nil
}
