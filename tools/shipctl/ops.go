package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/frame"
	"github.com/dronrider/devkit/internal/freshtree"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/trace"
)

// git это единственная дорога к git из shipctl: закрытый запрос учётки и
// предел времени на разговоре с remote живут в общем пакете (DK-697), и второй
// копии списка переменных тут заводить незачем.
func git(root string, args ...string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	return gitrun.Run(root, args, limit)
}

// runShell выполняет команду теста или выката: они приходят строкой из флага
// и могут содержать пайпы, поэтому sh -c, а не argv. Без предела времени.
func runShell(root, cmdStr string) (string, error) {
	out, _, err := runShellLimit(root, cmdStr, 0, nil)
	return out, err
}

// runShellLimit это тот же запуск, но с пределом времени: за пределом команда
// убивается, второе значение говорит, что кончилось именно ожидание, а не
// команда. Убивается вся группа процессов, а не один sh: выкат обычно зовёт
// сборку или ssh, и смерть оболочки оставила бы потомков висеть дальше
// (инцидент DK-153: сборка ждала неподнятый демон Docker). Нулевой limit это
// прежнее поведение без предела, по нему гоняются тесты: их ограничивает
// собственный таймаут прогона, и предел выката им не указ. Нулевой env это
// наследование окружения сессии, им живёт выкат; тесты слияния приходят сюда
// с собранным окружением, где живые HOME и PATH внутрь не протекают.
func runShellLimit(root, cmdStr string, limit time.Duration, env []string, files ...*os.File) (string, bool, error) {
	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.Dir = root
	cmd.Env = env
	cmd.ExtraFiles = files
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		return "", false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	// Буфер читается только после Wait: до него вывод в него льют горутины
	// exec.Cmd, и чтение вперёд Wait это гонка, а не просто неполный вывод.
	if limit <= 0 {
		err := <-done
		return buf.String(), false, err
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-done:
		return buf.String(), false, err
	case <-timer.C:
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return buf.String(), true, fmt.Errorf("команда не кончилась за %s и убита", limit)
	}
}

// freshTestRun это чистый прогон слияния (internal/freshtree): временное дерево
// на нужном коммите, окружение без следов дома сессии, утилиты проверяемого
// дерева и тулчейны из-под настоящего дома. За кирпичом пришёл второй читатель
// (обкатка сценария в taskctl), поэтому разбор живёт в общем пакете, а здесь
// осталось имя, под которым его знает слияние.
func freshTestRun(root, sha string) (*freshtree.Run, error) {
	return freshtree.Start(root, sha, freshtree.MergePrefix)
}

// deployProblem говорит, что стряслось с выкатом: короткое для заголовка
// уведомления, развёрнутое для текста ошибки. Вставшая команда называется
// целиком вместе со временем ожидания и ключом, которым предел двигают: без
// этого по одному хвосту вывода (а его у вставшей команды обычно нет) понять
// нечего.
func deployProblem(cmdStr string, timedOut bool, limit time.Duration) (short, full string) {
	if !timedOut {
		return "упал", "упал"
	}
	short = fmt.Sprintf("встал и убит по пределу %s", limit)
	return short, fmt.Sprintf("%s: команда `%s` не кончилась за %s; предел двигается ключом deploy_timeout в %s",
		short, cmdStr, limit, deployConfigPath)
}

// runComponents катит задетые компоненты по очереди в порядке конфига
// (решение «двое», DK-894: первый провал останавливает остальные). done это
// уже прогнанные до провала, они уезжают в отчёт наравне с причиной провала,
// иначе повторный запуск задвоил бы уже прошедший компонент.
func runComponents(root string, comps []deployComponent, timeout time.Duration) (done []string, failed deployComponent, out string, timedOut bool, err error) {
	for _, comp := range comps {
		o, to, e := runShellLimit(root, comp.Command, timeout, nil)
		if e != nil {
			return done, comp, o, to, e
		}
		done = append(done, comp.Name)
	}
	return done, deployComponent{}, "", false, nil
}

// componentNames это имена компонентов в исходном порядке, для отчёта.
func componentNames(comps []deployComponent) []string {
	names := make([]string, len(comps))
	for i, c := range comps {
		names[i] = c.Name
	}
	return names
}

// componentsLine печатает раскладку, которую задел дифф paths: задетые
// компоненты с их командами, либо путь мимо раскладки с подсказкой, какой
// ключ завести. Пустая раскладка (Components нет вовсе) отдаёт пустую
// строку: печатать тут нечего, проект катится одиночной командой Deploy.
func componentsLine(root string, paths []string) (string, error) {
	cfg, err := loadDeployConfig(root)
	if err != nil {
		return "", err
	}
	if len(cfg.Components) == 0 {
		return "", nil
	}
	// matchComponents несёт и фильтр docs/, и текст подсказки про пропущенный
	// ключ: здесь status его не отказом делает, а печатает информационной
	// строкой, merge тем же текстом откажет по-настоящему.
	matched, merr := matchComponents(root, paths)
	if merr != nil {
		return merr.Error(), nil
	}
	if len(matched) == 0 {
		return "компонентов раскладки дифф не задел", nil
	}
	parts := make([]string, len(matched))
	for i, comp := range matched {
		parts[i] = comp.Name + " (" + comp.Command + ")"
	}
	return "компоненты: " + strings.Join(parts, ", "), nil
}

// cmdoutFrame строит выжимку вывода провалившейся команды для ошибок shipctl.
// Это замена бывшей tail(out): на месте последних 30 строк без контекста
// агенту видна сводка по формату LLD (exit, lines_total, lines_hidden,
// significant, tail, path), и полный вывод лежит в файле по path. cmdName идёт
// в slug файла вывода, выше порога значимые строки с маркерами (FAIL, panic:,
// CONFLICT) видны агенту даже из середины вывода, а не только из хвоста. dir это
// каталог, из которого звалась команда: по нему ищется git-корень для файла
// полного вывода, и пустой dir не ломает построение сводки, просто оставляя
// path пустым. Exit код у провалившейся команды ненулевой, но он не всегда
// известен вызывающему, поэтому здесь он зафиксирован как 1: единственное, что
// читает агент в этом поле, «команда провалилась», и обманывать его кодом 0
// нельзя. По DK-266 выжимка въезжает на месте тринадцати tail(out) в этом файле
// и соседних вызовов в worktree.go и editor.go.
func cmdoutFrame(dir, cmdName, out string) string {
	s := frame.Summarize(dir, []string{cmdName}, []byte(out), 1)
	return s.Render()
}

func mainBranch(root string) (string, error) {
	for _, b := range []string{"main", "master"} {
		if _, err := git(root, "rev-parse", "--verify", b); err == nil {
			return b, nil
		}
	}
	return "", fmt.Errorf("не нашёл ветку main или master")
}

// preflightMain проверяет то, без чего нельзя начинать ни одну команду ship:
// доску двигает taskctl, ветка main или master должна найтись. Чистоту
// дерева проверяет отдельно вызывающий: push и revert требуют её по
// всему чекауту (preflight), ship допускает чужие карточки задач, а merge и smoke сужают её до файлов задачи,
// которые известны только позже, когда определена ветка (DK-720).
func preflightMain(root string) (string, error) {
	if _, err := exec.LookPath("taskctl"); err != nil {
		return "", fmt.Errorf("taskctl не найден в PATH, доску двигает он: поставить набор утилит devkit (python3 ~/projects/devkit/tools/devkitctl/devkitctl.py update)")
	}
	return mainBranch(root)
}

