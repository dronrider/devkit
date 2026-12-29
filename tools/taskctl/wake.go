package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/uigate"
)

// Обход ждущих (DK-932). Строка ждёт соседа причиной Blocked с машинным
// разрядом «слияние: <ID>» либо «закрытие: <ID>». Событие, которое снимает
// ожидание, случается в `shipctl merge` и `taskctl close`, и обе команды в конце
// зовут этот хвост. Тик сторожка зовёт его же командой `taskctl wake` и добирает
// то, что мимо них проехало: слияние и закрытие руками, упавший хвост, событие
// до выката утилиты. Правило совпадения одно на троих, это condMet.
//
// Совпавшая строка выходит в секцию возврата (In progress, либо запомненная
// секция вопроса) и поднимается лестницей `taskctl run`
// (DK-931). Порядок ходов тот же, что был у пробуждения вопросом в дашборде:
// всё, чем подъём может отказать надолго, спрашивается предполётом до снятия
// парковки. Отказ предполёта оставляет строку в Blocked, и следующий обход
// повторит заход.

const (
	classMerge = "слияние"
	classClose = "закрытие"
	classAsk   = "вопрос"
)

// waitClasses это разряды ожидания соседа. Причина пишется «<разряд>: <ID> ...»,
// дальше ID может идти проза.
var waitClasses = []string{classMerge, classClose}

// waitCond это ожидание соседа, разобранное из причины парковки.
type waitCond struct{ Class, Dep string }

