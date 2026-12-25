package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/taskstate"

	"github.com/dronrider/devkit/internal/subtoml"
)

// agentctl run это точка входа делегирования: печатается тот же вердикт, что у
// pick, а дальше работу забирает секция [delegate] харнеса назначения ступени.
// Дорог у неё две, и профиль вправе назвать обе: mode это спавн внутри своей
// сессии, command это подъём снаружи. Домашняя ступень идёт первой дорогой,
// уехавшая второй, потому что чужой спавн снаружи не дёрнуть.
// Дизайн в docs/lld/DK-033-universal-kit.md (раздел «Делегирование: agentctl
// run») и в docs/lld/DK-090-heterogeneous-ladder.md (раздел «Делегирование: run
// отдаёт работу харнесу назначения»).

const (
	harnessEnv  = "DEVKIT_HARNESS"
	runDepthEnv = "DEVKIT_RUN_DEPTH"
	runRoleEnv  = "DEVKIT_RUN_ROLE"
	// Вид сессии клиента: печатный режим и сессии SDK клиент метит сам, живому
	// окну достаётся cli или claude-vscode. Тем же признаком считает вид рубеж
	// синхронности (hooks/check-background.py), и второго определения
	// «headless» тут не заводится.
	entrypointEnv = "CLAUDE_CODE_ENTRYPOINT"
	// Код «делегировать нечем». Ненулевой сознательно: скрипт поверх run не
	// должен принять отказ за сделанную работу. Тройка, а не единица, чтобы
	// отличаться от ошибок самого run (нет задачи, битый профиль, вложенный
	// запуск), после которых делегирование даже не начиналось.
	codeNothingToDelegate = 3
)

// runDepthRefusal это ограничитель вложенности. Подпроцесс режима cli это
// полноценная сессия агента, она читает те же правила, а правила велят
// делегировать через run: без ограничителя выходит воронка из сессий, то есть
// потраченная подписка. Флага обхода нет сознательно, сценария, где воронка
// легальна, не придумано. Нечисловое значение переменной считается взведённым
// ограничителем: молча пропустить его хуже, чем отказать.
func runDepthRefusal(value, id string) error {
	v := strings.TrimSpace(value)
	if v == "" {
		return nil
	}
	if n, err := strconv.Atoi(v); err == nil && n < 1 {
		return nil
	}
	return fmt.Errorf("вложенное делегирование запрещено: эту сессию подняли через run (%s=%s), и делегировать дальше нельзя, иначе выйдет воронка сессий; задачу %s исполняй сам", runDepthEnv, v, id)
}

// sdkEntrypoints это значения, которыми клиент метит печатный режим и сессии
// SDK. Живое окно ставит cli или claude-vscode, и сюда они не попадают.
var sdkEntrypoints = []string{"sdk-cli", "sdk-ts", "sdk-py"}

// headlessWarning предупреждает про раздачу из сессии без окна. Подпроцесс
// живёт столько, сколько живёт зовущий, а ход сессии без окна кончается
// финальным текстом: делегат, работающий дольше потолка хода, обрывается на
// середине, и провал выходит тихим. Отказом это не делается: короткая ступень
// из такой сессии доезжает, и запрет отнял бы работающий случай. Пустая строка
// значит живое окно, там ребёнок конец хода переживает.
func headlessWarning(point, id string) string {
	for _, p := range sdkEntrypoints {
		if point != p {
			continue
		}
		return fmt.Sprintf("делегирование из сессии без окна (%s=%s): ход зовущего кончается финальным текстом, и подпроцесс длиннее потолка хода обрывается на середине, а работа остаётся незакоммиченной в дереве задачи; задачу %s раздают из живого окна, где делегат конец хода переживает", entrypointEnv, point, id)
	}
	return ""
}

// delegateReturn это возврат делегата словами. Из живого окна раздача уходит
// фоновым вызовом, и уведомление о его конце говорит только, что команда
// кончилась. Чем кончилась и чья подписка за неё заплатила, видно этой строкой.
func delegateReturn(id, harness string, code int, q *quotaSpec) string {
	s := fmt.Sprintf("делегат вернулся: задача %s, харнес %s, код выхода %d", id, harness, code)
	if q == nil {
		return s
	}
	return s + fmt.Sprintf("; расход посчитан подпиской %s, снимок %s", harness, q.Path)
}