// requireClean отказывает на любом незакоммиченном в root (untracked не
// мешают). Push и revert требуют её как предусловие.
func requireClean(root string) error {
	st, err := git(root, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if st != "" {
		return fmt.Errorf("в рабочем дереве незакоммиченное, сначала закоммить:\n%s", cmdoutFrame(root, "git-status", st))
	}
	return nil
}

// preflight это preflightMain с требованием полной чистоты дерева.
func preflight(root string) (string, error) {
	main, err := preflightMain(root)
	if err != nil {
		return "", err
	}
	if err := requireClean(root); err != nil {
		return "", err
	}
	return main, nil
}

// pathLines разбирает многострочный вывод git (diff --name-only, show
// --name-only) в список непустых путей.
func pathLines(out string) []string {
	var paths []string
	for _, p := range strings.Split(out, "\n") {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// nonDocsPaths убирает из диффа файлы под docs/: доска, файлы задач и LLD
// едут тем же коммитом, но прод не меняют, и раскладка компонентов про них не
// знает и не должна знать (тот же критерий, что у codeCommits и docsOnly).
// Без фильтра любой дифф с правкой файла задачи отказывал бы раскладке путём,
// для которого нет и не будет компонента.
func nonDocsPaths(paths []string) []string {
	var out []string
	for _, p := range paths {
		if !strings.HasPrefix(p, "docs/") {
			out = append(out, p)
		}
	}
	return out
}

// mergeRangePaths это пути, которые тронет предстоящее слияние: диапазон
// main..branch (двухточечный, сравнение снимков), а не дифф ветки от точки её
// ответвления (main...branch). Диапазон слияния шире дифф-от-ответвления: он
// тянет за собой файлы чужих коммитов, легших на main после ответвления,
// если ветка их ещё не забрала себе. Сузить предусловие чистоты на нём
// получится меньше, чем на дифф-от-ответвления, и это осознанный выбор в
// пользу более осторожной проверки (DK-720, решение по «Развилкам»).
func mergeRangePaths(root, main, branch string) ([]string, error) {
	out, err := git(root, "diff", "--name-only", main+".."+branch)
	if err != nil {
		return nil, err
	}
	return pathLines(out), nil
}

// taskTouchedPaths это пути уже слитых коммитов задачи id: тот же отбор, что
// у revert (taskCommits), только вместо самого отката собираются файлы её
// коммитов. Нужен smoke: к моменту отметки ветки уже нет, и файлы задачи
// известны только по истории main.
func taskTouchedPaths(root, main, id string) ([]string, error) {
	shas, err := taskCommits(root, main, id)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, sha := range shas {
		out, err := git(root, "show", "--name-only", "--pretty=", sha)
		if err != nil {
			return nil, err
		}
		paths = append(paths, pathLines(out)...)
	}
	return paths, nil
}

// dirtyPaths это незакоммиченные пути root, staged и unstaged вместе,
// untracked не в счёт (как у --untracked-files=no). git diff --name-only
// вместо разбора git status --porcelain: у status двухбуквенный код статуса
// стоит перед путём, а git() трогает весь вывод командой TrimSpace целиком.
// На первой строке, где код статуса начинается с пробела (правка только в
// рабочем дереве, индекс не тронут), это съедает первый символ кода и сдвигает
// путь, ловя разбор по фиксированному отступу.
func dirtyPaths(root string) ([]string, error) {
	unstaged, err := git(root, "diff", "--name-only")
	if err != nil {
		return nil, err
	}
	staged, err := git(root, "diff", "--name-only", "--cached")
	if err != nil {
		return nil, err
	}
	return append(pathLines(unstaged), pathLines(staged)...), nil
}

func requireCleanShip(root string, protectedIDs []string) error {
	dirty, err := dirtyPaths(root)
	if err != nil {
		return err
	}
	protected := make(map[string]bool, len(protectedIDs))
	for _, id := range protectedIDs {
		protected["docs/tasks/"+id+".md"] = true
	}
	for _, path := range dirty {
		id := strings.TrimSuffix(strings.TrimPrefix(path, "docs/tasks/"), ".md")
		if path != "docs/tasks/"+id+".md" || !touchIDRe.MatchString(id) || protected[path] {
			return fmt.Errorf("в рабочем дереве незакоммиченное по файлам выката, сначала закоммить:\n%s",
				cmdoutFrame(root, "git-status", path))
		}
	}
	return nil
}

func requireCleanPaths(root string, paths ...string) error {
	args := []string{"status", "--porcelain", "--untracked-files=all", "--ignored", "--no-renames", "--"}
	st, err := git(root, append(args, paths...)...)
	if err != nil {
		return err
	}
	if st != "" {
		return fmt.Errorf("в рабочем дереве незакоммиченное, сначала сохранить правки:\n%s", cmdoutFrame(root, "git-status", st))
	}
	return nil
}

// requireCleanScoped сужает требование чистоты до файлов задачи: несколько
// сессий по одной доске держат в общем чекауте чужое незакоммиченное (правки
// docs/tasks/*.md и docs/TASKS.md других задач), и полная чистота ложно
// отбивала бы merge и smoke на нём (DK-720). Пустой taskPaths (файлы задачи
// определить не удалось) равносилен полной проверке: сузить не на чем, и
// любая грязь тогда отбивает, как раньше.
func requireCleanScoped(root string, taskPaths []string) error {
	st, err := git(root, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if st == "" {
		return nil
	}
	if len(taskPaths) == 0 {
		return fmt.Errorf("в рабочем дереве незакоммиченное, сначала закоммить:\n%s", cmdoutFrame(root, "git-status", st))
	}
	own := make(map[string]bool, len(taskPaths))
	for _, p := range taskPaths {
		own[p] = true
	}
	dirty, err := dirtyPaths(root)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(dirty))
	var hit []string
	for _, p := range dirty {
		if own[p] && !seen[p] {
			seen[p] = true
			hit = append(hit, p)
		}
	}
	if len(hit) == 0 {
		return nil
	}
	return fmt.Errorf("в рабочем дереве незакоммиченное по файлам задачи, сначала закоммить:\n%s",
		cmdoutFrame(root, "git-status", strings.Join(hit, "\n")))
}

func taskMove(root, id, target string, flags ...string) (string, error) {
	args := append([]string{"-C", root, "move", id, target}, flags...)
	out, err := exec.Command("taskctl", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("taskctl move: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// taskMoveGate прогоняет ворота перевода в Check, не двигая строку: тот же
// taskctl move, только с --dry-run. Ship зовёт его на весь состав до выката
// (DK-781): перевод идёт уже после деплоя, и отказ ворот на той стороне
// оставлял точку выката сдвинутой, а строки в In progress. Своей копии ворот
// у shipctl нет намеренно: сценарий, обкатка и перебор обходов живут в
// taskctl, и разошедшаяся копия пускала бы в поезд то, на чём move откажет.
func taskMoveGate(root, id string) error {
	out, err := exec.Command("taskctl", "-C", root, "move", id, "check", "--dry-run").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return nil
}

// taskFailClear гасит признак провала проверки. Доску правит taskctl, как и
// статус: shipctl только зовёт его и коммитит результат.
func taskFailClear(root, id string) (string, error) {
	out, err := exec.Command("taskctl", "-C", root, "fail", id, "--clear").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("taskctl fail --clear: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// drainOr решает исход одного из четырёх чистых отказов cmdShip под --drain:
// без флага err уходит как обычная ошибка, под флагом печатается «разлив не
// нужен: <причина>» и ship выходит нулём (LLD DK-306, решение 2). Чистые
// отказы это пустой поезд, занятая очередь, сломанный прод и занятый чужим
// заходом конвейер. Аномальные отказы замка (не открылся, не устоялся) в их
// числе не являются: из отказов замка под флагом глушится только занятость.
func drainOr(drain bool, err error) (string, error) {
	if drain {
		return "разлив не нужен: " + err.Error(), nil
	}
	return "", err
}

// taskFailSet ставит признак провала на строку id тем же путём, что taskctl
// fail: shipctl только зовёт команду и коммитит результат. Notify уходит
// изнутри cmdFail, отдельно его звать не нужно (LLD DK-306, решение 2).
func taskFailSet(root, id, reason string, push bool) (string, error) {
	args := []string{"-C", root, "fail", id, "--reason", reason, "-m",
		fmt.Sprintf("docs(tasks): %s провал проверки, разлив упал", id)}
	if push {
		args = append(args, "--push")
	}
	out, err := exec.Command("taskctl", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("taskctl fail: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// failNote строит приписку к ошибке провала деплоя под --drain: провал
// постановки признака не должен прятать сам провал деплоя, поэтому идёт
// строкой-припиской, тем же приёмом, что notify() в notify.go.
func failNote(root, id, reason string, push bool) string {
	out, err := taskFailSet(root, id, reason, push)
	if err != nil {
		return "\nпризнак провала не поставлен: " + err.Error()
	}
	return "\n" + out
}

// commitBoard коммитит доску вместе с файлами задач, которых коснулся перевод
// статуса. Файл задачи тут не для красоты: на смене статуса taskctl уносит в
// раздел «Ход работы» пакет отмеченных этапов (DK-338), и оставленная
// незакоммиченной правка отбила бы следующий же merge своим же предполётом,
// ровно тем случаем, из-за которого этапы и уехали из рабочего дерева.
func commitBoard(root, msg string, ids ...string) (string, error) {
	paths := []string{"docs/TASKS.md"}
	for _, id := range ids {
		rel := "docs/tasks/" + id + ".md"
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			paths = append(paths, rel)
		}
	}
	return commitPaths(root, msg, paths)
}

func commitPaths(root, msg string, paths []string) (string, error) {
	if _, err := git(root, append([]string{"add", "--"}, paths...)...); err != nil {
		return "", err
	}
	if _, err := git(root, append([]string{"commit", "-m", msg, "--"}, paths...)...); err != nil {
		return "", err
	}
	return git(root, "rev-parse", "--short", "HEAD")
}

func cmdStatus(root string) (string, error) {
	// Доска и очередь считаются по основному дереву, из worktree тот же ответ.
	root, _, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	b, err := loadBoard(root)
	if err != nil {
		return "", err
	}
	branch, err := corpWorkBranch(root)
	if err != nil {
		return "", err
	}
	var out []string
	out = append(out, "ветка: "+branch)
	_, linked, err := worktrees(root)
	if err != nil {
		linked = nil
	}
	// Раскладку компонентов печатает дифф ветки задачи против main, поэтому
	// main нужен уже здесь, до корп-проверки ниже: тот же приём, что у
	// mainBranch дальше по функции, только раньше по месту вызова. Корп-контур
	// свою ветку не двигает через shipctl, и печать там просто промолчит по
	// пустому list, а не будет спрошена отдельно.
	corp := corpActive(root)
	main, mainErr := mainBranch(root)
	if !corp && mainErr == nil {
		pending, err := pendingPublication(root, main)
		switch {
		case err != nil:
			out = append(out, "состояние выпуска неизвестно: "+err.Error())
		case pending != nil:
			attempt, err := release.Read(root, *pending)
			if err != nil {
				out = append(out, "состояние выпуска неизвестно: "+err.Error())
			} else {
				out = append(out, publishedReleaseLine(*pending, attempt))
			}
		}
	}

	for _, l := range linked {
		// Копия окна называется своим именем: она стоит в списке всегда, в том
		// числе отцепленной между задачами, и строка «worktree:  в ...» с
		// пустой веткой читалась бы поломкой.
		what, state := "worktree", l.Branch
		if samePath(l.Path, windowTree(root)) {
			what = "копия окна"
		}
		if state == "" {
			state = "detached, задачи в работе нет"
		}
		line := what + ": " + state + " в " + l.Path
		// Для предпросмотра выпуска показываем компоненты, задетые веткой.
		if !corp && mainErr == nil && l.Branch != "" && l.Branch != main {
			if paths, perr := mergeRangePaths(root, main, l.Branch); perr == nil {
				if cline, cerr := componentsLine(root, paths); cerr != nil {
					return "", cerr
				} else if cline != "" {
					line += "; " + cline
				}
			}
		}
		out = append(out, line)
	}
	for _, s := range []struct{ key, name string }{
		{"in-progress", "In progress"}, {"check", "Check"}, {"blocked", "Blocked"},
	} {
		if rows := b.sects[s.key]; len(rows) == 0 {
			out = append(out, s.name+": пусто")
		} else {
			var items []string
			for _, r := range rows {
				items = append(items, r.ID+" "+r.Title)
			}
			out = append(out, s.name+": "+strings.Join(items, "; "))
		}
	}
	out = append(out, fmt.Sprintf("Backlog: %d задач(и)", len(b.sects["backlog"])))
	// Оборванный файл задачи виден до слияния, а не только в отказе merge:
	// очередь и состав поезда считаются по записи «Выкат», и за обрывом она
	// не читается. У задачи в работе файл живёт на её ветке, в дереве задачи,
	// и читать его надо там же, где потом прочитает merge: основной чекаут
	// стоит на main и этих правок не видит.
	for _, key := range []string{"in-progress", "check", "blocked", "backlog"} {
		for _, r := range b.sects[key] {
			docRoot, where := root, ""
			for _, l := range linked {
				if branchOfTask(l.Branch, r.ID) {
					docRoot, where = l.Path, " (дерево задачи "+l.Path+")"
					break
				}
			}
			if at := cutTaskFile(docRoot, r.ID); at > 0 {
				out = append(out, "предупреждение: "+cutTaskFileNote(r.ID, at)+where+
					"; очередь и состав поезда считаются без записи этой задачи, merge по ней откажет")
			}
		}
	}
	// Корп-контур: слияние и выкат ведёт MR-флоу компании, у shipctl нет ни
	// main, который он двигает, ни прода, который он катит, поэтому очередь,
	// поезд и решение по деплою здесь не считаются вовсе, а не молчат.
	// Check в этом контуре значит «мяч на чужой стороне», и строку двигает
	// pull-синхронизация трекера (trackctl sync, DK-084), а не shipctl ship.
	if corp {
		out = append(out, "корп-контур: слияние и выкат ведёт MR-флоу компании, shipctl очередь и поезд не считает; Check означает «мяч на чужой стороне» (MR открыт, тикет в ревью или тестировании), строку двигает trackctl sync")
		return strings.Join(out, "\n"), nil
	}
	var train []string
	var strays []stray
	var back []string
	var smoked []string
	// Без main очередь по коммитам не посчитать, тогда держит вся секция.
	busy := make([]string, 0, len(b.sects["check"]))
	for _, r := range b.sects["check"] {
		busy = append(busy, r.ID)
	}
	// Окно выката считается по свежему тегу: status это первое, что смотрят
	// при аномалии окна, и отставший от origin тег рисовал бы её на ровном
	// месте (DK-1251). При недоступном origin окно остаётся по локальному
	// тегу, а пометка называет причину, чтобы молчание не выглядело сверкой.
	tagSyncNote := ""
	if mainErr == nil {
		if err := syncDeployTag(root); err != nil {
			tagSyncNote = "тег " + deployTag + " не сверен с origin, окно выката считается по локальному тегу: " + err.Error()
		}
		if train, strays, err = trainTasks(root, main, b); err != nil {
			return "", err
		}
		if busy, smoked, err = checkQueueParts(root, main, b); err != nil {
			return "", err
		}
		if back, err = returned(root, main, b); err != nil {
			return "", err
		}
	}
	if tagSyncNote != "" {
		out = append(out, tagSyncNote)
	}
	if !corp {
		if sha, err := git(root, "rev-parse", "--verify", deployTag+"^{commit}"); err == nil {
			out = append(out, "точка выката deployed: "+sha)
		}
	}

	if len(train) > 0 {
		out = append(out, "поезд: "+strings.Join(train, ", ")+" слиты и ждут выката (shipctl ship)")
	}
	// Очередь слияний печатается рядом с поездом: это два конца одного
	// конвейера, ветки ждут слияния в первой и выката во втором (DK-1218).
	if q, err := queueRows(root, b); err == nil && len(q) > 0 {
		out = append(out, "очередь слияний (разливает тик devkitctl watch, руками shipctl queue --drain):")
		out = append(out, queueLines(q)...)
	}
	if len(strays) > 0 {
		out = append(out, "аномалия: код в окне выката, а задача не в In progress ("+strayList(strays)+"); merge и ship будут отказывать, пока не разобрано")
	}
	// Локальный выкат сохраняет пометку в разделе «Выкат», если ворота
	// отбили перевод строки в Check. У опубликованной версии незавершённый
	// перевод восстанавливается по записи попытки выпуска.
	stuck := map[string]bool{}
	for _, r := range b.sects["in-progress"] {
		reason, ok, err := movePending(root, r.ID)
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		stuck[r.ID] = true
		line := "выкачено, перевод в Check отбит: " + r.ID
		if reason != "" {
			line += ", " + reason
		}
		out = append(out, line+"; довести: shipctl ship")
	}
	// Задача ушла из Check, а её выкат остался на проде: строка про него
	// печатается всегда, и провал от приёмки с замечаниями отличается тут же.
	fails := failedChecks(b)
	failed := map[string]bool{}
	for _, f := range fails {
		failed[f.ID] = true
		out = append(out, brokenProd(f)+"; заблокированы зависимости по рёбрам «после», независимые задачи проходят")
	}
	for _, r := range b.sects["in-progress"] {
		if err := failureGate(b, r.ID); err != nil {
			out = append(out, r.ID+" заблокирована: "+err.Error())
		}
	}
	var soft []string
	for _, id := range back {
		// Строка с недоведённым переводом уже названа своей строкой, и
		// «приёмка с замечаниями» про неё соврала бы.
		if !failed[id] && !stuck[id] {
			soft = append(soft, id)
		}
	}
	if len(soft) > 0 {
		out = append(out, "выкат на проде за ушедшими из Check: "+strings.Join(soft, ", ")+
			" (проверка принята с замечаниями, доработка идёт кругом; очередь не держат)")
	}
	switch {
	case len(busy) > 0:
		out = append(out, queueCheckHint(b, busy))
	case len(strays) > 0:
		// Строка аномалии уже назвала препятствие выкату.
	case len(b.sects["check"]) > 0:
		if len(smoked) > 0 {
			free := "очередь свободна: smoke прогнан за " + strings.Join(smoked, ", ") +
				", выкат очередь не держит"
			if len(b.sects["check"]) > len(smoked) {
				free += "; остальные в Check без выкаченного кода"
			}
			out = append(out, free)
		} else {
			out = append(out, "очередь свободна: в Check только задачи без выкаченного кода, подтверждение за пользователем, но выкат они не держат")
		}
	default:
		out = append(out, "очередь свободна, независимые от провалов задачи можно сливать и выкатывать")
	}
	// Кто из Check ждёт человека, называется поимённо и с видом приёмки: до
	// DK-516 status говорил про приёмку глазами одной фразой на всех, и по
	// ней нельзя было отличить строку, за которой стоит пользователь, от
	// строки, которую доведёт до Done тик сторожка.
	waiting, agentSmoked, agentStuck, agentRest := checkParts(root, b, smoked)
	if len(waiting) > 0 {
		line := "ждут человека в Check: " + strings.Join(waiting, ", ") + ", приёмка глазами и закрытие за пользователем"
		if len(agentSmoked) > 0 {
			line += "; агентские " + strings.Join(agentSmoked, ", ") + " закроет тик devkitctl watch"
		}
		out = append(out, line)
	} else if len(agentSmoked) > 0 {
		out = append(out, "человека в Check никто не ждёт: агентские "+strings.Join(agentSmoked, ", ")+" закроет тик devkitctl watch")
	}

	cfg, err := loadDeployConfig(root)
	if err != nil {
		return "", err
	}
	_, originErr := git(root, "config", "--get", "remote.origin.url")
	if originErr == nil && cfg.Autonomous {
		out = append(out, "публикация автономная (autonomous = true в "+deployConfigPath+")")
	}
	switch {
	case originErr != nil:
		switch {
		case !cfg.Autonomous || (cfg.Deploy == "" && len(cfg.Components) == 0):
			out = append(out, "выкат: за пользователем, по плейбуку проекта")
		case len(cfg.Components) > 0:
			out = append(out, "выкат: компоненты по порядку из "+deployConfigPath)
		default:
			out = append(out, "выкат: команда из "+deployConfigPath)
		}
	case releaseByPush(cfg):
		if cfg.Check == "" && !legacyActionsObserver(cfg) {
			out = append(out, "выкат по пушу: для сверки опубликованной версии задать deploy_check в "+deployConfigPath)
		} else {
			out = append(out, "выкат по пушу: shipctl проверяет уже начатый выпуск опубликованной версии")
		}
	case len(cfg.Components) > 0:
		out = append(out, fmt.Sprintf("выкат: раскладка компонентов в %s (%s), shipctl выпускает опубликованный состав по порядку",
			deployConfigPath, strings.Join(componentNames(cfg.Components), ", ")))
	case cfg.Deploy != "":
		out = append(out, "выкат: команда из "+deployConfigPath+" выполняется после подтверждения публикации")
	default:
		out = append(out, "выкат: задать deploy или deploy_on_push в "+deployConfigPath+". Выпуск кода ждёт настройки")
	}

	// Последней строкой идёт следующий шаг конвейера: status гоняют ровно
	// перед решением «сливать или ждать», и ответ на этот вопрос должен лежать
	// в выводе, а не собираться в голове из веток и очереди.
	st := pipelineState{train: train, autonomous: cfg.Autonomous, backlog: len(b.sects["backlog"])}
	for _, r := range b.sects["in-progress"] {
		st.inProgress = append(st.inProgress, r.ID)
	}
	for _, r := range b.sects["check"] {
		st.check = append(st.check, r.ID)
	}
	st.waiting, st.agentSmoked, st.agentStuck, st.agentRest = waiting, agentSmoked, agentStuck, agentRest
	for _, f := range fails {
		st.failed = append(st.failed, f.ID)
	}
	for _, r := range b.sects["blocked"] {
		st.blocked = append(st.blocked, r.ID)
	}
	st.decisions = taskDecisionLines(root, st.check, st.inProgress)
	if st.backlog == 0 && len(st.check) == 0 && len(st.inProgress) == 0 && len(st.train) == 0 {
		st.decisions = taskDecisionLines(root, st.blocked)
	}
	if len(st.decisions) > 0 && len(agentStuck) > 0 {
		out = append(out, "проверка в Check: "+verificationOutputHint(agentStuck))
	}
	request, err := publication.CurrentRequest(root)
	if err != nil {
		out = append(out, "запрос публикации не прочитан: "+err.Error())
	} else if request != nil {
		out = append(out, "сохранён запрос публикации "+request.ID+" на "+request.PublishedSHA+
			"; проверить текущий состав через shipctl push")
	}
	out = append(out, nextStep(st))
	return strings.Join(out, "\n"), nil
}

// deployTag отмечает точку последнего выката на main. Состав поезда (слито,
// но не выкачено) вычисляется из git по окну deployTag..main, а не хранится
// на доске: git переживает клоны и вторую машину, и доске не нужна ещё одна
// пометка. Тег двигает cmdShip; пока тега нет, поезд не заводился.
const deployTag = "deployed"

func hasTag(root string) bool {
	_, err := git(root, "rev-parse", "--verify", "refs/tags/"+deployTag)
	return err == nil
}

// pushTag отдельно отправляет тег после установки, чтобы другой клон видел
// точку выката. Тег передвигается с каждым выкатом. Без origin или тега
// отправлять нечего.
func pushTag(root string) error {
	sha, err := git(root, "rev-parse", "--verify", "refs/tags/"+deployTag)
	if err != nil {
		return nil
	}
	return pushTagAt(root, sha)
}

func pushTagAt(root, sha string) error {
	if _, err := git(root, "config", "--get", "remote.origin.url"); err != nil {
		return nil
	}
	return publication.PushTagAt(root, deployTag, sha)
}

// syncDeployTag сверяет тег точки выката по адресу отправки origin:
// другая машина после своего выката двигает тег в origin, а git fetch origin
// main и pull существующий тег не обновляют, и отставший клон считает уже
// выкаченное ждущим поезда (чужой Check попадает в strays) либо не видит
// выката у задачи в Check (DK-1251). Локальный тег двигается только вперёд,
// сверкой предка по образцу freshMain: свой непушенный выкат назад не
// откатывается, следующий push -f его не теряет. Без origin сверять не с чем,
// а пустой ответ ls-remote значит, что тега на origin нет, и локальное
// состояние остаётся как есть (случай «тега нет вообще» это открытая строка
// DK-077, правкой не поглощается).
func syncDeployTag(root string) error {
	if _, err := git(root, "config", "--get", "remote.origin.url"); err != nil {
		return nil
	}
	remote, err := publication.DestinationTag(root, deployTag)
	if err != nil || remote == "" {
		return err
	}
	local, lerr := git(root, "rev-parse", "--verify", "refs/tags/"+deployTag+"^{commit}")
	if lerr != nil {
		_, err := git(root, "tag", "--no-sign", deployTag, remote)
		return err
	}
	if local == remote {
		return nil
	}
	if _, err := git(root, "merge-base", "--is-ancestor", local, remote); err != nil {
		// Origin позади (свой выкат не запушен, пуш тега не роняет выкат)
		// либо теги разошлись: локальная точка выката остаётся на месте,
		// двигать её назад нельзя.
		return nil
	}
	_, err = git(root, "tag", "--no-sign", "-f", deployTag, remote)
	return err
}

// stray это осиротевшая задача: код в окне выката есть, а строка ушла из
// In progress (руками в Blocked, обратно в Backlog, в Check мимо ship).
type stray struct{ ID, Sect string }

func strayList(ss []stray) string {
	var parts []string
	for _, s := range ss {
		parts = append(parts, s.ID+" в "+s.Sect)
	}
	return strings.Join(parts, ", ")
}

// codeCommits проверяет по строкам лога (формат %H\t%s, новые первыми), есть
// ли у задачи коммиты кода: записанные разделом «Выкат» либо с её ID первым в
// subject, трогающие что-то кроме docs/.
// Правки только под docs/ (доска, файлы задач, LLD) едут с выкатом, но прод
// не меняют, поэтому кодом не считаются. Прошлый откат это граница, как в
// taskCommits: всё, что старше него, уже откачено или относится к прошлым
// заходам на задачу.
func codeCommits(root string, lines []string, id string, rec []string) (bool, error) {
	for _, ln := range lines {
		sha, subj, ok := strings.Cut(ln, "\t")
		if !ok || (!ownsSubject(subj, id) && !inRecord(rec, sha)) {
			continue
		}
		if isRevertSubject(subj) {
			return false, nil
		}
		files, err := git(root, "show", "--name-only", "--pretty=", sha)
		if err != nil {
			return false, err
		}
		if docsOnly(files) {
			continue
		}
		return true, nil
	}
	return false, nil
}

// trainTasks собирает поезд: задачи из In progress, чьи коммиты кода слиты в
// main после точки последнего выката. Вторым списком приходят осиротевшие
// задачи, их вызывающие не везут на прод молча, а поднимают как ошибку.
func trainTasks(root, main string, b *board) (train []string, strays []stray, err error) {
	if !hasTag(root) {
		return nil, nil, nil
	}
	return trainTasksFrom(root, deployTag, main, b)
}

func trainTasksFrom(root, base, main string, b *board) (train []string, strays []stray, err error) {
	if base == "" {
		return nil, nil, nil
	}
	log, err := git(root, "log", base+".."+main, "--format=%H%x09%s")
	if err != nil || log == "" {
		return nil, nil, err
	}
	lines := strings.Split(log, "\n") // новые первыми
	for _, sect := range []string{"in-progress", "check", "blocked", "backlog"} {
		for _, r := range b.sects[sect] {
			rec, err := mergedShasAt(root, b.ref, r.ID)
			if err != nil {
				return nil, nil, err
			}
			ok, err := codeCommits(root, lines, r.ID, rec)
			if err != nil {
				return nil, nil, err
			}
			if !ok {
				continue
			}
			if sect == "in-progress" {
				train = append(train, r.ID)
			} else {
				strays = append(strays, stray{r.ID, sect})
			}
		}
	}
	return train, strays, nil
}

// checkQueue возвращает задачи из Check, держащие очередь выката: те, у кого
// есть выкаченный код (коммиты под точкой последнего выката; пока тега нет,
// весь main) и при этом нет отметки прогона smoke. Двухступенчатый Check
// (LLD DK-400, решение 7): непроверенным считается выкат без прогнанного
// smoke, а не незакрытая задача, поэтому выкат с отметкой очередь не держит
// и приёмка глазами ждёт в Check сколько нужно. LLD, дока и прочие задачи
// без кода на проде ждут подтверждения пользователя, но следующему выкату
// не мешают: инвариант «непроверенный выкат один» про прод, а не про секцию
// доски. Задачу, слитую через shipctl, поиск находит по записи в файле
// задачи, а по ID в subject ищутся только слитые руками мимо него и до
// появления записи.
func checkQueue(root, main string, b *board) ([]string, error) {
	hold, _, err := checkQueueParts(root, main, b)
	return hold, err
}

// checkQueueParts делит выкаченные задачи из Check на держащих очередь (без
// отметки smoke) и освободивших её (smoke прогнан): merge и ship судят по
// первым, status называет вторых, чтобы висящая в Check строка с прогнанным
// smoke не выглядела забытой.
func checkQueueParts(root, main string, b *board) (hold, smoked []string, err error) {
	return checkQueueAt(root, deployedRef(root, main), b)
}

func checkQueueAt(root, ref string, b *board) (hold, smoked []string, err error) {
	deployed, err := deployedAt(root, ref, b, "check")
	if err != nil {
		return nil, nil, err
	}
	for _, id := range deployed {
		done, err := smokeDoneAt(root, b.ref, id)
		if err != nil {
			return nil, nil, err
		}
		if done {
			smoked = append(smoked, id)
		} else {
			hold = append(hold, id)
		}
	}
	return hold, smoked, nil
}

// returned возвращает задачи, ушедшие из Check с уже выкаченным кодом: строка
// вернулась в работу, а правка осталась на проде. Штатно это приёмка с
// замечаниями, очередь такая задача не держит, но молчать про висящий на
// проде выкат нельзя: по строке видно, чей код там стоит и с кого спрашивать,
// если после следующего выката что-то поедет.
func returned(root, main string, b *board) ([]string, error) {
	return deployedAt(root, deployedRef(root, main), b, "in-progress", "blocked")
}

func deployedRef(root, fallback string) string {
	if hasTag(root) {
		return "refs/tags/" + deployTag
	}
	return fallback
}

// deployedAt отбирает из перечисленных секций задачи с выкаченным кодом.
func deployedAt(root, ref string, b *board, sects ...string) ([]string, error) {
	var rows []row
	for _, s := range sects {
		rows = append(rows, b.sects[s]...)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	log, err := git(root, "log", ref, "--format=%H%x09%s")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(log, "\n")
	var busy []string
	for _, r := range rows {
		rec, err := mergedShasAt(root, b.ref, r.ID)
		if err != nil {
			return nil, err
		}
		ok, err := codeCommits(root, lines, r.ID, rec)
		if err != nil {
			return nil, err
		}
		if ok {
			busy = append(busy, r.ID)
		}
	}
	return busy, nil
}

type MergeParams struct {
	ID            string
	Test          string // команда тестов, обязательна
	Deploy        string // явная команда выката; пустую подхватывает .devkit/deploy.local
	Train         bool   // слить в поезд: без выката и без перевода в Check
	Push          bool
	LockWait      time.Duration // сколько ждать занятый замок, ноль это мгновенный отказ
	Say           func(string)  // печать хода прямо сейчас: ожидание замка обязано быть слышно
	queueStart    func()
	retryRegcheck bool
}

// errRebaseConflict помечает отказ ребейза: ветку разводят руками, и очередь
// слияний по этому признаку выводит её из состава, а не повторяет (DK-1218).
var errRebaseConflict = errors.New("конфликт ребейза")

// redError это красный прогон вместе с разбором, чья краснота отбила
// слияние. Разбор считается один раз, в момент записи журнала, и очередь
// читает его отсюда, а не по тексту отказа.
type redError struct {
	Own    bool // краснота в диффе задачи
	Load   bool // нагрузочное падение вне диффа
	Why    string
	base   string
	before string
	tested string
	err    error
}

func (e *redError) Error() string { return e.err.Error() }
func (e *redError) Unwrap() error { return e.err }

func cmdMerge(root string, p MergeParams) (string, error) {
	primary, fromWT, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	root = primary
	if corpActive(root) {
		return "", corpRefused("merge")
	}
	// Ожидание замка отмечается этапом до самого ожидания: минуты под
	// занятым замком это тоже ожидание очереди, и снаружи оно обязано быть
	// видно, а не только в отказе, которого при успешном ожидании не будет.
	if p.LockWait > 0 {
		if lockBusyNow(root) {
			stageQueue(root, []string{p.ID}, "shipctl merge ждёт замок конвейера")
		}
	}
	unlock, err := acquireLockWait(root, lockWho("merge", p.ID), p.LockWait, p.Say)
	if err != nil {
		if errors.Is(err, errLockBusy) {
			stageQueue(root, []string{p.ID}, "shipctl merge ждёт замок конвейера")
		}
		return "", err
	}
	defer unlock()
	if p.queueStart == nil {
		stageOpen(root, p.ID, stage.Merge, "shipctl merge")
		defer stageClose(root, p.ID, stage.Merge)
	}
	test, testFromConfig, err := resolveTest(root, p.Test)
	if err != nil {
		return "", err
	}
	if test == "" {
		return "", fmt.Errorf("нужен --test с командой тестов проекта либо ключ test в %s: ветка сливается только зелёной", deployConfigPath)
	}
	main, err := preflightMain(root)
	if err != nil {
		return "", err
	}
	// Подтягиваем предыдущую точку выката перед созданием базового тега
	// первого локального слияния.
	if !p.retryRegcheck {
		if err := syncDeployTag(root); err != nil {
			return "", err
		}
	}
	branch, err := git(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	// Ветка задачи бывает в трёх местах: чекаут основного дерева (запуск с
	// фичеветки, как раньше), worktree запуска и worktree, найденный по ID
	// (запуск с main при работе через shipctl start). Дальше wt != "" значит
	// «ветка в отдельном дереве». Это её исходный чекаут; слияние идёт в основном.
	wt := ""
	switch {
	case fromWT != "":
		wt = fromWT
		if branch, err = git(wt, "rev-parse", "--abbrev-ref", "HEAD"); err != nil {
			return "", err
		}
		// Ветка дерева обязана быть веткой переданной задачи: запуск merge
		// одной задачи из worktree другой слил бы чужую ветку, а в Check
		// перевёл свою. Заодно отсекается detached HEAD (branch тогда «HEAD»).
		if !branchOfTask(branch, p.ID) {
			return "", fmt.Errorf("в worktree %s стоит ветка %s, а сливается %s: запускать merge из дерева задачи или из основного чекаута", wt, branch, p.ID)
		}
	case branch == main:
		l, _, err := lookupTaskWorktree(root, func(branch string) bool { return branchOfTask(branch, p.ID) })
		if err != nil {
			return "", err
		}
		if l == nil {
			// Ветка задачи бывает и не выложена ни в одно дерево: копию окна
			// переключили на другую задачу, а эту оставили дозревать. Сказать
			// про это стоит прямо, иначе «сливать нечего» читается как
			// «работы не было».
			hint := ""
			if names, err := git(root, "branch", "--list", "--format=%(refname:short)"); err == nil {
				for _, n := range strings.Split(names, "\n") {
					if branchOfTask(n, p.ID) {
						hint = fmt.Sprintf("; ветка %s есть, но не выложена ни в одно дерево: вернуть её в копию окна (shipctl code %s) и повторить", n, p.ID)
						break
					}
				}
			}
			return "", fmt.Errorf("стоишь на %s, и worktree с веткой %s не нашёлся: сливать нечего%s", main, p.ID, hint)
		}
		wt, branch = l.Path, l.Branch
	}
	if wt != "" {
		if branch == main {
			return "", fmt.Errorf("в worktree %s стоит %s, сливать нечего: merge запускается для фичеветки", wt, main)
		}
		// Fast-forward делается в основном дереве, поэтому оно обязано стоять
		// на main; ветку в нём двигать нельзя, она занята в worktree.
		cur, err := git(root, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return "", err
		}
		if cur != main {
			return "", fmt.Errorf("ветка задачи в worktree %s, а основной чекаут стоит на %s: перевести его на %s и повторить", wt, cur, main)
		}
	}
	workDir, boardRef := root, ""
	if wt != "" {
		workDir = wt
	} else {
		boardRef = "refs/heads/" + main
	}
	admission, err := readUIAdmission(root, boardRef, workDir, "", p.ID, true)
	if err != nil {
		return "", err
	}
	if wt != "" {
		st, err := git(wt, "status", "--porcelain", "--untracked-files=no")
		if err != nil {
			return "", err
		}
		if st != "" {
			return "", fmt.Errorf("в worktree %s незакоммиченное, сначала закоммить:\n%s", wt, cmdoutFrame(wt, "git-status", st))
		}
	}
	// Основной чекаут сужает требование чистоты до файлов предстоящего
	// слияния: он общий на несколько сессий одной доски, и чужие правки в нём
	// не должны отбивать слияние своей задачи (DK-720).
	mergePaths, err := mergeRangePaths(root, main, branch)
	if err != nil {
		return "", err
	}
	if err := requireCleanScoped(root, mergePaths); err != nil {
		return "", err
	}
	checkBoardRef := ""
	if admission.Enforced {
		checkBoardRef = boardRef
	}
	b, err := loadBoardRef(root, checkBoardRef)
	if err != nil {
		return "", err
	}
	switch sect := b.sectOf(p.ID); sect {
	case "in-progress":
	case "":
		return "", fmt.Errorf("%s нет на доске", p.ID)
	default:
		return "", fmt.Errorf("%s в %s, сливается только задача из In progress", p.ID, sect)
	}
	if wt == "" && !branchOfTask(branch, p.ID) {
		// Та же защита, что у worktree: с чужой фичеветки merge слил бы её под
		// ID переданной задачи. Ветка задачи называется по ID (RULES.board.md).
		return "", fmt.Errorf("стоишь на %s, а сливается %s: перейти на ветку задачи и повторить", branch, p.ID)
	}
	if err := requireMergeRecordOnRetry(root, main, branch, p.ID); err != nil {
		return "", err
	}
	if err := failureGate(b, p.ID); err != nil {
		return "", err
	}
	if err := edgeGate(root, b, p.ID); err != nil {
		return "", err
	}
	reviewRoot := root
	if wt != "" {
		reviewRoot = wt
	}
	if p.retryRegcheck {
		// Повторная проверка читает журнал до обращения к origin.
		if err := trace.RetryRegcheck(root, reviewRoot, main, branch, b.rowOf(p.ID).Type, readTaskDoc(reviewRoot, p.ID)); err != nil {
			return "", err
		}
		if err := syncDeployTag(root); err != nil {
			return "", err
		}
	}
	// Файл задачи с замечаниями ревью живёт на фичеветке: при слиянии из
	// worktree читать его надо там, основной чекаут на main этих правок не видит.
	// Оборванный файл задачи проверяется до ревью: за незакрытым ограждением
	// не видно ни замечаний, ни записи «Выкат», и слияние прошло бы «чисто»
	// ровно потому, что читать было нечего. Отказ сохраняет ветку задачи.
	// Локальный тег deployed к этому моменту уже мог обновиться.
	if at := cutTaskFile(reviewRoot, p.ID); at > 0 {
		return "", fmt.Errorf("%s; закрыть ограждение и повторить, иначе запись слияния уйдёт туда же и очередь её не увидит", cutTaskFileNote(p.ID, at))
	}
	open, err := trace.OpenReviewNotes(reviewRoot, p.ID)
	if err != nil {
		return "", err
	}
	if len(open) > 0 {
		return "", fmt.Errorf("в ревью %s замечания без исхода, сначала закрыть их в docs/tasks/%s.md:\n%s",
			p.ID, p.ID, strings.Join(open, "\n"))
	}
	if err := freshMain(root, main); err != nil {
		return "", err
	}
	// Ворота готовности проверяются до изменения ветки, в обоих режимах
	// слияния. Отдельные проверки допускают исключение из файла задачи.
	// У обязательного отчёта ревью своё условие: он должен пройти валидацию.
	// Файл задачи и отчёт читаются из чекаута исходной ветки.
	// Так отказ не запускает ребейз и прогон общего тест-набора.
	// Дифф ветки против main осмыслен до ребейза, поэтому ворота идут здесь.
	taskDoc := readTaskDoc(reviewRoot, p.ID)
	docsBranch, err := mergeRecordPreflight(root, main, branch, p.ID)
	if err != nil {
		return "", err
	}
	if !p.retryRegcheck {
		if err := trace.Regcheck(root, reviewRoot, main, branch, b.rowOf(p.ID).Type, taskDoc); err != nil {
			return "", err
		}
	}
	if err := trace.Tests(root, main, branch, docsBranch, taskDoc); err != nil {
		return "", err
	}
	if err := scenarioGate(p.ID, docsBranch, taskDoc); err != nil {
		return "", err
	}
	if err := trace.ReviewLevel(p.ID, taskDoc); err != nil {
		return "", err
	}
	if err := reviewAuditGate(reviewRoot, p.ID, true, ""); err != nil {
		return "", err
	}
	if err := trace.Stand(root, main, branch, p.ID, taskDoc); err != nil {
		return "", err
	}
	// Отметка обкатки относится к исходной вершине ветки до ребейза.
	// Ребейзнутый кандидат проходит отдельный тестовый прогон ниже.
	if err := rehearsalGate(reviewRoot, p.ID, b.rowOf(p.ID).Title, taskDoc); err != nil {
		return "", err
	}
	// Предупреждения собираются до ребейза (diff ветки против main ещё
	// осмысленный) и не валят слияние: это подсказки по правилам, а не
	// предусловия.
	var warns []string
	if subjects, err := git(root, "log", main+".."+branch, "--format=%s"); err == nil && !strings.Contains(subjects, p.ID) {
		warns = append(warns, fmt.Sprintf("предупреждение: в коммитах ветки нет %s в subject; очередь, поезд и revert найдут их по записи в файле задачи, но по истории задачу так не собрать", p.ID))
	}
	if p.Train {
		if train, _, err := trainTasks(root, main, b); err == nil {
			warns = append(warns, trainWarnings(root, main, branch, b, p.ID, train)...)
		}
	}
	warn := ""
	if len(warns) > 0 {
		warn = strings.Join(warns, "\n") + "\n"
	}
	// workDir держит исходную вершину задачи. При включённой политике UI
	// ребейз готовит временного кандидата, тесты берут отдельное свежее дерево.
	before, err := git(workDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if p.queueStart != nil {
		p.queueStart()
		stageOpen(root, p.ID, stage.Merge, "shipctl merge")
		defer stageClose(root, p.ID, stage.Merge)
	}
	if err := confirmUIAdmissions(root, admission); err != nil {
		return "", err
	}
	candidate := uiMergeCandidate{root: root, boardRef: boardRef, source: workDir, before: before, main: main, admission: admission}
	defer func() {
		if candidate.cleanup != nil {
			candidate.cleanup()
		}
	}()
	testDir := workDir
	// Ветка, уже вобравшая main слиянием, в ребейзе не нуждается: fast-forward
	// у неё есть, а ребейз тут не бездействует, он расплющивает сшивку и
	// возвращает разведённые конфликты по одному на коммит. На длинной ветке
	// это отказ навсегда: развести их заново нечем, и слияние упирается
	// намертво (DK-637).
	if _, err := git(workDir, "merge-base", "--is-ancestor", main, "HEAD"); err != nil {
		if admission.Enforced {
			testDir, err = candidate.rebase(before)
			if err != nil {
				return "", err
			}
		} else if out, err := git(workDir, "rebase", main); err != nil {
			git(workDir, "rebase", "--abort")
			return "", fmt.Errorf("%w: ребейз на %s не прошёл, разбирать руками:\n%s", errRebaseConflict, main, cmdoutFrame(workDir, "git-rebase", out))
		}
	}
	if err := reviewAuditGate(testDir, p.ID, true, ""); err != nil {
		return "", fmt.Errorf("после ребейза: %w", err)
	}
	// Тесты идут не в workDir, а в свежем дереве на ребейзнутом коммите и в
	// собранном окружении: прогретый чекаут и живые HOME с PATH прячут
	// дефекты класса «зелено у исполнителя, красно на чужой машине».
	sha, err := git(testDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	run, err := freshTestRun(root, sha)
	if err != nil {
		return "", err
	}
	testStarted := time.Now()
	out, _, err := runShellLimit(run.Tree, test, 0, run.Env)
	testElapsed := time.Since(testStarted)
	run.Cleanup()
	// Журнал итогов по компонентам (DK-1125): пишется по факту прогона, красного
	// в том числе, до отказа ниже, иначе отбитое слияние не оставляло бы следа и
	// счёт чужой красноты бил бы мимо.
	rec := writeTestLog(root, p.ID, nonDocsPaths(mergePaths), out, err == nil, testElapsed)
	if err != nil {
		why := ""
		if d := run.Diagnose(out); d != "" {
			why = "\n" + d
		}
		own, load, verdict := redVerdict(rec)
		full := fmt.Errorf("тесты после ребейза красные в свежем дереве (чистый чекаут %s, без следов работы в worktree), ветка остаётся несшитой, %s:%s\n%s",
			sha[:min(len(sha), 12)], verdict, why, cmdoutFrame(workDir, "test", out))
		return "", &redError{Own: own, Load: load, Why: verdict, base: main, before: before, tested: sha, err: full}
	}
	var preSha, mergedSHA string
	var catchUps int
	if admission.Enforced {
		preSha, mergedSHA, catchUps, err = candidate.merge(sha, wt == "")
	} else {
		if wt == "" {
			if _, err := git(root, "checkout", main); err != nil {
				return "", err
			}
		}
		preSha, mergedSHA, catchUps, err = ffCatchUp(root, workDir, wt, main, branch, p.ID)
	}
	if err != nil {
		return "", err
	}
	// Слитый диапазон известен ровно здесь, до записи в файл задачи: её коммит
	// лежит под docs/ и признак не смазывает, но считать признак по чистому
	// диапазону ветки честнее.
	docsRange, err := rangeDocsOnly(root, preSha, mergedSHA)
	if err != nil {
		return "", err
	}
	// Слитый диапазон известен ровно здесь и ровно этой задаче: дальше он
	// смешается с чужими коммитами, а связь по ID в subject держится на
	// договорённости и рвётся молча. Запись идёт до пуша, чтобы уехать вместе
	// с кодом, и своим коммитом: сам он под docs/, поэтому ни в поезд, ни в
	// откат не попадает.
	var recNote string
	shas, err := git(root, "log", preSha+".."+mergedSHA, "--format=%h")
	if err != nil {
		return "", fmt.Errorf("%s слита в %s, но диапазон %s..%s не прочитан: %w", p.ID, main, preSha, mergedSHA, err)
	}
	if shas != "" {
		hash, err := recordMerge(root, p.ID, strings.Split(shas, "\n"))
		if err != nil {
			return "", fmt.Errorf("%s слита в %s, но коммиты не записаны в файл задачи: %v", p.ID, main, err)
		}
		recNote = fmt.Sprintf("коммиты задачи записаны в docs/tasks/%s.md, коммит %s", p.ID, hash)
	}
	var wtNote string
	var cleanupErr error
	if admission.Enforced {
		cleanupErr = candidate.prepareCleanup(branch, wt, mergedSHA)
	}
	if cleanupErr != nil {
		wtNote = fmt.Sprintf("ветка %s осталась после слияния: %v", branch, cleanupErr)
	} else if wt != "" {
		// Копия окна не сносится: в ней живёт окно редактора, и удалённая
		// директория убивает окно вместе с сессией (DK-192). Дерево на задачу
		// одноразовое, у него хозяин субагент, и уборка там нужное свойство.
		if samePath(wt, windowTree(root)) {
			wtNote = detachWorktree(root, wt, branch)
		} else {
			wtNote = removeWorktree(root, wt, branch)
		}
	} else {
		git(root, "branch", "-d", branch)
	}
	// Первое поездное слияние заводит тег на main до себя: что было на main к
	// этому моменту, считается выкаченным, и окно поезда начинается с этой ветки.
	// Бескодовая ветка точкой выката не становится: везти на прод ей нечего, и
	// окно поезда она бы открыла на пустом месте.
	if !docsRange {
		if _, err := git(root, "rev-parse", "--verify", deployTag); err != nil {
			if _, err := git(root, "tag", "--no-sign", deployTag, preSha); err != nil {
				return "", err
			}
		}
	}
	msg := []string{warn + fmt.Sprintf("%s слита в %s fast-forward", p.ID, main)}
	if testFromConfig {
		msg = append(msg, "тесты гнались командой из "+deployConfigPath+": "+test)
	}
	msg = append(msg, "тесты гнались в свежем дереве на "+sha[:min(len(sha), 12)]+" с временным HOME")
	if catchUps > 0 {
		msg = append(msg, fmt.Sprintf("за время прогона %s уехал на коммиты доски, ff добран повторным ребейзом, заходов %d, тесты не перегонялись", main, catchUps))
	}
	if wtNote != "" {
		msg = append(msg, wtNote)
	} else {
		msg[0] += ", ветка " + branch + " удалена"
	}
	if recNote != "" {
		msg = append(msg, recNote)
	}
	if docsRange {
		subject := fmt.Sprintf("docs(tasks): %s в Check", p.ID)
		if _, err := taskMove(root, p.ID, "check", "-m", subject, "--clean-commit"); err != nil {
			return "", fmt.Errorf("слито, но доска не переведена: %w", err)
		}
		hash, err := git(root, "rev-parse", "--short", "HEAD")
		if err != nil {
			return "", err
		}
		msg = append(msg, fmt.Sprintf("поезд задачу не везёт: ветка меняет только docs/; %s в Check, коммит %s", p.ID, hash))
		if autonomousOn(root) {
			if note := checkRunNote(root, []string{p.ID}); note != "" {
				msg = append(msg, note)
			}
		}
	}
	if !docsRange {
		if now, _, err := trainTasks(root, main, b); err == nil {
			if len(now) > 0 {
				msg = append(msg, "в поезде: "+strings.Join(now, ", "))
			}
			if !slices.Contains(now, p.ID) {
				msg = append(msg, "предупреждение: задача "+p.ID+" слита и не попала в поезд; проверьте запись слияния и последний связанный коммит перед выкатом")
			}
		}
		if busy, err := checkQueue(root, main, b); err == nil && len(busy) > 0 {
			msg = append(msg, "очередь занята: "+strings.Join(busy, ", ")+"; она удерживает публикацию и выкат")
		}
	}
	if note := wakeNote(root); note != "" {
		msg = append(msg, note)
	}
	if note := syncWindowTree(root, main); note != "" {
		msg = append(msg, note)
	}
	msg = append(msg, "слияние завершено локально; публикация отдельной командой shipctl push")
	if p.Push || p.Deploy != "" {
		msg = append(msg, "запрошенный пуш или выкат перенесён на отдельные команды shipctl push и shipctl ship")
	}
	if note, ok := plannext.Advice(root, p.ID); ok {
		msg = append(msg, note)
	}
	return strings.Join(msg, "\n"), nil
}

type ShipParams struct {
	Deploy string // явная команда выката; пустую подхватывает .devkit/deploy.local
	Push   bool
	Drain  bool // разлив: чистые отказы молчат нулём вместо ошибки (LLD DK-306)
}

// cmdShip продолжает выпуск опубликованного состава либо готовит следующий
// поезд. Для проекта без origin сохранён локальный выпуск.
// Под --drain отсутствие работы и занятость очереди выходят без ошибки.
// Неудача опубликованного выпуска сохраняется в попытке для повторной сверки.
func cmdShip(root string, p ShipParams) (string, error) {
	// Запуск из worktree допустим, но выкат и доска живут в основном дереве.
	root, _, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	if corpActive(root) {
		return "", corpRefused("ship")
	}
	if p.Deploy != "" {
		if err := os.MkdirAll(filepath.Join(root, ".devkit"), 0755); err != nil {
			return "", fmt.Errorf("каталог замка выката не создан: %w", err)
		}
	}
	unlock, err := acquireLock(root, lockWho("ship", ""))
	if err != nil {
		// Занятость конвейера под --drain это состыковка с чужим заходом
		// (merge, ship, разлив от close), а не поломка: сторожок, чей тик
		// попал в чужое окно, отступает тихо. Аномалии замка глушить нельзя.
		if errors.Is(err, errLockBusy) {
			stageQueue(root, queueTrain(root), "shipctl ship ждёт замок конвейера")
			return drainOr(p.Drain, err)
		}
		return "", err
	}
	defer unlock()
	if err := guardAttempt(root); err != nil {
		return "", err
	}
	main, err := preflightMain(root)
	if err != nil {
		return "", err
	}
	// Тег точки выката подтягивается до расчёта очереди и состава поезда,
	// под уже взятым замком: чужой выкат в origin по отставшему тегу считался
	// бы ждущим и ронял бы ship воротами strays либо занятой очередью (DK-1251).
	if err := syncDeployTag(root); err != nil {
		return "", err
	}
	if err := publication.Recover(root, "refs/heads/"+main); err != nil {
		return "", fmt.Errorf("сверить публикацию: %w", err)
	}
	if pending, err := pendingPublication(root, main); err != nil {
		return "", err
	} else if pending != nil {
		return releasePublication(root, main, *pending, p)
	}

	current, err := git(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	boardRef := ""
	if current != main {
		boardRef, err = git(root, "rev-parse", "refs/heads/"+main)
		if err != nil {
			return "", err
		}
	}
	b, err := loadBoardRef(root, boardRef)
	if err != nil {
		return "", err
	}
	protected, _, err := trainTasks(root, main, b)
	if err != nil {
		return "", err
	}
	for _, row := range b.sects["in-progress"] {
		_, pending, err := movePendingAt(root, boardRef, row.ID)
		if err != nil {
			return "", err
		}
		if pending {
			protected = append(protected, row.ID)
		}
	}
	initial, err := shipUIAdmissions(root, boardRef, protected)
	if err != nil {
		return "", err
	}
	if err := requireCleanShip(root, protected); err != nil {
		return "", err
	}
	if err := confirmUIAdmissions(root, initial...); err != nil {
		return "", err
	}
	if boardRef != "" {
		tip, err := git(root, "rev-parse", "refs/heads/"+main)
		if err != nil {
			return "", err
		}
		if tip != boardRef {
			return "", fmt.Errorf("ветка %s изменилась перед выкатом. Повторите shipctl ship", main)
		}
		if _, err := git(root, "checkout", main); err != nil {
			return "", err
		}
	}
	var msg []string
	// После проверки допуска и чекаута доводим оставшиеся переводы прошлого
	// выката. Строка с такой пометкой стоит в In progress и может уже
	// выпасть из окна поезда. Этот шаг идёт перед расчётом очереди и
	// выкатом нового состава, иначе пустой поезд скрыл бы незавершённый
	// переход в Check (DK-781).
	done, left, err := finishPendingMoves(root, main, p, b)
	if err != nil {
		return "", err
	}
	msg = append(msg, done...)
	tailNote := strings.Join(done, "\n")
	// withTail дописывает отчёт о доведённых переходах к тем исходам
	// дальнейшей проверки, которые проходят через него.
	withTail := func(out string, err error) (string, error) {
		switch {
		case tailNote == "":
			return out, err
		case err != nil:
			return "", fmt.Errorf("%s\n%w", tailNote, err)
		case out == "":
			return tailNote, nil
		}
		return tailNote + "\n" + out, nil
	}
	if len(left) > 0 {
		return withTail("", fmt.Errorf("перевод в Check не доведён: %s; поезд не поедет дальше, пока эти строки стоят на проде без Check: починить причину отказа и повторить shipctl ship",
			strings.Join(left, ", ")))
	}
	if len(done) > 0 {
		// Доска обновлена локально, по ней пересчитываются очередь и состав.
		if b, err = loadBoard(root); err != nil {
			return "", err
		}
	}
	// Состав и UI-допуски берутся из одного снимка после доведения DK-781.
	shipSHA, err := git(root, "rev-parse", "refs/heads/"+main+"^{commit}")
	if err != nil {
		return "", err
	}
	baseSHA, baseErr := git(root, "rev-parse", "--verify", deployTag+"^{commit}")
	if baseErr != nil {
		baseSHA = ""
	}
	b, err = loadBoardRef(root, shipSHA)
	if err != nil {
		return "", err
	}
	busy, err := checkQueue(root, shipSHA, b)
	if err != nil {
		return "", err
	}
	if len(busy) > 0 {
		return withTail(drainOr(p.Drain, errors.New(queueCheckHint(b, busy))))
	}
	train, strays, err := trainTasksFrom(root, baseSHA, shipSHA, b)
	if err != nil {
		return "", err
	}
	if len(strays) > 0 {
		return withTail("", fmt.Errorf("код в окне выката, а задача не в In progress: %s; вернуть задачу в In progress или откатить её коммиты, иначе они уедут на прод без Check", strayList(strays)))
	}
	if len(train) == 0 {
		if tailNote != "" {
			return tailNote, nil
		}
		return drainOr(p.Drain, fmt.Errorf("поезд пуст: после точки последнего выката нет слитых задач (копит их merge --train)"))
	}
	admissions, err := releaseAdmissions(root, shipSHA, b, train)
	if err != nil {
		var hold *dependencyWait
		if errors.As(err, &hold) {
			return withTail(drainOr(p.Drain, err))
		}
		return withTail("", err)
	}
	deploy, err := resolveDeploy(root, p.Deploy)
	if err != nil {
		return "", err
	}
	// Компоненты определяются по тому же диапазону, что состав поезда.
	// Ошибка раскладки останавливает его до публикации и выката.
	var comps []deployComponent
	if p.Deploy == "" && deploy.autonomous {
		paths, perr := mergeRangePaths(root, baseSHA, shipSHA)
		if perr != nil {
			return "", perr
		}
		if comps, err = matchComponents(root, paths); err != nil {
			return withTail(drainOr(p.Drain, err))
		}
	}
	if err := freshMain(root, main); err != nil {
		return "", err
	}
	artifact, err := drainArtifact(root, shipSHA)
	if err != nil {
		return "", err
	}
	if p.Drain {
		failed, err := readDrainFailure(root)
		if err != nil {
			return "", fmt.Errorf("запись неудачного выката не прочитана: %w", err)
		}
		if failed.Artifact == artifact {
			return withTail(drainOr(true, fmt.Errorf("выкат того же артефакта (%s) ранее не прошёл: %s; повтор вручную: shipctl ship", strings.Join(failed.Tasks, ", "), failed.Reason)))
		}
	}
	if err := confirmUIAdmissions(root, admissions...); err != nil {
		return withTail("", err)
	}
	rememberFailure := func(reason string) string {
		if err := saveDrainFailure(root, drainFailure{Artifact: artifact, Tasks: train, Reason: reason}); err != nil {
			return "\nзапись неудачного выката не сохранена: " + err.Error()
		}
		return ""
	}
	list := strings.Join(train, ", ")
	for _, id := range train {
		stageOpen(root, id, stage.Deploy, "shipctl ship, поезд: "+list)
		defer stageClose(root, id, stage.Deploy)
	}
	if deploy.warn != "" {
		msg = append(msg, "предупреждение: "+deploy.warn)
	}
	if len(train) > 5 {
		msg = append(msg, fmt.Sprintf("предупреждение: в поезде %d задач(и), больше 3-5 не копят, регресс без сценария ищется перебором состава", len(train)))
	}
	_, originErr := git(root, "config", "--get", "remote.origin.url")
	if originErr == nil || p.Push {
		result, err := publishMain(root, main, mainPublicationOptions{
			expectedSHA: shipSHA, autonomous: deploy.autonomous, explicitDeploy: p.Deploy != "",
		})
		if err != nil {
			return withTail(drainOr(p.Drain, err))
		}
		if result.Request != nil {
			return withTail(result.Message, nil)
		}
		published, err := pendingPublication(root, main)
		if err != nil {
			return withTail("", err)
		}
		if published == nil {
			return withTail("", fmt.Errorf("нет подтверждённой публикации состава %s, выкат не запущен", list))
		}
		note, err := releasePublication(root, main, *published, p)
		if err != nil {
			return withTail("", err)
		}
		return withTail(result.Message+"\n"+note, nil)
	}
	// Перед локальной установкой сверяем ссылки и файлы состава.
	for ref, expected := range map[string]string{"HEAD^{commit}": shipSHA, "refs/heads/" + main + "^{commit}": shipSHA, deployTag + "^{commit}": baseSHA} {
		actual, e := git(root, "rev-parse", "--verify", ref)
		if e != nil || actual != expected {
			return "", fmt.Errorf("%s изменился после выбора состава; выкат не запускался, повторите shipctl ship", ref)
		}
	}
	if err := requireCleanShip(root, train); err != nil {
		return "", err
	}
	var attempt deployAttempt
	machineDeploy := len(comps) > 0 || deploy.run != ""
	if machineDeploy {
		attempt, err = newAttempt(baseSHA, shipSHA, train)
		if err != nil {
			return "", fmt.Errorf("попытка выката не создана: %w", err)
		}
		if err = saveAttempt(root, attempt); err != nil {
			return "", fmt.Errorf("намерение выката не записано, установка не запускалась: %w", err)
		}
	}
	switch {
	case len(comps) > 0:
		// Компоненты катятся по очереди в порядке конфига, первый провал
		// останавливает остальные (решение «двое», DK-894).
		done, failedComp, out, timedOut, rerr := runComponents(root, comps, deploy.timeout)
		if rerr != nil {
			short, full := deployProblem(failedComp.Command, timedOut, deploy.timeout)
			guardNote := rememberFailure("компонент " + failedComp.Name + " " + short)
			outSummary := cmdoutFrame(root, "deploy-"+failedComp.Name, out)
			doneNote := ""
			if len(done) > 0 {
				doneNote = "; уже выкачены: " + strings.Join(done, ", ")
			}
			if p.Drain {
				note := failNote(root, train[0], fmt.Sprintf("компонент %s %s", failedComp.Name, short), false)
				return "", fmt.Errorf("выкат поезда, компонент %s %s, задачи остаются в In progress%s: %w\n%s%s", failedComp.Name, full, doneNote, rerr, outSummary, note+guardNote)
			}
			note := notify(root, train[0], fmt.Sprintf("%s: выкат поезда, компонент %s %s (%s)", filepath.Base(root), failedComp.Name, short, list), full+"\n"+outSummary)
			return "", fmt.Errorf("выкат поезда, компонент %s %s, задачи остаются в In progress%s: %w\n%s%s", failedComp.Name, full, doneNote, rerr, outSummary, note+guardNote)
		}
		msg = append(msg, fmt.Sprintf("поезд выкачен по компонентам (%s): %s", list, strings.Join(done, ", ")))
	case deploy.run != "":
		if out, timedOut, err := runShellLimit(root, deploy.run, deploy.timeout, nil); err != nil {
			short, full := deployProblem(deploy.run, timedOut, deploy.timeout)
			guardNote := rememberFailure(short)
			outSummary := cmdoutFrame(root, "deploy", out)
			if p.Drain {
				note := failNote(root, train[0], short, false)
				return "", fmt.Errorf("выкат поезда %s, задачи остаются в In progress: %w\n%s%s", full, err, outSummary, note+guardNote)
			}
			note := notify(root, train[0], fmt.Sprintf("%s: выкат поезда %s (%s)", filepath.Base(root), short, list), full+"\n"+outSummary)
			return "", fmt.Errorf("выкат поезда %s, задачи остаются в In progress: %w\n%s%s", full, err, outSummary, note+guardNote)
		}
		msg = append(msg, fmt.Sprintf("поезд выкачен (%s)", list))
	case deploy.manual != "":
		msg = append(msg, fmt.Sprintf("поезд собран (%s), выкат за пользователем (%s)", list, deploy.manual))
	default:
		msg = append(msg, fmt.Sprintf("поезд собран (%s), выкат за пользователем, по плейбуку проекта", list))
	}
	if machineDeploy {
		attempt.Step = "installed"
		if err = saveAttempt(root, attempt); err != nil {
			return "", fmt.Errorf("установка прошла, результат попытки не записан: %w", err)
		}
	}
	// Тег отмечает локальную точку успешной установки или передачи выката человеку.
	tagRef := main
	if machineDeploy {
		tagRef = attempt.SHA
	}
	if _, err := git(root, "tag", "--no-sign", "-f", deployTag, tagRef); err != nil {
		return "", err
	}
	if err := clearDrainFailure(root); err != nil {
		msg = append(msg, "запись неудачного выката не удалена: "+err.Error())
	}
	msg = append(msg, "тег "+deployTag+" сдвинут локально")

	// Перевод идёт построчно после машинного выката или передачи его человеку.
	// Если одна строка осталась в In progress, остальные всё равно переводятся.
	// Отказ сохраняется в разделе «Выкат». Следующий ship доведёт переход
	// после завершения или ручной сверки попытки (DK-781).
	var moved, stuck []string
	for _, id := range train {
		if _, err := taskMove(root, id, "check"); err != nil {
			stuck = append(stuck, id)
			if e := recordMovePending(root, id, err.Error()); e != nil {
				msg = append(msg, fmt.Sprintf("пометка о недоведённом переводе %s не записана: %v", id, e))
			}
			msg = append(msg, fmt.Sprintf("перевод %s в Check отбит: %v", id, err))
			continue
		}
		moved = append(moved, id)
	}
	commitMsg := fmt.Sprintf("docs(tasks): %s в Check поездом", strings.Join(moved, ", "))
	if len(moved) == 0 {
		commitMsg = fmt.Sprintf("docs(tasks): %s выкачены, перевод в Check отбит", strings.Join(stuck, ", "))
	}
	hash, err := commitBoard(root, commitMsg, train...)
	if err != nil {
		return "", err
	}

	if len(moved) > 0 {
		msg = append(msg, fmt.Sprintf("доска: %s в Check, коммит %s", strings.Join(moved, ", "), hash))
	}
	if len(stuck) > 0 {
		msg = append(msg, fmt.Sprintf("выкачено, но в In progress осталось: %s (пометка в «Выкате» файла задачи); починить причину отказа и повторить shipctl ship, он доведёт перевод", strings.Join(stuck, ", ")))
	}
	if machineDeploy {
		attempt.Step = "complete"
		if err = saveAttempt(root, attempt); err != nil {
			return "", fmt.Errorf("завершение попытки не записано: %w", err)
		}
	}
	// Проверяющего поднимает автономный ship --drain при успешном переходе
	// хотя бы одной строки в Check. Разлив зовут сторожок и taskctl close.
	// Обычный вызов ship оставляет подтверждение перевода в своём окне.
	// Строки без отметки прогона подхватит следующий обход.
	// Флаг Drain действует и при явном запуске из консоли.
	if p.Drain && deploy.autonomous && len(moved) > 0 {
		if note := checkRunNote(root, moved); note != "" {
			msg = append(msg, note)
		}
	}
	if note := syncWindowTree(root, main); note != "" {
		msg = append(msg, note)
	}
	if len(moved) > 0 {
		msg = append(msg, nextAfterShipment(root, b, moved))
	}
	return strings.Join(msg, "\n"), nil
}

// finishPendingMoves доводит перевод строк, чей код уже на проде, а move
// отбили ворота: такая строка помечена в разделе «Выкат» своего файла задачи
// и до перевода не видна ни очереди, ни составу поезда (DK-781). Перевод идёт
// построчно: прошедшая уезжает в Check и гасит пометку, отбитая остаётся с ней
// и приходит вторым списком, чтобы ship назвал её и дальше не поехал.
func finishPendingMoves(root, main string, p ShipParams, b *board) (notes, left []string, err error) {
	var pending []string
	for _, r := range b.sects["in-progress"] {
		_, ok, err := movePending(root, r.ID)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			pending = append(pending, r.ID)
		}
	}
	if len(pending) == 0 {
		return nil, nil, nil
	}
	var moved []string
	for _, id := range pending {
		if _, e := taskMove(root, id, "check"); e != nil {
			left = append(left, id)
			notes = append(notes, fmt.Sprintf("перевод %s в Check снова отбит: %v", id, e))
			continue
		}
		if e := recordMoveDone(root, id); e != nil {
			notes = append(notes, fmt.Sprintf("пометка о недоведённом переводе %s не снята: %v", id, e))
		}
		moved = append(moved, id)
	}
	if len(moved) == 0 {
		return notes, left, nil
	}
	list := strings.Join(moved, ", ")
	hash, err := commitBoard(root, fmt.Sprintf("docs(tasks): %s в Check, хвост прошлого выката", list), pending...)
	if err != nil {
		return nil, nil, err
	}
	notes = append(notes, fmt.Sprintf("хвост прошлого выката доведён: %s в Check, коммит %s", list, hash))
	// После доведения статусов пытаемся синхронизировать чистую доску.
	doPush := p.Push
	if d, e := resolveDeploy(root, p.Deploy); e == nil && d.autonomous {
		doPush = true
	}
	if doPush {
		note, err := syncBoardPush(root, main)
		if err != nil {
			notes = append(notes, fmt.Sprintf("синхронизация доски после перевода ждёт: %v", err))
		} else {
			notes = append(notes, note)
		}
	}
	return notes, left, nil
}

// freshMain ловит отставший клон до необратимых шагов слияния: на origin
// доска могла уехать вперёд (например, другая машина поставила задачу в
// Check), а локальная копия об этом не знает. Без origin проверки нет,
// локальный проект сверять не с чем.
func freshMain(root, main string) error {
	if _, err := git(root, "config", "--get", "remote.origin.url"); err != nil {
		return nil
	}
	if out, err := git(root, "fetch", "origin", main); err != nil {
		return fmt.Errorf("git fetch origin не прошёл, состояние origin неизвестно:\n%s", cmdoutFrame(root, "git-fetch", out))
	}
	if _, err := git(root, "merge-base", "--is-ancestor", "origin/"+main, main); err != nil {
		return fmt.Errorf("локальный %s отстал от origin/%s, сначала подтянуть его (git pull --rebase)", main, main)
	}
	return nil
}

type RevertParams struct {
	ID     string
	Test   string // команда тестов после отката, пустая пропускает прогон
	Msg    string // своё сообщение коммита-отката вместо «revert: ...»
	Push   bool
	Resume bool
	Renew  bool
}

// taskCommits собирает коммиты задачи, новые первыми: записанные разделом
// «Выкат» и найденные по её ID, стоящему в subject первым.
// Коммиты, трогающие только доску и файлы задач, не откатываются: состояние
// доски двигает taskctl, а не git revert.
func taskCommits(root, main, id string) ([]string, error) {
	log, err := git(root, "log", main, "--format=%H%x09%s")
	if err != nil {
		return nil, err
	}
	rec, err := mergedShas(root, id)
	if err != nil {
		return nil, err
	}
	var shas []string
	for _, ln := range strings.Split(log, "\n") {
		sha, subj, ok := strings.Cut(ln, "\t")
		if !ok || (!ownsSubject(subj, id) && !inRecord(rec, sha)) {
			continue
		}
		// Прошлый откат задачи это граница: всё старше него либо уже
		// откачено, либо относится к прошлым заходам на ту же задачу.
		// Распознавание общее с составом поезда, включая откаты с кастомным
		// -m: иначе второй заход откатил бы и прошлый откат, и старую правку.
		if isRevertSubject(subj) {
			break
		}
		files, err := git(root, "show", "--name-only", "--pretty=", sha)
		if err != nil {
			return nil, err
		}
		if boardOnly(root, files) {
			continue
		}
		shas = append(shas, sha)
	}
	return shas, nil
}

// docsOnly шире boardOnly: коммит не трогает ничего за пределами docs/.
// Разбор общий с воротами закрытия taskctl (internal/merged): слияние одной
// доки выкатом не считается у обеих утилит сразу.
// Для отката это разные вещи: правку LLD или README revert возвращает вместе
// с кодом (boardOnly), но на прод она не влияет и грузом выката не считается.
func docsOnly(files string) bool { return merged.DocsOnly(files) }

// rangeDocsOnly отвечает, лежит ли весь диапазон коммитов под docs/. От
// codeCommits он отличается множеством, а не признаком: там окно выката и
// коммиты, отобранные по ID задачи, здесь весь слитый диапазон ветки, где
// чужих коммитов быть не может. Пустой диапазон бескодовым не считается:
// сливать было нечего, и молча переводить такую задачу в Check нельзя.
func rangeDocsOnly(root, from, to string) (bool, error) {
	log, err := git(root, "log", from+".."+to, "--format=%H")
	if err != nil {
		return false, err
	}
	if log == "" {
		return false, nil
	}
	for _, sha := range strings.Split(log, "\n") {
		files, err := git(root, "show", "--name-only", "--pretty=", sha)
		if err != nil {
			return false, err
		}
		if !docsOnly(files) {
			return false, nil
		}
	}
	return true, nil
}

// catchUpLimit ограничивает число доборов ff. Упёрлись в потолок значит main
// меняется быстрее, чем идёт слияние, и повторять его бесконечно бессмысленно.
const catchUpLimit = 3

func mergeReflogAction(id, source string) string {
	return "shipctl merge " + id + " from " + source
}

func mergeFastForward(root, candidate, id, source string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	return gitrun.RunRawEnv(root, []string{"merge", "--ff-only", candidate},
		[]string{"GIT_REFLOG_ACTION=" + mergeReflogAction(id, source)}, limit)
}

// ffCatchUp уводит main на ветку fast-forward, переживая коммиты доски, легшие
// в main за время прогона тестов: такой коммит идёт мимо замка конвейера
// (его кладёт taskctl соседней сессии) и оставляет ветку позади. Пока уехавшее
// это только доска, ff добирается повторным ребейзом без повторного прогона:
// тесты такой дельты не касаются. Возвращает обе границы слитого диапазона
// и число доборов.
func ffCatchUp(root, workDir, wt, main, branch, id string) (string, string, int, error) {
	for catchUps := 0; ; catchUps++ {
		// preSha переснимается на каждом заходе: со старым recordMerge записал бы
		// в файл задачи чужие коммиты доски, а тег поезда втащил бы их в окно
		// выката.
		preSha, err := git(root, "rev-parse", "HEAD")
		if err != nil {
			return "", "", catchUps, err
		}
		candidate, err := git(root, "rev-parse", branch)
		if err != nil {
			return "", "", catchUps, err
		}
		if _, err := mergeRecordPreflight(root, preSha, candidate, id); err != nil {
			return "", "", catchUps, err
		}
		out, ffErr := mergeFastForward(root, candidate, id, candidate)
		if ffErr == nil {
			return preSha, candidate, catchUps, nil
		}
		refused := fmt.Errorf("fast-forward не прошёл:\n%s", cmdoutFrame(root, "git-merge", strings.TrimSpace(out+"\n"+ffErr.Error())))
		if catchUps == catchUpLimit {
			return "", "", catchUps, fmt.Errorf("%v\nдоборов ребейза сделано %d, main меняется быстрее, чем идёт слияние: повторить merge", refused, catchUps)
		}
		// Дельту уехавшего main наивным preSha..main не увидеть: preSha снят уже
		// после уезда, и диапазон пуст. Считаем от merge-base ветки и main.
		base, err := git(root, "merge-base", "HEAD", branch)
		if err != nil {
			return "", "", catchUps, refused
		}
		board, err := rangeBoardOnly(root, base, "HEAD")
		if err != nil {
			return "", "", catchUps, err
		}
		if !board {
			return "", "", catchUps, refused
		}
		// Без worktree ветка к этому моменту не в чекауте, там стоит main.
		// Ребейз чекаутит её сам, а выход отсюда обязан вернуть дерево на main,
		// как оставляет его красный ff.
		if wt == "" {
			if _, err := git(root, "checkout", branch); err != nil {
				return "", "", catchUps, err
			}
		}
		rebaseOut, rebaseErr := git(workDir, "rebase", main)
		if rebaseErr != nil {
			git(workDir, "rebase", "--abort")
		}
		if rebaseErr == nil {
			rebaseErr = reviewAuditGate(workDir, branchTaskID(workDir), true, "")
		}
		if wt == "" {
			if _, err := git(root, "checkout", main); err != nil {
				return "", "", catchUps, err
			}
		}
		if rebaseErr != nil {
			return "", "", catchUps, fmt.Errorf("после повторного ребейза на %s: %w\n%s", main, rebaseErr, cmdoutFrame(workDir, "git-rebase", rebaseOut))
		}
	}
}

// rangeBoardOnly отвечает, состоит ли диапазон целиком из коммитов доски.
// Признак тут уже, чем docsOnly: тестовый набор самого devkit читает docs/
// (doctor --layout ловит там код-файлы), и дельта «весь docs/» провезла бы
// красноту мимо прогона. Пустой диапазон доборным не считается: уезда не было,
// и красный ff говорит о другом.
func rangeBoardOnly(root, from, to string) (bool, error) {
	log, err := git(root, "log", from+".."+to, "--format=%H")
	if err != nil {
		return false, err
	}
	if log == "" {
		return false, nil
	}
	for _, sha := range strings.Split(log, "\n") {
		files, err := git(root, "show", "--name-only", "--pretty=", sha)
		if err != nil {
			return false, err
		}
		if !boardOnly(root, files) {
			return false, nil
		}
	}
	return true, nil
}

// commitRevert keeps the tested snapshot tied to the staged Git inverse.
func commitRevert(root, parent, id, msg string, shas []string) (string, error) {
	unlock, err := publication.LockLocal(root)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := requireClean(root); err != nil {
		return "", err
	}
	head, err := git(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if head != parent {
		return "", fmt.Errorf("ветка изменилась после выбора коммитов; повторить shipctl revert")
	}
	// A single commit leaves no partial rollback when an inverse conflicts.
	if out, err := git(root, append([]string{"revert", "--no-commit"}, shas...)...); err != nil {
		git(root, "revert", "--abort")
		return "", fmt.Errorf("revert в конфликте, чинить форвард-фиксом:\n%s", cmdoutFrame(root, "git-revert", out))
	}
	st, err := git(root, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "", err
	}
	if st == "" {
		git(root, "revert", "--quit")
		return "", fmt.Errorf("изменения коммитов %s уже откачены, дерево не поменялось", id)
	}
	tree, err := git(root, "write-tree")
	if err != nil {
		return "", err
	}
	if _, err := git(root, "commit", "-m", msg); err != nil {
		return "", err
	}
	commit, err := git(root, "log", "-1", "--format=%H %P %T")
	if err != nil {
		return "", err
	}
	fields := strings.Fields(commit)
	if len(fields) != 3 || fields[1] != parent || fields[2] != tree {
		return "", fmt.Errorf("коммит отката отличается от подготовленного; сверить локальный состав перед публикацией")
	}
	return fields[0], nil
}

func requireRevertTree(root, main, rollback string) error {
	branch, branchErr := git(root, "symbolic-ref", "--quiet", "HEAD")
	head, headErr := git(root, "rev-parse", "--verify", "HEAD^{commit}")
	if branchErr != nil || headErr != nil || branch != "refs/heads/"+main || head != rollback {
		return fmt.Errorf("основное дерево изменилось после подготовки отката %s; сверить main и состояние выката", rollback)
	}
	return requireClean(root)
}

func cmdRevert(root string, p RevertParams) (string, error) {
	// Как в ship: откат делается в основном дереве, откуда бы ни запустили.
	root, _, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	if corpActive(root) {
		return "", corpRefused("revert")
	}
	unlock, err := acquireLock(root, lockWho("revert", p.ID))
	if err != nil {
		return "", err
	}
	defer unlock()
	if (p.Renew && !p.Resume) || (p.Resume && (p.Test != "" || p.Msg != "")) {
		return "", fmt.Errorf("возобновление: shipctl revert %s --resume [--renew]", p.ID)
	}
	if p.Resume {
		return resumeRevert(root, p)
	}
	// Полная чистота, а не сужение до файлов задачи, как у merge и smoke
	// (DK-720): revert коммитит без явных путей (git commit -m msg ниже, без
	// --), в один коммит с тем, что revert --no-commit застал в индексе.
	// Чужое незакоммиченное уехало бы в этот коммит вместе с откатом.
	main, err := preflight(root)
	if err != nil {
		return "", err
	}
	if _, err := git(root, "checkout", main); err != nil {
		return "", err
	}
	parent, err := git(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	shas, err := taskCommits(root, parent, p.ID)
	if err != nil {
		return "", err
	}
	if len(shas) == 0 {
		return "", fmt.Errorf("на %s нет коммитов кода %s ни в записи файла задачи, ни по ID в subject, откатывать нечего (форвард-фикс?)", main, p.ID)
	}
	// Откат правок только под docs/ (LLD, дока) прода не касается: повторный
	// выкат не нужен, а при копящемся поезде он увёз бы туда чужой код.
	docsRevert := true
	for _, sha := range shas {
		files, err := git(root, "show", "--name-only", "--pretty=", sha)
		if err != nil {
			return "", err
		}
		if !docsOnly(files) {
			docsRevert = false
			break
		}
	}
	// Задача из невыкаченного поезда до прода не доехала: откат нужен только в
	// git, а повторный выкат увёз бы на прод остальной поезд раньше времени.
	// Считается до коммита-отката (после него задача из поезда уже выбыла), и
	// ошибки здесь не глотаются: это защитный контур, fail-open на аварийном
	// пути кончился бы как раз преждевременным выкатом.
	// Осиротевшая задача (код в окне, строка не в In progress) считается так
	// же: её код тоже не доехал до прода, и повторный выкат при её откате
	// увёз бы туда остальной поезд.
	inTrain := false
	bTrain, err := loadBoard(root)
	if err != nil {
		return "", err
	}
	tr, strayRows, err := trainTasks(root, main, bTrain)
	if err != nil {
		return "", err
	}
	for _, id := range tr {
		inTrain = inTrain || id == p.ID
	}
	for _, s := range strayRows {
		inTrain = inTrain || s.ID == p.ID
	}
	var short []string
	for _, sha := range shas {
		short = append(short, sha[:7])
	}
	msg := p.Msg
	if msg == "" {
		msg = fmt.Sprintf("revert: %s откат %s", p.ID, strings.Join(short, ", "))
	}
	rollback, err := commitRevert(root, parent, p.ID, msg, shas)
	if err != nil {
		return "", err
	}
	if p.Test != "" {
		if err := requireRevertTree(root, main, rollback); err != nil {
			return "", err
		}
		if out, err := runShell(root, p.Test); err != nil {
			return "", fmt.Errorf("тесты после отката красные:\n%s", cmdoutFrame(root, "test", out))
		}
	}
	var revert *verifiedRevert
	if p.Test != "" && !docsRevert {
		if err := requireClean(root); err != nil {
			return "", err
		}
		revert = &verifiedRevert{ID: p.ID, Parent: parent, Commit: rollback, Sources: shas}
	}
	out := []string{fmt.Sprintf("откачено коммитов: %d (%s)", len(shas), strings.Join(short, ", "))}
	return finishRevert(root, main, rollback, p, bTrain, revertScope{inTrain: inTrain, docsOnly: docsRevert}, out, revert)
}

func resumeRevert(root string, p RevertParams) (string, error) {
	main, err := preflight(root)
	if err != nil {
		return "", err
	}
	r, err := readVerifiedRevert(root)
	if err != nil {
		return "", err
	}
	if r == nil || r.ID != p.ID || r.Ref != "refs/heads/"+main {
		return "", fmt.Errorf("нет сохранённой проверенной компенсации %s", p.ID)
	}
	if err := requireRevertTree(root, main, r.Commit); err != nil {
		return "", err
	}
	b, err := loadBoardRef(root, r.Commit)
	if err != nil {
		return "", err
	}
	out := []string{fmt.Sprintf("проверенный откат %s %s", p.ID, r.Commit)}
	return finishRevert(root, main, r.Commit, p, b, revertScope{}, out, r)
}

type revertScope struct {
	inTrain  bool
	docsOnly bool
}

func finishRevert(root, main, rollback string, p RevertParams, bTrain *board, scope revertScope, out []string, revert *verifiedRevert) (string, error) {
	// Открытый запрос согласия удерживает публикацию отката, даже если
	// включена автономия. Повторный выкат требует опубликованного отката.
	plan, err := resolveDeploy(root, "")
	if err != nil {
		return "", err
	}
	cfg, err := loadDeployConfig(root)
	if err != nil {
		return "", err
	}

	if plan.warn != "" {
		out = append(out, "предупреждение: "+plan.warn)
	}
	// Откат чинит прод и ждать не может, поэтому строки с ребром на
	// откаченную задачу, чья работа уже в main, он не трогает, а называет
	// (решение 3 LLD DK-933).
	if deps, err := dependentsInMain(root, bTrain, p.ID); err != nil {
		out = append(out, fmt.Sprintf("строки с ребром на %s не проверены: %v", p.ID, err))
	} else if len(deps) > 0 {
		out = append(out, fmt.Sprintf("в main осталась работа строк с ребром на %s (%s): откат их не трогает, нужен ли им код %s, по коммитам не видно, и откатывать ли их следом, решает откатывающий (shipctl revert <ID>)",
			p.ID, strings.Join(deps, "; "), p.ID))
	}
	options := mainPublicationOptions{
		autonomous: plan.autonomous && !p.Resume, expectedSHA: rollback, renew: p.Renew, revert: revert, rollback: true,
		localRollback: scope.inTrain || scope.docsOnly,
	}
	doPush := p.Push || plan.autonomous || p.Resume
	var receipt *publication.Record
	if _, err := git(root, "config", "--get", "remote.origin.url"); err == nil || doPush {
		result, err := publishMain(root, main, options)
		switch {
		case errors.Is(err, errRollbackJoinsTrain):
			doPush = false
			out = append(out, err.Error())
		case err != nil:
			return "", fmt.Errorf("откат сохранён локально, повторный выкат ждёт публикации: %w", err)
		default:
			out = append(out, result.Message)
		}
		if result.Request != nil {
			if revert != nil && revert.matches(result.Request) {
				out = append(out, revert.resumeHint())
			}
			return strings.Join(out, "\n"), nil
		}
		if result.Record != nil && result.Record.PublishedSHA == rollback {
			receipt = result.Record
		}
		if receipt != nil && receipt.ObservedSHA != rollback {
			return "", fmt.Errorf("origin продвинулся после публикации отката %s; повторный выкат не запускался", rollback)
		}
		if p.Resume && (!revert.compensated || receipt == nil) {
			return "", fmt.Errorf("публикация проверенной компенсации %s не подтверждена; сверить origin и состояние выката", rollback)
		}
		if err := verifyRevertRecipient(root, p.ID, receipt); err != nil {
			return "", fmt.Errorf("повторный выкат не запускался: %w", err)
		}
	}

	// The transport may run Git hooks that advance the local branch. Install
	// only while the primary checkout still contains the published rollback.
	if err := requireRevertTree(root, main, rollback); err != nil {
		return "", fmt.Errorf("повторный выкат не запускался: %w", err)
	}
	compensated := options.revert != nil && options.revert.compensated
	if compensated {
		// The destination tag proves this task was deployed, even if this
		// clone had a stale tag when it inspected the train.
		scope.inTrain = false
	}
	var attempt deployAttempt
	var observed *release.Attempt
	pushedRelease := releaseByPush(cfg) || (receipt != nil && receipt.ReleaseMode == release.ByRevertPush)
	switch {
	case scope.docsOnly:
		out = append(out, "откачены только правки под docs/, прод не менялся, повторный выкат не нужен")
	case scope.inTrain:
		out = append(out, "задача была в поезде и до прода не доехала, повторный выкат не нужен")
	case pushedRelease:
		if receipt == nil {
			return "", fmt.Errorf("сверка выката отката ждёт подтверждённой публикации %s", rollback)
		}
		if len(receipt.Apps) == 0 {
			scope.docsOnly = true
			out = append(out, "опубликованный откат не меняет приложение")
			break
		}
		observed, err = observeRevertRelease(root, *receipt, cfg)
		if err != nil {
			return "", fmt.Errorf("сверка выпуска опубликованного отката %s: %w", rollback, err)
		}
		out = append(out, "выпуск опубликованного отката подтверждён")

	case plan.run != "":
		if compensated {
			attempt, err = newAttempt(revert.Deployed, rollback, []string{p.ID})
			if err != nil {
				return "", err
			}
			if err := saveAttempt(root, attempt); err != nil {
				return "", fmt.Errorf("повторный выкат не запускался, журнал не записан: %w", err)
			}
		}
		if o, timedOut, err := runShellLimit(root, plan.run, plan.timeout, nil); err != nil {
			short, full := deployProblem(plan.run, timedOut, plan.timeout)
			oSummary := cmdoutFrame(root, "deploy", o)
			note := notify(root, p.ID, fmt.Sprintf("%s: повторный выкат %s %s", filepath.Base(root), p.ID, short), full+"\n"+oSummary)
			return "", fmt.Errorf("откат закоммичен, но повторный выкат %s:\n%s%s", full, oSummary, note)
		}
		if attempt.ID != "" {
			attempt.Step = "installed"
			if err := saveAttempt(root, attempt); err != nil {
				return "", fmt.Errorf("результат повторного выката не записан в журнал: %w", err)
			}
		}
		out = append(out, "повторный выкат прошёл")
	case plan.manual != "":
		out = append(out, "повторный выкат за пользователем ("+plan.manual+")")
	default:
		out = append(out, "прод чинится выкатом откатанного "+main+" по плейбуку проекта")
	}
	// Повторный выкат двигает deployed по тем же условиям, что ship.
	// У задачи из поезда и у документной правки версия остаётся прежней.
	if err := requireRevertTree(root, main, rollback); err != nil {
		return "", fmt.Errorf("результат повторного выката не записан: %w", err)
	}
	if err := verifyRevertRecipient(root, p.ID, receipt); err != nil {
		return "", fmt.Errorf("результат повторного выката не записан: %w", err)
	}
	moveTag := observed != nil || (!scope.inTrain && !scope.docsOnly && (compensated || hasTag(root)))
	if moveTag {
		if _, err := git(root, "tag", "--no-sign", "-f", deployTag, rollback); err != nil {
			return "", err
		}
	}
	// Откат вернул прод к прежнему состоянию, значит провал проверки погашен.
	// Признак снимается отдельной командой и независимо от секции: перевод в
	// In progress его не трогает (гасит только перевод в Check), а между
	// провалом и откатом задачу могли поставить на блокер. Обе правки доски
	// идут одним коммитом.
	if b, err := loadBoard(root); err == nil && b.sectOf(p.ID) != "" {
		var done []string
		cleared := failedOf(b, p.ID) != ""
		if cleared {
			if _, err := taskFailClear(root, p.ID); err != nil {
				return "", err
			}
		}
		if b.sectOf(p.ID) != "in-progress" {
			if _, err := taskMove(root, p.ID, "in-progress"); err != nil {
				return "", err
			}
			done = append(done, "обратно в In progress")
		}
		if cleared {
			done = append(done, "признак провала снят откатом")
		}
		if len(done) > 0 {
			joined := strings.Join(done, ", ")
			hash, err := commitBoard(root, fmt.Sprintf("docs(tasks): %s %s", p.ID, joined), p.ID)
			if err != nil {
				return "", err
			}
			note := ""
			if cleared {
				// Признак погашен, но занявшая очередь задача могла остаться
				// в Check: выкат за ней проверен, очередь держит она. «Свободна»
				// рядом с занятой очередью врала бы, поэтому свободна только
				// при честном пустом checkQueue.
				if busy, err := checkQueue(root, main, b); err == nil && len(busy) == 0 {
					note = ", очередь выката свободна"
				} else {
					note = fmt.Sprintf(", очередь держит %s (проверен выкат за откаченной задачей, признак провала больше её не держит)", strings.Join(busy, ", "))
				}
			}
			out = append(out, fmt.Sprintf("доска: %s %s%s, коммит %s", p.ID, joined, note, hash))
		}
	}
	if doPush {
		var tagErr error
		if moveTag && receipt != nil {
			tagErr = publication.PushReleaseTag(root, *receipt, deployTag)
		} else if moveTag {
			tagErr = pushTagAt(root, rollback)
		} else {
			tagErr = pushTag(root)
		}
		if tagErr != nil {
			return "", tagErr
		}
		note, err := syncBoardPush(root, main)
		if err != nil {
			return "", fmt.Errorf("откат завершён, синхронизация доски ждёт: %w", err)
		}
		out = append(out, note)
	}
	if observed != nil {
		observed.Complete = true
		if err := release.Save(root, *receipt, *observed); err != nil {
			return "", fmt.Errorf("завершение повторного выката не записано: %w", err)
		}
	}

	if attempt.ID != "" {
		attempt.Step = "complete"
		if err := saveAttempt(root, attempt); err != nil {
			return "", fmt.Errorf("завершение повторного выката не записано: %w", err)
		}
	}
	if note := syncWindowTree(root, main); note != "" {
		out = append(out, note)
	}
	return strings.Join(out, "\n"), nil
}