// parseWaitCond разбирает причину парковки. Второй возврат говорит, что причина
// начата разрядом ожидания соседа. Ошибка значит, что разряд назван, а ID
// предпосылки первым словом за ним нет.
func parseWaitCond(reason string) (waitCond, bool, error) {
	for _, c := range waitClasses {
		rest, ok := strings.CutPrefix(reason, c+":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		dep := ""
		if len(f) > 0 {
			dep = strings.TrimRight(f[0], ",.;")
		}
		if !touchIDRe.MatchString(dep) {
			return waitCond{}, true, fmt.Errorf("разряд «%s:» ждёт ID предпосылки первым словом («%s: DK-123 ...»): по нему обход ждущих узнаёт событие", c, c)
		}
		return waitCond{Class: c, Dep: strings.ToUpper(dep)}, true, nil
	}
	return waitCond{}, false, nil
}

// condMet это правило совпадения, одно на close, merge и тик. Закрытие это
// строка предпосылки в архиве доски. Слияние это признак «слита» из
// internal/merged (DK-930): работа задачи лежит в main и не откачена, тот же
// ответ, что у `agentctl wait`. Статус строки предпосылки тут не спрашивается:
// поездное слияние оставляет её в In progress, а код уже в main. Второй возврат
// это слова события для отчёта и журнала.
func condMet(root string, arch *Archive, c waitCond) (bool, string, error) {
	switch c.Class {
	case classClose:
		if arch != nil && arch.has(c.Dep) {
			return true, c.Dep + " закрыта", nil
		}
		main, _ := merged.Main(root)
		ok, err := merged.Closed(root, main, c.Dep)
		if err != nil {
			return false, "", err
		}
		if ok {
			return true, c.Dep + " закрыта", nil
		}
		return false, c.Dep + " не закрыта", nil
	case classMerge:
		main, err := merged.Main(root)
		if err != nil {
			return false, "", err
		}
		v, err := merged.Task(root, main, c.Dep)
		if err != nil {
			return false, "", err
		}
		return v.Merged, v.Said(c.Dep), nil
	}
	return false, "", fmt.Errorf("разряд %q обходу не знаком", c.Class)
}

// checkWaitReason держит разряды ожидания соседа на парковке: ID предпосылки
// назван, это не сама строка, он есть на доске или в архиве, и событие ещё не
// случилось. Иначе строка спала бы в Blocked, дожидаясь того, что не придёт
// либо уже прошло.
func checkWaitReason(b *Board, root, id, reason string) error {
	c, ok, err := parseWaitCond(reason)
	if !ok || err != nil {
		return err
	}
	if strings.EqualFold(c.Dep, id) {
		return fmt.Errorf("%s ждёт сама себя: разряд «%s:» называет предпосылку, соседнюю задачу", id, c.Class)
	}
	arch, err := LoadArchive(archivePath(root))
	if err != nil {
		return err
	}
	if b.find(c.Dep) == nil && !arch.has(c.Dep) {
		return fmt.Errorf("%s нет ни на доске, ни в архиве: событие «%s: %s» не случится", c.Dep, c.Class, c.Dep)
	}
	// Спросить признак не вышло (нет git, нет main): парковку это не держит,
	// тот же вопрос задаст обход.
	var met bool
	var said string
	var probeErr error
	if err := cliReadOutside(root, func() error { met, said, probeErr = condMet(root, arch, c); return nil }); err != nil {
		return err
	}
	if probeErr == nil && met {
		return fmt.Errorf("событие уже случилось (%s): ждать нечего, работа продолжается без парковки", said)
	}
	return nil
}

// waiter это строка, которую обход ведёт к подъёму. Met говорит, что событие
// случилось, Said это его слова для отчёта и журнала.
type waiter struct {
	ID, Class, Dep, Said string
	Met                  bool
	rowLine, rowSection  string
	verifyEvent          bool
}

// waiterSource отдаёт ждущих своего вида и строки отчёта про тех, чьё событие
// спросить не вышло.
type waiterSource func(root string, b *Board, arch *Archive) ([]waiter, []string)

// waiterSources это перечень источников обхода. Их два: припаркованная строка,
// ждущая соседа, и взведённая строка Backlog (DK-934). Close, merge и тик зовут
// обход одинаково и получают оба источника без правки своих вызовов.
var waiterSources = []waiterSource{parkedWaiters, armedWaiters}

// parkedWaiters это строки Blocked с разрядом ожидания соседа.
func parkedWaiters(root string, b *Board, arch *Archive) ([]waiter, []string) {
	var out []waiter
	var notes []string
	for _, r := range b.Rows {
		if r.Sect != SectBlocked {
			continue
		}
		_, _, _, _, _, _, _, _, _, _, blockSuf := splitTitle(r.Title)
		c, ok, err := parseWaitCond(blockReason(blockSuf))
		if !ok {
			continue
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s: %v", r.ID, err))
			continue
		}
		met, said, err := condMet(root, arch, c)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s ждёт «%s: %s», а спросить событие не вышло: %v", r.ID, c.Class, c.Dep, err))
			continue
		}
		out = append(out, waiter{ID: r.ID, Class: c.Class, Dep: c.Dep, Said: said, Met: met})
	}
	return out, notes
}

// wakeOpts это режим обхода. commit и push про коммит перевода строки, hidden
// метит голову, поднятую без человека (DK-847), quiet гасит отчёт, когда будить
// некого.
type wakeOpts struct {
	start                                    string
	commit, push, hidden, quiet, cleanCommit bool
}

// raiseHead поднимает голову строки лестницей `taskctl run`. Тесты подменяют её
// вместе с wakePreflight: настоящая лестница дотянулась бы до tmux и клиента
// машины.
var raiseHead = func(root, id string, o runOpts) (string, int, error) {
	return cmdRun(root, id, o)
}

// wakePreflight отвечает, есть ли чем поднять голову, до снятия парковки.
var wakePreflight = func(root, id string, o runOpts) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	q, err := runRequest(root, home, id, o)
	if err != nil {
		return err
	}
	return taskhead.Preflight(q)
}

// cause это событие словами: разряд, предпосылка и ответ признака. У взвода
// предпосылка не одна, и слова приходят готовыми от источника.
func (w waiter) cause() string {
	if w.Class == classArm {
		return "взведена, " + w.Said
	}
	if w.Dep != "" {
		return fmt.Sprintf("ждала «%s: %s», %s", w.Class, w.Dep, w.Said)
	}
	return w.Said
}