func roleWord(role string) string {
	if role == roleReview {
		return "ревьювер"
	}
	return "исполнитель"
}

// stripFrontmatter отрезает frontmatter определения агента: подпроцессу едет
// тело, а поля frontmatter для чужого инструмента ничего не значат. Модель и
// effort из них не теряются, они уходят в команду плейсхолдерами.
func stripFrontmatter(text string) string {
	const fence = "---\n"
	if !strings.HasPrefix(text, fence) {
		return text
	}
	rest := text[len(fence):]
	i := strings.Index(rest, "\n"+fence)
	if i < 0 {
		return text
	}
	return strings.TrimLeft(rest[i+len(fence)+1:], "\n")
}

// agentPrompt собирает промпт подпроцесса: тело нейтрального определения агента
// плюс блок задачи. Ровно то, что диспетчер передаёт субагенту на харнесе со
// своим спавном, только собранное в один текст.
func agentPrompt(kit, role, effort, id, workdir string) (string, error) {
	path := filepath.Join(kit, "agents", role+"-"+effort+".md")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("определения агента %s нет (%v): маппинг такого effort не выдаёт, под override-строку определение заводится по месту, см. tools/agentctl/README.md, раздел «Определения субагентов»", path, err)
	}
	body := strings.TrimSpace(stripFrontmatter(string(data)))
	task := fmt.Sprintf("Задача %s, роль: %s. Рабочая директория: %s. Постановка в docs/tasks/%s.md, метаданные в строке доски.",
		id, roleWord(role), workdir, id)
	return body + "\n\n" + task, nil
}

// substituteCommand подставляет плейсхолдеры в шаблон команды. Подстановка идёт
// внутри элемента, а не по целому элементу: у CLI бывает и «--model={model}».
// Незнакомая фигурная скобка остаётся как есть: в аргументах чужого инструмента
// живут и JSON, и шаблоны его собственного языка, и отказывать из-за них run не
// вправе.
func substituteCommand(tmpl []string, vals map[string]string) []string {
	argv := make([]string, 0, len(tmpl))
	for _, a := range tmpl {
		for k, v := range vals {
			a = strings.ReplaceAll(a, "{"+k+"}", v)
		}
		argv = append(argv, a)
	}
	return argv
}

// refreshQuota освежает снимок квоты названного харнеса. Отдельной переменной
// ради тестов: настоящая работа поднимает клиента чужого инструмента, и в
// тестах ей делать нечего.
var refreshQuota = refreshQuotaDetached

// refreshExecutorQuota освежает снимок у харнеса-исполнителя, а не у активного:
// тратиться будет его подписка, и протухший снимок делает решение корректора
// слепым именно по ней. Освежать нечем (пустая [quota]) или снимок свежий,
// значит run молчит: про состояние снимка уже сказано вердиктом.
func refreshExecutorQuota(l *layers, harness string, now time.Time) {
	q := quotaSpecOf(l, harness)
	if q == nil {
		return
	}
	if s, err := q.read(); err == nil && !s.empty() && s.fresh(now) {
		return
	}
	refreshQuota(harness)
}

// Замок съёма остатка: тот же, что у SessionStart-хука (hooks/quota-refresh.sh).
// Держит он две вещи сразу. Первая: съём поднимает клиента, старт которого
// дёргает тот же хук, и без замка вышла бы воронка. Вторая: параллельные сессии
// не снимают панель наперегонки. Замок это директория, mkdir атомарен.
const refreshLockStale = 10 * time.Minute

func refreshLockPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".devkit", "quota-refresh.lock")
}

