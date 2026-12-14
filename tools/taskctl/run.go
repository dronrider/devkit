package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/taskhead"
)

// Подъём головы задачи (DK-931): `taskctl run <ID>` ведёт лестницу носителей
// из internal/taskhead. Сама лестница, замок и ключи профиля живут там, а тут
// только флаги, поиск дерева devkit и код выхода.

type runOpts struct {
	harness, model, order, again string
	hidden                       bool
	automatic                    bool
	retryUIOrder                 bool
	continueStopped              bool
	recoveryAttempt, previousRun string
	diagnosticRun                string
	handoff                      string
	// reply это заказ головы по лежащей в чате задачи реплике (DK-1194): текст
	// заказа собирает taskhead.ReplyOrder, и зовущему его переписывать нечем.
	reply bool
}

// runRequest собирает заказ подъёма из флагов и окружения.
func runRequest(root, home, id string, o runOpts) (taskhead.Request, error) {
	id = strings.ToUpper(strings.TrimSpace(id))
	if !touchIDRe.MatchString(id) {
		return taskhead.Request{}, fmt.Errorf("%q не похож на ID задачи", id)
	}
	dk := taskhead.Devkit(root, home)
	if dk == "" {
		return taskhead.Request{}, fmt.Errorf("дерево devkit с %s не нашлось ни в DEVKIT_HOME, ни в "+
			".devkit/devkit проекта, ни рядом с ним, ни в ~/projects/devkit; указать: DEVKIT_HOME=<путь к devkit>",
			taskhead.TaskRunRel)
	}
	harness := taskhead.HarnessName(o.harness)
	adopt, err := taskhead.AdoptWait()
	if err != nil {
		return taskhead.Request{}, err
	}
	order := o.order
	if o.handoff != "" && o.reply {
		return taskhead.Request{}, fmt.Errorf("передача несовместима с заказом ответа человеку")
	}
	if o.reply {
		if order != "" {
			return taskhead.Request{}, fmt.Errorf("--reply и --order вместе не идут: заказ по реплике собирается сам")
		}
		order = taskhead.ReplyOrder(id)
	}
	if o.retryUIOrder && (o.reply || o.hidden || o.automatic || o.recoveryAttempt != "" || o.diagnosticRun != "" || o.handoff != "") {
		return taskhead.Request{}, fmt.Errorf("--retry-ui-order требует отдельного ручного запуска")
	}
	// Метка явного заказа: команду позвали, и headless-спавн без окна ей
	// разрешён даже в голом окружении (DK-1562).
	return taskhead.Request{ID: id, Root: root, Project: filepath.Base(root), Home: home, Devkit: dk,
		Harness: harness, Model: o.model, ContinueStopped: o.continueStopped,
		RecoveryAttempt: o.recoveryAttempt, PreviousRun: o.previousRun, DiagnosticRun: o.diagnosticRun,
		Order: order, Again: o.again, Hidden: o.hidden, Wanted: true,
		Adopt: adopt, Handoff: o.handoff, AutomaticContinuation: o.automatic, RetryUIOrder: o.retryUIOrder,
		AllowUIPreparation: !o.hidden && !o.automatic && !o.reply && o.recoveryAttempt == "" && o.diagnosticRun == "" &&
			o.handoff == "" && order != "продолжай" && !strings.HasPrefix(order, "продолжай "+id+", эту строку ты уже вёл.")}, nil
}

// runPickWait ограничивает вопрос вердикту: подъём не должен висеть на agentctl.
const runPickWait = 30 * time.Second

// runPick спрашивает модель головы у `agentctl pick` так же, как исполнителя
// назначает диспетчер: вердиктом без записи этапа (этап кладёт хук спавна
// субагента, DK-911) и с --goal, когда файл задачи ссылается на цель. Харнес
// вердикту называется тем же, каким поднимается голова: модель у каждого
// харнеса своя. Отказ ложится строкой в журнал .devkit/log, а подъём идёт
// дальше без модели. Набор ключей сверяется с живым agentctl тестом
// TestAskPickArgsAcceptedByLiveAgentctl: стаб принял бы и снятый ключ.
func runPick(root, id, harness string) (string, error) {
	model, err := askPick(root, id, harness)
	if err != nil {
		logLine(root, "run "+id+" без модели: "+strings.Join(strings.Fields(err.Error()), " "), 1)
	}
	return model, err
}

func askPick(root, id, harness string) (string, error) {
	bin, err := exec.LookPath("agentctl")
	if err != nil {
		return "", fmt.Errorf("agentctl pick не позвать: agentctl не нашёлся в PATH")
	}
	args := []string{"pick", id}
	if goal := taskGoal(root, id); goal != "" {
		args = append(args, "--goal", goal)
	}
	ctx, cancel := context.WithTimeout(context.Background(), runPickWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), taskhead.HarnessEnv+"="+harness)
	out, err := cmd.Output()
	if err != nil {
		said := ""
		if ee, ok := err.(*exec.ExitError); ok {
			said = strings.TrimSpace(string(ee.Stderr))
		}
		return "", fmt.Errorf("agentctl pick %s отказал: %v %s", id, err, said)
	}
	for _, ln := range strings.Split(string(out), "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSpace(ln), "model:"); ok && strings.TrimSpace(m) != "" {
			return strings.TrimSpace(m), nil
		}
	}
	return "", fmt.Errorf("agentctl pick %s модели не назвал", id)
}

// taskGoal это путь файла цели от корня, когда шапка файла задачи несёт строку
// «Цель: ...». Разбор шапки общий с дашбордом и живёт в internal/taskform,
// пусто, когда строки нет или файла цели нет на месте.
func taskGoal(root, id string) string {
	key := taskform.TaskGoalKey(root, id)
	if key == "" {
		return ""
	}
	return filepath.Join("docs", "tasks", key+".md")
}

func guardHandoff(root, id string) error {
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return err
	}
	row := b.find(id)
	if row == nil || (row.Sect != "in-progress" && row.Sect != "check") || goalRow(row.Title) {
		return fmt.Errorf("строка %s больше не доступна конвейеру", id)
	}
	if row.Sect == "check" && acceptOf(row.Title) != acceptAgent {
		return fmt.Errorf("%s ждёт приёмки человеком", id)
	}
	arch, err := LoadArchive(archivePath(root))
	if err != nil {
		return err
	}
	if held := newEdges(root, b, arch).heldIDs(row); len(held) != 0 {
		return fmt.Errorf("%s держат %s", id, strings.Join(held, ", "))
	}
	return nil
}

// cmdRun исполняет заказ подъёма и отдаёт отчёт со ступенью и кодом выхода.
// При ошибке команда возвращает taskhead.CodeSetup.
func cmdRun(root, id string, o runOpts) (string, int, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", taskhead.CodeSetup, err
	}
	q, err := runRequest(root, home, id, o)
	if err != nil {
		return "", taskhead.CodeSetup, err
	}
	q.BoardRoot = uiBoardRoot(root)
	// Подбор модели нужен только при запуске нового клиента.
	id, harness := q.ID, q.Harness
	if q.Handoff != "" {
		q.HandoffGuard = func() error { return guardHandoff(root, id) }
	}
	q.Pick = func() (string, error) { return runPick(root, id, harness) }
	res, err := taskhead.Raise(q)
	if err != nil {
		return "", taskhead.CodeSetup, err
	}
	out := strings.Join(res.Lines, "\n")
	return out + "\n" + fmt.Sprintf("ступень: %s, код %d", res.Rung, res.Code) + "\n", res.Code, nil
}