// wakeFrom говорит, откуда обход поднимает строку. Ждущую соседа он берёт из
// Blocked и In progress, взведённую из Backlog: согласие человека на старт
// живёт только там, а начатой строке взвод уже не нужен.
func wakeFrom(class, sect string) bool {
	if class == classArm {
		return sect == SectBacklog
	}
	return sect == SectBlocked || sect == SectInProgress
}

// wakeWords это хвост сообщения коммита доски: взведённая строка не будится, а
// стартует, и в истории доски это видно словами.
func wakeWords(class string) string {
	if class == classArm {
		return "стартует по взводу"
	}
	return "разбужена обходом ждущих"
}

// wakeRow проверяет допуск, снимает вопрос, возвращает строку и поднимает голову.
// bool подтверждает, что подъём обработан или уже не нужен. Ошибка запуска
// может прийти после успешного перевода строки.
func wakeRow(root string, w waiter, o wakeOpts) (string, bool) {
	cliWorktreeRoot = root
	cliIsLinkedWorktree = linkedWorktree(root)
	cliMainRoot = stage.MainRoot(root)
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return fmt.Sprintf("%s: %v", w.ID, err), false
	}
	cliTx = lock
	defer func() {
		if cliTx != nil {
			cliFinishDraftLock(false)
		}
	}()
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return fmt.Sprintf("%s: доска не прочиталась: %v", w.ID, err), false
	}
	row := b.find(w.ID)
	if row == nil {
		return w.ID + ": строки нет на доске", false
	}
	if w.rowLine != "" && (row.Sect != w.rowSection || b.Lines[row.LineIdx] != w.rowLine) {
		return w.ID + ": строка изменилась после выбора, повторите обход", false
	}
	// После прерванной публикации строка уже могла сменить секцию.
	// Без исходного снимка нельзя снять вопрос или подтвердить успех.
	if o.cleanCommit && w.Class != classAsk {
		asks, err := captureWakeAsks(root, w.ID)
		if err != nil {
			return fmt.Sprintf("%s: вопрос не прочитан: %v", w.ID, err), false
		}
		for _, ask := range asks {
			if ask.info != nil {
				return fmt.Sprintf("%s: в %s остался вопрос, строка в %s. Сверьте вопрос, git status и git log -1 перед продолжением", w.ID, ask.tree, row.Sect), false
			}
		}
	}
	if !wakeFrom(w.Class, row.Sect) {
		return fmt.Sprintf("%s: подъём не нужен, строка в %s", w.ID, row.Sect), true
	}
	ro := runOpts{hidden: o.hidden}
	// У цели своя оболочка, и ожидание она переживает сама: парковку снять
	// надо, а голову задачи поверх цикла поднимать нельзя.
	goal := goalRow(row.Title)
	var arch *Archive
	if w.verifyEvent {
		arch, err = LoadArchive(archivePath(root))
		if err != nil {
			return fmt.Sprintf("%s: архив не прочитан: %v", w.ID, err), false
		}
	}
	var asks []wakeAskSnapshot
	if w.Class == classAsk {
		asks, err = captureWakeAsks(root, w.ID)
		if err != nil {
			return fmt.Sprintf("%s: вопрос не прочитан: %v", w.ID, err), false
		}
	}
	if !goal || w.verifyEvent {
		err = cliReadOutside(root, func() error {
			if w.verifyEvent {
				switch w.Class {
				case classClose, classMerge:
					met, _, err := condMet(root, arch, waitCond{Class: w.Class, Dep: w.Dep})
					if err != nil {
						return err
					}
					if !met {
						return fmt.Errorf("событие предпосылки больше не выполнено")
					}
				case classArm:
					if err := armStillReady(root, b, arch, row); err != nil {
						return err
					}
				}
			}
			if !goal {
				return wakePreflight(root, w.ID, ro)
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, errDraftChanged) {
				err = uigate.SnapshotChanged(w.ID, err).Refusal()
			}
			return fmt.Sprintf("%s: %s, а голову поднять нечем, строка стоит в %s: %v", w.ID, w.cause(), row.Sect, err), false
		}
	}
	// Владелец замка может ещё не появиться в списке работ. Если снять
	// взвод сейчас, после освобождения замка следующий обход пропустит строку.
	if w.Class == classArm && !goal {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Sprintf("%s: не проверить замок задачи: %v", w.ID, err), false
		}
		if taskhead.Busy(taskhead.LockPath(home, w.ID)) {
			return w.ID + ": замок задачи занят, взвод сохранён до следующего обхода", false
		}
	}
	// Секция возврата читается до снятия признака: он один несёт, откуда
	// строку увели парковкой вопроса (DK-839). Старый признак без секции
	// возвращает строку в In progress, как и было.
	to := SectInProgress
	var beforeWrite func() error
	if w.Class == classAsk {
		if a, ok := chat.ParseAsk(string(asks[0].raw)); ok && a.From != "" {
			to = a.From
		}
		beforeWrite = func() error {
			// При записи снимка вопрос нужен до конца публикации.
			if err := updateWakeAsks(w.ID, asks, !o.cleanCommit); err != nil {
				return fmt.Errorf("вопрос изменился при подъёме: %w", err)
			}
			return nil
		}
	}
	if row.Sect != to {
		var commit CommitOpts
		if o.commit {
			commit = CommitOpts{Msg: fmt.Sprintf("docs(tasks): %s %s", w.ID, wakeWords(w.Class)), Push: o.push, cleanCommit: o.cleanCommit}
		}
		if _, err := moveTask(root, w.ID, to, "", commit, moveContext{start: o.start, beforeWrite: beforeWrite}); err != nil {
			return fmt.Sprintf("%s: %s, а строка из %s не вышла: %v", w.ID, w.cause(), row.Sect, err), false
		}
	} else {
		if to == SectInProgress && !goal {
			if err := checkUIWork(root, o.start, w.ID); err != nil {
				return fmt.Sprintf("%s: %s, строка остаётся в %s: %v", w.ID, w.cause(), to, err), false
			}
		}
		if beforeWrite != nil {
			if err := beforeWrite(); err != nil {
				return fmt.Sprintf("%s: %v", w.ID, err), false
			}
		}
	}
	tail, err := cliFinishDraftLock(true)
	if err != nil {
		return fmt.Sprintf("%s: %v", w.ID, err), false
	}

	if o.cleanCommit && w.Class == classAsk {
		if err := dropWakeAsks(w.ID, asks); err != nil {
			return fmt.Sprintf("%s: строка в %s%s. Вопрос не снят: %v", w.ID, to, tail, err), false
		}
	}

	if goal {
		logWake(root, w, 0)
		return fmt.Sprintf("%s: %s, строка в %s; голову не поднимаю, это цель: её цикл переживает ожидание сам%s", w.ID, w.cause(), to, tail), true
	}
	// Голова поднимается только у продолжаемой работы. Строка, вернувшаяся в
	// Backlog, не начата, и конвейер её не трогает: подъём работал бы
	// неначатой строкой, и её мог взять второй потребитель (DK-839,
	// замечание 1). Check ждёт приёмки, а не прохода.
	if to == SectBacklog || to == SectCheck {
		logWake(root, w, 0)
		why := "строка не начата"
		if to == SectCheck {
			why = "строка ждёт приёмки"
		}
		return fmt.Sprintf("%s: %s, строка в %s; голову не поднимаю: %s%s", w.ID, w.cause(), to, why, tail), true
	}
	out, code, err := raiseHead(root, w.ID, ro)
	logWake(root, w, code)
	said := strings.Join(strings.Fields(strings.ReplaceAll(strings.TrimSpace(out), "\n", "; ")), " ")
	if err != nil {
		return fmt.Sprintf("%s: %s, строка в %s, а подъём отказал: %v", w.ID, w.cause(), to, err), false
	}
	return fmt.Sprintf("%s: %s, строка в %s; %s%s", w.ID, w.cause(), to, said, tail), true
}