// takeRefreshLock берёт замок. Брошенный замок старше десяти минут снимается:
// весь цикл съёма укладывается в минуту, а сессия, умершая с замком в руке,
// иначе выключила бы освежение навсегда.
func takeRefreshLock(path string, now time.Time) bool {
	if fi, err := os.Stat(path); err == nil {
		if now.Sub(fi.ModTime()) < refreshLockStale {
			return false
		}
		os.Remove(path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false
	}
	return os.Mkdir(path, 0o755) == nil
}

// refreshQuotaDetached запускает отцепленный `agentctl quota refresh --if-stale`
// от имени названного харнеса и сразу возвращается: делегирование ждать съёма
// не должно, вердикт уже посчитан и напечатан, а свежий снимок нужен сессии
// подпроцесса и следующему запуску. Вывод остаётся в журнале рядом с замком,
// иначе про фоновую работу нельзя узнать вообще ничего.
func refreshQuotaDetached(harness string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	lock := refreshLockPath()
	if !takeRefreshLock(lock, timeNow()) {
		return
	}
	log, err := os.Create(filepath.Join(filepath.Dir(lock), "quota-refresh.log"))
	if err != nil {
		os.Remove(lock)
		return
	}
	cmd := exec.Command(exe, "quota", "refresh", "--if-stale")
	cmd.Env = append(os.Environ(), harnessEnv+"="+harness)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		log.Close()
		os.Remove(lock)
		return
	}
	go func() {
		cmd.Wait()
		log.Close()
		os.Remove(lock)
	}()
}

// harnessPairs достаёт пары окружения харнеса из машинного слоя. Пар нет,
// значит слоя про этот харнес нет вовсе: своим каталогом конфигурации он не
// поднимается, и команда идёт на подписке по умолчанию.
func harnessPairs(l *layers, name string) []envPair {
	if l == nil {
		return nil
	}
	if s := l.Setup[name]; s != nil {
		return s.Env
	}
	return nil
}

// harnessEnviron складывает окружение подпроцесса: унаследованное, пары
// харнеса, имя харнеса последним. Порядок значим, последнее значение
// побеждает: пара из машинного слоя перебивает унаследованное, а
// DEVKIT_HARNESS не перебивается ничем (имена с приставкой DEVKIT_ в env
// запрещены чтением машинного слоя, и вторым рубежом стоит эта очерёдность).
// Харнес ставится явно, потому что детект по переменным родителя в гнезде
// сессий неоднозначен по построению. Общая она у делегирования (run) и у
// запуска чужой команды (exec): подписка у них одна и та же, и собранная
// дважды она разъехалась бы на первой правке.
func harnessEnviron(base []string, pairs []envPair, harness string) []string {
	env := append([]string{}, base...)
	for _, p := range pairs {
		env = append(env, p.Name+"="+p.Value)
	}
	return append(env, harnessEnv+"="+harness)
}

// runChild гоняет собранную команду и разворачивает её исход в код выхода.
// Код подпроцесса проезжает наружу как есть; чем объявлена команда, говорит
// хвост what, он идёт в отказ «не поднялся».
func runChild(cmd *exec.Cmd, errw io.Writer, what string, started func(int)) (int, error) {
	err := cmd.Start()
	if err == nil {
		if started != nil {
			started(cmd.Process.Pid)
		}
		err = cmd.Wait()
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &ee):
		code := ee.ExitCode()
		if code < 0 {
			// Убитый сигналом подпроцесс кода выхода не имеет, а отдать наружу
			// минус единицу нельзя: она обернулась бы в 255 и читалась бы как
			// чужой код возврата.
			fmt.Fprintf(errw, "подпроцесс кончился сигналом (%v), наружу идёт код 1\n", ee)
			code = 1
		}
		return code, nil
	default:
		return 0, fmt.Errorf("подпроцесс %s не поднялся (%v); %s", cmd.Path, err, what)
	}
}

// cmdRun печатает вердикт и передаёт задачу харнесу из строки via.
// При запуске через команду профиля возвращает код подпроцесса. Полноту ревью
// конвейер проверяет по отчёту. При выдаче инструкции на запуск субагента
// код равен 0. Занятость задачи и отсутствие исполнителя дают код 3.
// При ошибке самого run команда завершается с кодом 1.
func cmdRun(root, id, role, goal, workdir, assignmentPath string, out, errw io.Writer) (int, error) {
	if os.Getenv(reviewAssignmentEnv) != "" {
		return 0, fmt.Errorf("помощник ревью не поднимает других исполнителей")
	}
	var helper reviewStore
	var assignment reviewAssignment
	helperMode := assignmentPath != ""
	if helperMode {
		if role != roleReview {
			return 0, fmt.Errorf("--assignment требует --role review")
		}
		var err error
		helper, assignment, err = openReviewAssignment(assignmentPath)
		if err != nil {
			return 0, err
		}
		if helper.id != id {
			return 0, fmt.Errorf("поручение относится к задаче %s, запрошена %s", helper.id, id)
		}
		if workdir == "" {
			workdir = helper.tree
		}
		resolved, err := filepath.EvalSymlinks(workdir)
		if err != nil {
			return 0, err
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return 0, err
		}
		if resolved != helper.tree {
			return 0, fmt.Errorf("поручение относится к дереву %s, запрошено %s", helper.tree, workdir)
		}
	}
	depth := os.Getenv(runDepthEnv)
	nestedReviewHelper := helperMode && depth == "1" &&
		os.Getenv(runRoleEnv) == roleReview && os.Getenv(taskEnv) == id
	if !nestedReviewHelper {
		if err := runDepthRefusal(depth, id); err != nil {
			return 0, err
		}
	}
	// The source itself can still be delegated for analysis. A different task
	// can be delegated from a groomer only after its add receipt is saved.
	if source := os.Getenv("DEVKIT_GROOM_SOURCE"); source != "" && !strings.EqualFold(strings.TrimSpace(source), strings.TrimSpace(id)) {
		if err := taskhead.GuardGroomRun(root, source, os.Getenv("DEVKIT_GROOM_MODE"), strings.ToUpper(strings.TrimSpace(id))); err != nil {
			return 0, err
		}
	}
	if workdir == "" {
		workdir = root
	}
	abs, err := filepath.Abs(workdir)
	if err != nil {
		return 0, err
	}
	workdir = abs
	if fi, err := os.Stat(workdir); err != nil || !fi.IsDir() {
		return 0, fmt.Errorf("рабочей директории %s нет: дерево задачи заводит shipctl start, а путь к нему run принимает флагом --workdir", workdir)
	}
	cloud, err := cloudForRoots(id, root, workdir)
	if err != nil {
		return 0, err
	}
	defer closeCloud(cloud)
	if err := draftmeta.GuardRecord(root, id); err != nil {
		return 0, err
	}
	if workdir != root {
		if err := draftmeta.GuardRecord(workdir, id); err != nil {
			return 0, err
		}
	}
	// Внешний исполнитель занимает задачу замком головы (DK-1692): пока он
	// работает с деревом, тик и дашборд получают отказ занятости, а не второго
	// исполнителя рядом. Run из живой головы замок не трогает: токен владельца
	// при нём, и задача уже занята своей головой.
	home, err := os.UserHomeDir()
	if err != nil {
		return 0, err
	}
	var hold *taskhead.DelegateHold
	if !helperMode {
		hold, err = taskhead.HoldForDelegate(home, id, os.Getenv(taskhead.LockFromEnv))
		if err != nil {
			if busy, ok := err.(*taskhead.BusyError); ok {
				fmt.Fprintf(errw, "%s: %s; второй исполнитель в то же дерево не поднимается, продолжает голова задачи\n", id, busy.Error())
				return taskhead.CodeBusy, nil
			}
			return 0, err
		}
		defer hold.Release()
	} else {
		root = helper.board
	}
	p, err := pickVerdict(root, id, role, goal)
	if err != nil {
		return 0, err
	}
	fmt.Fprintln(out, p.Text)
	v, hc := p.V, p.HC
	who := v.Via
	if who == "" || who == unmappedModel {
		fmt.Fprintf(errw, "делегировать нечем: уровень %s разворачивать нечем, исполнителя вердикт не назвал; разобраться: agentctl harness\n", v.Tier)
		return codeNothingToDelegate, nil
	}
	var prof *profile
	if hc.L != nil {
		prof = hc.L.Profiles[who]
	}
	if prof == nil {
		fmt.Fprintf(errw, "делегировать нечем: уровень %s назначен в %s, а профиля такого харнеса нет, и чем его поднимать, сказать некому; разобраться: agentctl harness\n", v.Tier, who)
		return codeNothingToDelegate, nil
	}
	del := prof.section("delegate")
	mode := del.Str("mode")
	tmpl := del.Arr("command")
	road := "cli"
	switch mode {
	case "native":
		if !hc.Models.away(v.Tier) {
			fmt.Fprintf(out, "делегирование: native (харнес %s, профиль %s)\n", who, prof.Path)
			if helperMode {
				if _, err := helper.prepare(assignment, false); err != nil {
					return 0, err
				}
				fmt.Fprintf(out, "спавнить помощника: модель %s, глубина %s, рабочая директория %s; вход из agentctl review-work prompt %q\n",
					v.Model, v.Effort, workdir, helper.jobPath(assignment.Review.Attempt))
			} else {
				fmt.Fprintf(out, "спавнить субагента: модель %s, определение %s-%s, рабочая директория %s, постановка docs/tasks/%s.md\n",
					v.Model, role, v.Effort, workdir, id)
			}
			return 0, nil
		}
		// Спавн внутри сессии уехавшей ступени не годится: дёрнуть его снаружи
		// нечем. Дорога у неё вторая, команда профиля, и профиль вправе назвать
		// обе сразу. Не назвал команды, значит наружу инструмент не выходит и
		// делегировать в него правда нечем.
		if len(tmpl) == 0 {
			fmt.Fprintf(errw, "делегировать нечем: ступень %s уезжает в %s, он делегирует режимом native, то есть спавном субагента внутри своей же сессии, а команды, которой его поднимают снаружи, профиль %s не назвал; либо вписать в него [delegate] command, либо сменить назначение уровня в %s, либо исполнять задачу сессией %s\n",
				v.Tier, who, prof.Path, machineConfigPath(), who)
			return codeNothingToDelegate, nil
		}
		road = "команда снаружи"
	case "none":
		fmt.Fprintf(errw, "делегировать нечем: харнес %s объявил delegate.mode = \"none\" (профиль %s), ни субагента, ни команды у него нет; задачу исполняет тот, кто это умеет\n", who, prof.Path)
		return codeNothingToDelegate, nil
	case "cli":
		if len(tmpl) == 0 {
			return 0, fmt.Errorf("профиль %s: [delegate] mode = \"cli\", а command пуст, поднимать нечего", prof.Path)
		}
	default:
		return 0, fmt.Errorf("профиль %s: [delegate] mode = %s, run такого режима не знает", prof.Path, subtoml.Quote(mode))
	}
	var prompt string
	delegateRole := role
	if helperMode {
		delegateRole = "review-assistant"
		prompt, err = reviewHelperPrompt(assignment)
	} else {
		prompt, err = agentPrompt(filepath.Dir(hc.L.Dir), role, v.Effort, id, workdir)
	}
	if err != nil {
		return 0, err
	}
	vals := map[string]string{
		"model": v.Model, "effort": v.Effort, "workdir": workdir, "prompt": prompt,
	}
	// Ход работы делегата виден в ленте раздавшего разговора, когда клиент
	// назначения принимает имя сессии снаружи: по этому имени run находит
	// транскрипт подпроцесса и кладёт его боковым журналом туда, где лента
	// ищет работы субагентов. Молчать про несобранный журнал нельзя: снаружи
	// он неотличим от работы, которая просто ещё не написала ни строчки.
	child, side := "", (*sideLog)(nil)
	if hasMark(tmpl, sessionMark) {
		child, err = newSessionID()
		if err != nil {
			return 0, err
		}
		vals["session"] = child
		parent := os.Getenv(parentSessionEnv)
		switch path := transcriptOf(journalHomes(hc.L), parent); {
		case path == "":
			fmt.Fprintf(errw, "ход работы в ленте не покажется: транскрипта раздавшего разговора не нашлось (%s=%s), и класть боковой журнал некуда\n", parentSessionEnv, quoteEmpty(parent))
		default:
			side, err = openSideLog(path, harnessHome(hc.L, who), child, delegateRole+"-"+v.Effort, sideAbout(id, role, who))
			if err != nil {
				fmt.Fprintf(errw, "ход работы в ленте не покажется: боковой журнал не завёлся (%v)\n", err)
			}
		}
	} else {
		fmt.Fprintf(errw, "ход работы в ленте не покажется: профиль %s не назвал %s в [delegate] command, и как зовут сессию подпроцесса, узнать нечем\n", prof.Path, sessionMark)
	}
	checkCodex := del.Str("preflight") == "codex-workspace"
	if del.Str("preflight") != "" && !checkCodex {
		return 0, fmt.Errorf("неизвестный предполёт в %s: %s", prof.Path, del.Str("preflight"))
	}
	if checkCodex {
		vals["prompt"] += "\nПлан этого запуска уже адресован. Используй agentctl plan без --sid и --label."
	}
	argv := substituteCommand(tmpl, vals)
	refreshExecutorQuota(hc.L, who, timeNow())
	// Пары из env харнеса назначения: ими подпроцесс получает свой каталог
	// конфигурации (CLAUDE_CONFIG_DIR у второй подписки), а через него base URL и
	// токен. Имена печатаются, значения нет: в env кладут и токены, а вывод run
	// уезжает в логи и в контекст диспетчера.
	pairs := harnessPairs(hc.L, who)
	tail := ""
	if len(pairs) > 0 {
		tail = ", окружение: " + strings.Join(envNames(pairs), ", ")
	}
	fmt.Fprintf(out, "делегирование: %s (харнес %s, профиль %s), подпроцесс %s в %s%s\n", road, who, prof.Path, argv[0], workdir, tail)
	if w := headlessWarning(os.Getenv(entrypointEnv), id); w != "" {
		fmt.Fprintln(errw, w)
	}
	if side != nil {
		fmt.Fprintf(out, "ход работы едет в ленту разговора %s, боковой журнал %s\n", os.Getenv(parentSessionEnv), side.path)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.ExtraFiles = cloudFiles(cloud)
	cmd.Dir = workdir
	// Ограничитель вложенности идёт после общей сборки окружения: делегированная
	// сессия делегировать дальше не вправе, иначе выйдет воронка сессий. Рядом
	// едет имя раздавшего разговора: своего реестра у делегата нет, и чью
	// работу он делает, сказать может только тот, кто его поднял.
	cmd.Env = append(harnessEnviron(os.Environ(), pairs, who), runDepthEnv+"=1", runRoleEnv+"="+delegateRole)
	if helperMode {
		cmd.Env = append(cmd.Env, reviewAssignmentEnv+"="+helper.jobPath(assignment.Review.Attempt))
	}
	// Заказ поднявшего сессию у делегата свой. Задача это та, которую ему
	// отдали, а tmux-сессии у подпроцесса нет вовсе, и унаследованные значения
	// записали бы его в реестр машины чужой работой.
	cmd.Env = append(cmd.Env, taskEnv+"="+id, tmuxEnv+"=", hiddenEnv+"=1")
	// Владелец замка задачи для делегата: свой pid, когда run держит замок
	// сам, и владельца головы, когда run идёт внутри неё.
	if owner := taskhead.Owner(taskhead.LockPath(home, id)); owner > 0 {
		cmd.Env = append(cmd.Env, taskhead.LockFromEnv+"="+strconv.Itoa(owner))
	}
	if sid := os.Getenv(parentSessionEnv); sid != "" {
		cmd.Env = append(cmd.Env, parentEnv+"="+sid)
	}
	if checkCodex {
		if err := codexDelegateCheck(cmd, id, delegateRole, home); err != nil {
			return 0, err
		}
	}
	cmd.Stdout, cmd.Stderr = out, errw
	if side != nil {
		stop := make(chan struct{})
		go side.follow(stop)
		defer func() {
			close(stop)
			side.finish(timeNow())
		}()
	}
	if helperMode {
		if _, err := helper.prepare(assignment, true); err != nil {
			return 0, err
		}
		code, childErr := runChild(cmd, errw, "команду объявляет [delegate] command профиля "+prof.Path, nil)
		reason := fmt.Sprintf("подпроцесс завершился, код %d", code)
		if childErr != nil {
			reason = childErr.Error()
		}
		finishErr := helper.finish(assignment, reason)
		if finishErr == nil {
			fmt.Fprintf(out, "Поручение %s: %s. Состояние: agentctl review-work resume %s --owner %s\n",
				assignment.Review.Attempt, reason, id, assignment.Assignment.Owner)
		}
		return code, errors.Join(childErr, finishErr)
	}
	// Подпроцесс это работа, которую поднимает сам run, и этап под неё
	// открывает он же: хука спавна на этой дороге нет. Без файла задачи этап
	// не открыть, и об этом говорится вслух, а делегирование идёт.
	main := stage.MainRoot(root)
	work := ""
	if hold != nil && os.Getenv("DEVKIT_GROOM_SOURCE") == "" {
		work, err = newSessionID()
		if err != nil {
			return 0, err
		}
	}
	kind, serr := openVerdictStageWork(root, id, role, p.Note, work, timeNow())
	if serr != nil {
		fmt.Fprintf(errw, "этап не отмечен: %v\n", serr)
		work = ""
	}
	if work != "" {
		rec, err := stage.Load(stage.Path(home, main, id))
		if err != nil {
			return 0, err
		}
		h := taskstate.Handoff{Work: work, Kind: kind, Round: rec.Round(kind), Tree: workdir,
			Harness: who, App: prof.section("hooks").Str("protocol") == taskhead.CodexAppProtocol}
		if err := taskstate.RegisterHandoff(home, main, id, h); err != nil {
			_, _ = stage.CloseWork(home, main, id, kind, work, timeNow(), "")
			return 0, fmt.Errorf("передача %s не записана: %w", work, err)
		}
		fmt.Fprintf(out, "передача %s сохранена для задачи %s, этап %s, круг %d\n", work, id, kind, h.Round)
	}
	var started func(int)
	if work != "" && kind == stage.Review {
		started = func(pid int) {
			if err := taskstate.RecordHandoffWorker(home, main, id, work, pid); err != nil {
				fmt.Fprintf(errw, "процесс ревью %s не записан: %v\n", work, err)
			}
		}
	}
	code, err := runChild(cmd, errw, "команду объявляет [delegate] command профиля "+prof.Path, started)
	if work != "" {
		resultCode := code
		if err != nil {
			resultCode = 1
		}
		result := taskstate.HandoffReturn{Code: &resultCode}
		if resultCode != 0 {
			var baselineErr error
			result.Baseline, baselineErr = taskhead.HandoffBaseline(main, workdir, id)
			if baselineErr != nil {
				fmt.Fprintf(errw, "состояние ветки работы %s не прочитано: %v\n", work, baselineErr)
			}
		}
		if saveErr := taskstate.ReturnHandoff(home, main, id, work, result); saveErr != nil {
			return code, errors.Join(err, fmt.Errorf("возврат работы %s не записан: %w", work, saveErr))
		}
		fmt.Fprintf(out, "возврат работы %s записан, код %d\n", work, resultCode)
	}
	if kind != "" {
		if _, closeErr := stage.CloseWork(home, main, id, kind, work, timeNow(), ""); closeErr != nil {
			fmt.Fprintf(errw, "этап не закрыт: %v\n", closeErr)
		}
	}
	if err != nil {
		return 0, err
	}
	fmt.Fprintln(out, delegateReturn(id, who, code, quotaSpecOf(hc.L, who)))
	return code, nil
}

// hasMark говорит, назван ли плейсхолдер в шаблоне команды. Подстановка идёт
// внутри элемента, поэтому и признак ищется внутри.
func hasMark(tmpl []string, mark string) bool {
	for _, a := range tmpl {
		if strings.Contains(a, mark) {
			return true
		}
	}
	return false
}

// quoteEmpty подставляет прочерк пустому значению: строка отказа с висящим
// «=» читается опечаткой, а не пустой переменной.
func quoteEmpty(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

const codexDelegateProbeTimeout = 15 * time.Second

// codexDelegateCheck runs the service operations before any prompt reaches a model.
// Profile options before "exec" are common to both Codex commands.
func codexDelegateCheck(model *exec.Cmd, id, role, home string) error {
	i := len(model.Args) - 2
	if i < 1 || model.Args[i] != "exec" {
		return fmt.Errorf("предполёт Codex: параметры профиля должны предшествовать exec {prompt}")
	}
	nonce, err := newSessionID()
	if err != nil {
		return err
	}
	sid := nonce
	if parent, err := planResolve(home, "", "", os.Getenv); err == nil {
		sid = parent.sid
	}
	label := strings.ToLower(id) + "-" + role + "-" + nonce[:8]
	addr, err := planResolve(home, sid, label, os.Getenv)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(planDir(home), 0755); err != nil {
		return fmt.Errorf("agentctl plan set в %s: %w", planDir(home), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), codexDelegateProbeTimeout)
	defer cancel()
	options := model.Args[1:i]
	configuredRoots, err := codexConfiguredRoots(ctx, model, options)
	if err != nil {
		return fmt.Errorf("предполёт Codex в %s, config/read: %w", model.Dir, err)
	}
	// The CLI override replaces the list. Preserve the resolved profile roots
	// and add only the two paths needed for atomic writes to this plan.
	roots, err := json.Marshal(append(configuredRoots, addr.file, addr.file+".tmp"))
	if err != nil {
		return err
	}
	model.Args = slices.Insert(model.Args, i, "-c", "sandbox_workspace_write.writable_roots="+string(roots))
	i += 2
	model.Env = append(model.Env, delegatePlanSID+"="+sid, planEnvLabel+"="+label)
	agentctl, err := os.Executable()
	if err != nil {
		return err
	}
	args := append(slices.Clone(model.Args[1:i]), "sandbox", "--", agentctl, "delegate-check", id, role)
	probe := codexProbeCommand(ctx, model, args...)
	probe.ExtraFiles = model.ExtraFiles
	if output, err := probe.CombinedOutput(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("предполёт Codex в %s: проверка служебных операций не завершилась за %s: %w", model.Dir, codexDelegateProbeTimeout, ctx.Err())
		}
		return fmt.Errorf("предполёт Codex в %s: %w: %s", model.Dir, err, strings.TrimSpace(string(output)))
	}
	return nil
}

// codexProbeCommand uses the same local Codex executable, environment and tree
// as the delegate. The deadline covers its children and output pipes.
func codexProbeCommand(ctx context.Context, model *exec.Cmd, args ...string) *exec.Cmd {
	probe := exec.CommandContext(ctx, model.Path, args...)
	probe.Dir, probe.Env = model.Dir, model.Env
	// The sandbox runs the probe as a child. Stop the group so a blocked
	// child cannot survive the deadline while holding a service lock.
	probe.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	probe.Cancel = func() error {
		err := syscall.Kill(-probe.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	// An escaped descendant may still hold the output pipes open.
	probe.WaitDelay = time.Second
	return probe
}

func checkDelegateWrites(root, id, role string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if os.Getenv(delegatePlanSID) == "" || os.Getenv(planEnvLabel) == "" {
		return fmt.Errorf("не задан адрес пробного плана делегата")
	}
	addr, err := planResolve(home, "", "", os.Getenv)
	if err != nil {
		return err
	}
	file := addr.file
	for _, path := range []string{file, file + ".tmp"} {
		if _, err := os.Lstat(path); err == nil || !os.IsNotExist(err) {
			return fmt.Errorf("agentctl plan set: пробный адрес %s занят или недоступен", path)
		}
	}
	defer os.Remove(file + ".tmp")
	if err := planWrite(file, planFile{}); err != nil {
		return fmt.Errorf("agentctl plan set в %s: %w", planDir(home), err)
	}
	if err := os.Remove(file); err != nil {
		return fmt.Errorf("удалить пробный план %s: %w", file, err)
	}
	if err := draftmeta.GuardRecord(root, id); err != nil {
		return fmt.Errorf("taskctl guard %s: %w", id, err)
	}
	switch role {
	case "review":
		if err := checkDelegateReview(root, id); err != nil {
			return fmt.Errorf("taskctl review %s: %w", id, err)
		}
	case "review-assistant":
		dir := filepath.Join(root, reviewWorkDir, id)
		f, err := os.CreateTemp(dir, ".delegate-probe-*")
		if err != nil {
			return fmt.Errorf("предполёт записи ответа помощника в %s: %w", dir, err)
		}
		return errors.Join(f.Close(), os.Remove(f.Name()))
	}
	return nil
}

func checkDelegateReview(root, id string) error {
	lock, err := drafttx.AcquireWorktree(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	dir := filepath.Join(root, "docs", "tasks")
	for _, suffix := range []string{".md", ".review-audit.json"} {
		file, err := os.OpenFile(filepath.Join(dir, id+suffix), os.O_WRONLY, 0)
		if os.IsNotExist(err) && suffix == ".review-audit.json" {
			continue
		}
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	// A new audit and an atomic replacement both require a directory entry.
	tmp, err := os.CreateTemp(dir, ".review-check-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	return tmp.Close()
}