type wakeAskSnapshot struct {
	tree string
	raw  []byte
	info os.FileInfo
}

func readWakeAsk(tree, name string) (wakeAskSnapshot, error) {
	snapshot := wakeAskSnapshot{tree: tree}
	file, err := os.Open(chat.AskPath(tree, name))
	if os.IsNotExist(err) {
		return snapshot, nil
	}
	if err != nil {
		return snapshot, err
	}
	defer file.Close()
	snapshot.info, err = file.Stat()
	if err != nil {
		return snapshot, err
	}
	snapshot.raw, err = io.ReadAll(file)
	return snapshot, err
}

func captureWakeAsks(root, id string) ([]wakeAskSnapshot, error) {
	top := filepath.Clean(taskMainRoot(root))
	tree := filepath.Join(filepath.Dir(top), filepath.Base(top)+"-"+strings.ToLower(id))
	name := chat.TaskName(id)
	var out []wakeAskSnapshot
	for _, dir := range []string{top, tree} {
		snapshot, err := readWakeAsk(dir, name)
		if err != nil {
			return nil, err
		}
		if snapshot.info != nil {
			if _, ok := chat.ParseAsk(string(snapshot.raw)); !ok {
				return nil, fmt.Errorf("не удалось точно прочитать вопрос в %s", dir)
			}
		}
		out = append(out, snapshot)
	}
	return out, nil
}

func dropWakeAsks(id string, asks []wakeAskSnapshot) error {
	return updateWakeAsks(id, asks, true)
}

func updateWakeAsks(id string, asks []wakeAskSnapshot, remove bool) error {
	name := chat.TaskName(id)
	var locks []*os.File
	defer func() {
		for _, lock := range locks {
			lock.Close()
		}
	}()
	for _, a := range asks {
		if _, err := os.Stat(chat.Root(a.tree)); os.IsNotExist(err) && a.raw == nil {
			continue
		} else if err != nil {
			return err
		}
		lock, err := os.OpenFile(filepath.Join(chat.Root(a.tree), name+chat.LockSuffix), os.O_CREATE|os.O_RDWR, 0644)
		if err != nil {
			return err
		}
		locks = append(locks, lock)
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return fmt.Errorf("вопрос занят: %w", err)
		}
	}
	for _, a := range asks {
		current, err := readWakeAsk(a.tree, name)
		if err != nil {
			return err
		}
		if (current.info == nil) != (a.info == nil) || !bytes.Equal(current.raw, a.raw) ||
			(a.info != nil && !os.SameFile(current.info, a.info)) {
			return fmt.Errorf("признак изменён в %s", a.tree)
		}
	}
	if !remove {
		return nil
	}
	for _, a := range asks {
		if a.raw == nil {
			continue
		}
		err := os.Remove(chat.AskPath(a.tree, name))
		if err != nil {
			return err
		}
	}
	return nil
}

// logWake пишет подъём в журнал .devkit/log проекта: разряд и ID предпосылки
// стоят в ячейке команды, код это код лестницы подъёма.
func logWake(root string, w waiter, code int) {
	what := "wake " + w.ID + " " + w.Class
	if w.Dep != "" {
		what += ": " + w.Dep
	}
	logLine(root, what, code)
}

// namedWaiter собирает подъём по названному ID: строка в Blocked с любой
// причиной либо уже в In progress. Разряд берётся из причины для журнала.
func namedWaiter(b *Board, id string) waiter {
	id = strings.ToUpper(strings.TrimSpace(id))
	w := waiter{ID: id, Class: "назван", Said: "подъём по названному ID", Met: true}
	row := b.find(id)
	if row == nil {
		return w
	}
	if row.Sect == SectBacklog && armed(row.Title) {
		w.Class, w.Said = classArm, "подъём по названному ID"
		return w
	}
	_, _, _, _, _, _, _, _, _, _, blockSuf := splitTitle(row.Title)
	reason := blockReason(blockSuf)
	if c, ok, err := parseWaitCond(reason); ok && err == nil {
		w.Class, w.Dep = c.Class, c.Dep
		return w
	}
	for _, p := range parkPrefixes {
		if strings.HasPrefix(reason, p+":") {
			w.Class = p
		}
	}
	if w.Class == classAsk {
		w.Said = "ответ человека лежит во входе"
	}
	return w
}

// cmdWake это обход ждущих. Без ID идут источники обхода, и поднимаются только
// строки, чьё событие случилось. С ID поднимаются названные строки: так тик
// будит вопрос, ответ на который лежит во входе (правило ответа живёт в
// сторожке, он читает вход разговора). Второй возврат это признак, что
// какая-то строка осталась стоять.
func cmdWake(root string, ids []string, o wakeOpts) (string, bool, error) {
	if o.cleanCommit && (!o.commit || o.push) {
		return "", false, fmt.Errorf("--clean-commit требует локальных коммитов")
	}
	if o.push && !o.commit {
		return "", false, fmt.Errorf("--push без коммита не имеет смысла")
	}
	if err := boardGuard(root, "wake"); err != nil {
		return "", false, err
	}
	main := stage.MainRoot(root)
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", false, err
	}
	defer func() {
		if lock != nil {
			lock.Close()
		}
	}()
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", false, err
	}
	arch, err := LoadArchive(archivePath(root))
	if err != nil {
		return "", false, err
	}
	var todo []waiter
	var lines []string
	waiting := 0
	if len(ids) == 0 {
		// Событие соседа будит строку без человека в окне.
		o.hidden = true
		var effects []func() string
		armSelectionEffects = &effects
		lock, err = draftReadOutside(root, main, lock, func() error {
			for _, src := range waiterSources {
				got, notes := src(root, b, arch)
				lines = append(lines, notes...)
				for _, w := range got {
					waiting++
					if w.Met {
						w.verifyEvent = true
						todo = append(todo, w)
					}
				}
			}
			return nil
		})
		armSelectionEffects = nil
		if err != nil {
			return "", false, err
		}
		cliTx = lock
		for _, effect := range effects {
			if note := effect(); note != "" {
				lines = append(lines, note)
			}
		}
		tail, finishErr := cliFinishDraftLock(true)
		lock = nil
		if finishErr != nil {
			return "", false, finishErr
		}
		if tail != "" {
			lines = append(lines, tail)
		}
		lock, err = drafttx.Acquire(root)
		if err != nil {
			return "", false, err
		}
		// Each selected row and its event is checked again in wakeRow after
		// notifications have had a chance to invoke nested writers.
	} else {
		for _, id := range ids {
			todo = append(todo, namedWaiter(b, id))
		}
	}
	for i := range todo {
		if row := b.find(todo[i].ID); row != nil {
			todo[i].rowLine, todo[i].rowSection = b.Lines[row.LineIdx], row.Sect
		}
	}
	if err := lock.Close(); err != nil {
		lock = nil
		return "", false, err
	}
	lock = nil
	if o.push && len(todo) != 0 {
		if err := syncSharedBoard(root); err != nil {
			return "", false, err
		}
	}
	failed, raised := false, 0
	for _, w := range todo {
		line, ok := wakeRow(root, w, o)
		lines = append(lines, line)
		if ok {
			raised++
		} else {
			failed = true
		}
	}
	if len(ids) == 0 {
		if len(todo) == 0 && len(lines) == 0 {
			if o.quiet {
				return "", false, nil
			}
			if waiting == 0 {
				return "ждущих событием нет", false, nil
			}
		}
		lines = append(lines, fmt.Sprintf("обход ждущих: ждут событием %d, событие случилось у %d, разбужено %d", waiting, len(todo), raised))
	}
	return strings.Join(lines, "\n"), failed, nil
}

// wakeNote это хвост обхода ждущих в отчёте close: пусто, когда будить некого.
// Доска к этому моменту записана и запушена, и провал обхода закрытия не
// роняет, он дописывается предупреждением, как у разлива.
func wakeNote(root string, c CommitOpts) string {
	msg, _, err := cmdWake(root, nil, wakeOpts{commit: c.Msg != "", push: c.Push, quiet: true})
	if err != nil {
		return "\nпредупреждение: обход ждущих не прошёл: " + err.Error()
	}
	if msg == "" {
		return ""
	}
	return "\n" + msg
}
