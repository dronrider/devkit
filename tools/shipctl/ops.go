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

	"github.com/dronrider/devkit/internal/boardpush"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/frame"
	"github.com/dronrider/devkit/internal/freshtree"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/merged"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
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
func runShellLimit(root, cmdStr string, limit time.Duration, env []string) (string, bool, error) {
	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.Dir = root
	cmd.Env = env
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

func taskMove(root, id, target string) (string, error) {
	out, err := exec.Command("taskctl", "-C", root, "move", id, target).CombinedOutput()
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
		// Компоненты, которые задел дифф этой ветки, печатаются тут же, рядом
		// с самой веткой: то же требование, что у merge (DK-894), только для
		// предпросмотра до слияния.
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
	// Хвост прошлого выката: код уехал на прод, а перевод строки отбили
	// ворота, и она осталась в In progress с пометкой в разделе «Выкат».
	// Между заходами ship узнать об этом больше неоткуда, а строка всё это
	// время стоит на проде без Check.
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
		out = append(out, fmt.Sprintf("очередь занята: %s в Check с выкатом без отметки smoke, сначала прогон агентской части сценария и shipctl smoke %s либо проверка и taskctl close", strings.Join(busy, ", "), busy[0]))
	case len(strays) > 0:
		// вердикт не печатается: строка аномалии уже сказала, что merge и
		// ship будут отказывать, «очередь свободна» рядом с ней врала бы.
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

	// Решение по выкату берётся из resolveDeploy, а не из сырого конфига:
	// иначе status и merge разъезжаются, как только логика меняется.
	plan, err := resolveDeploy(root, "")
	if err != nil {
		return "", err
	}
	if plan.warn != "" {
		out = append(out, "предупреждение: "+plan.warn)
	}
	cfg, err := loadDeployConfig(root)
	if err != nil {
		return "", err
	}
	switch {
	// Раскладка компонентов вытесняет одиночную команду: без неё plan.run
	// пуст (single deploy обычно не заведён рядом с компонентами), а «команды
	// нет» здесь было бы неправдой, компоненты и есть команды выката.
	case len(cfg.Components) > 0 && plan.autonomous:
		out = append(out, fmt.Sprintf("выкат: автономный (autonomous=true), раскладка компонентов в %s (%s), merge и ship катят задетые по очереди",
			deployConfigPath, strings.Join(componentNames(cfg.Components), ", ")))
	case len(cfg.Components) > 0:
		out = append(out, fmt.Sprintf("выкат: за пользователем (autonomous=false), раскладка компонентов в %s (%s)",
			deployConfigPath, strings.Join(componentNames(cfg.Components), ", ")))
	case plan.run != "":
		out = append(out, "выкат: автономный (autonomous=true), команда из "+deployConfigPath+", merge катит и пушит сам")
	case plan.manual != "":
		out = append(out, "выкат: за пользователем (autonomous=false), команда есть в "+deployConfigPath)
	case plan.autonomous:
		out = append(out, "выкат: по плейбуку проекта, команды нет в "+deployConfigPath+", но merge автономный и пушит сам")
	default:
		out = append(out, "выкат: команды нет в "+deployConfigPath+", остаётся за пользователем")
	}
	// Последней строкой идёт следующий шаг конвейера: status гоняют ровно
	// перед решением «сливать или ждать», и ответ на этот вопрос должен лежать
	// в выводе, а не собираться в голове из веток и очереди.
	st := pipelineState{train: train, autonomous: plan.autonomous}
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
	out = append(out, nextStep(st))
	return strings.Join(out, "\n"), nil
}

// deployTag отмечает точку последнего выката на main. Состав поезда (слито,
// но не выкачено) вычисляется из git по окну deployTag..main, а не хранится
// на доске: git переживает клоны и вторую машину, и доске не нужна ещё одна
// пометка. Тег двигает cmdShip; пока тега нет, поезд не заводился.
const deployTag = "deployed"

func hasTag(root string) bool {
	_, err := git(root, "rev-parse", "--verify", deployTag)
	return err == nil
}

// pushTag отправляет тег точки выката вместе с обычным пушем: без него вторая
// машина считает уже выкаченное всё ещё стоящим в поезде. -f, потому что тег
// двигается с каждым выкатом. Без origin и без тега пушить нечего.
func pushTag(root string) error {
	if !hasTag(root) {
		return nil
	}
	if _, err := git(root, "config", "--get", "remote.origin.url"); err != nil {
		return nil
	}
	if out, err := git(root, "push", "-f", "origin", deployTag); err != nil {
		return fmt.Errorf("тег %s не запушен (%s), повторить: git push -f origin %s", deployTag, out, deployTag)
	}
	return nil
}

// syncDeployTag подтягивает тег точки выката из origin до расчёта состава:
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
	out, err := git(root, "ls-remote", "origin", "refs/tags/"+deployTag)
	if err != nil {
		return fmt.Errorf("git ls-remote origin не прошёл, состояние тега %s неизвестно:\n%s", deployTag, cmdoutFrame(root, "git-ls-remote", out))
	}
	sha, _, _ := strings.Cut(out, "\t")
	if sha = strings.TrimSpace(sha); sha == "" {
		return nil
	}
	// Объект тега скачивается до сравнения: без него не проверить предка
	// чужого коммита и не поставить тег на несуществующий объект.
	if out, err := git(root, "fetch", "--no-tags", "origin", "refs/tags/"+deployTag); err != nil {
		return fmt.Errorf("git fetch origin не прошёл, тег %s не скачан:\n%s", deployTag, cmdoutFrame(root, "git-fetch", out))
	}
	remote, err := git(root, "rev-parse", "--verify", sha+"^{commit}")
	if err != nil {
		return err
	}
	local, lerr := git(root, "rev-parse", "--verify", deployTag+"^{commit}")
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

func finishSingleDeploy(root, installed string, push bool) error {
	if push {
		if err := syncDeployTag(root); err != nil {
			return err
		}
	}
	if !hasTag(root) {
		return nil
	}
	current, err := git(root, "rev-parse", "--verify", deployTag+"^{commit}")
	if err != nil {
		return err
	}
	if _, err := git(root, "merge-base", "--is-ancestor", installed, current); err == nil && current != installed {
		return nil
	}
	if _, err := git(root, "merge-base", "--is-ancestor", current, installed); err != nil {
		return fmt.Errorf("точка выката и установленный снимок разошлись: %w", err)
	}
	if push {
		ref := "refs/tags/" + deployTag
		out, err := git(root, "ls-remote", "--refs", "origin", ref)
		if err != nil {
			return err
		}
		expected, _, _ := strings.Cut(out, "\t")
		if expected != "" && expected != current && expected != installed {
			if _, err := git(root, "merge-base", "--is-ancestor", expected, installed); err != nil {
				return fmt.Errorf("тег %s изменился после сверки установленного снимка: %w", deployTag, err)
			}
		}
		if _, err := git(root, "push", "--force-with-lease="+ref+":"+expected, "origin", installed+":"+ref); err != nil {
			return err
		}
	}
	_, err = git(root, "tag", "--no-sign", "-f", deployTag, installed)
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
	if hasTag(root) {
		return trainTasksFrom(root, deployTag, main, b)
	}
	state, err := firstDeployOnBoard(root, main, b)
	if err != nil {
		return nil, nil, err
	}
	return trainTasksFrom(root, state.base, main, b)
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
	deployed, err := deployedIn(root, main, b, "check")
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
	return deployedIn(root, main, b, "in-progress", "blocked")
}

// deployedIn отбирает из перечисленных секций задачи с выкаченным кодом.
func deployedIn(root, main string, b *board, sects ...string) ([]string, error) {
	var rows []row
	for _, s := range sects {
		rows = append(rows, b.sects[s]...)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ref := main
	if hasTag(root) {
		ref = deployTag
	}
	log, err := git(root, "log", ref, "--format=%H%x09%s")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(log, "\n")
	var busy []string
	for _, r := range rows {
		rec, err := mergedShas(root, r.ID)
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

var errMergeMainChanged = errors.New("fast-forward не прошёл: main изменился, повторить слияние с проверками на новой базе")

var errMainBehindOrigin = errors.New("локальная ветка отстала от origin")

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
	if p.Train && p.Deploy != "" {
		return "", fmt.Errorf("--train откладывает выкат до shipctl ship, вместе с --deploy он не имеет смысла")
	}
	primary, fromWT, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	root = primary
	if corpActive(root) {
		return "", corpRefused("merge")
	}
	if p.Deploy != "" {
		if err := os.MkdirAll(filepath.Join(root, ".devkit"), 0755); err != nil {
			return "", fmt.Errorf("каталог замка выката не создан: %w", err)
		}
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
	// Перевод в поездной режим при занятой очереди помнит, откуда он: отчёт
	// обязан объяснить отказ от выката, иначе тихое отсутствие выката
	// неотличимо от забытья.
	queueFallback := ""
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
	prepareMain := freshMain
	if p.queueStart != nil {
		prepareMain = fastForwardMainFromOrigin
	}
	// Тег точки выката подтягивается до расчёта очереди и состава поезда:
	// чужой выкат на другой машине уже в origin, а по отставшему тегу его код
	// попадает в окно deployed..main и роняет слияние воротами strays (DK-1251).
	// Слияние и так требует свежий origin (freshMain ниже), поэтому недоступный
	// origin отказывает здесь честной ошибкой, а не неверным составом.
	if !p.retryRegcheck {
		if err := syncDeployTag(root); err != nil {
			return "", err
		}
		if err := prepareMain(root, main); err != nil {
			return "", err
		}
	}
	baseSHA, err := git(root, "rev-parse", "refs/heads/"+main)
	if err != nil {
		return "", err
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
	failReason := failedOf(b, p.ID)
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
		if err := prepareMain(root, main); err != nil {
			return "", err
		}
		if current, err := git(root, "rev-parse", "refs/heads/"+main); err != nil {
			return "", err
		} else if current != baseSHA {
			return "", errMergeMainChanged
		}
	}
	// Занятая очередь держит выкат, а не main: инвариант «непроверенный выкат
	// один» сказан про прод. Слияние на прод ничего не везёт, оно
	// возвращается до блока выката, и очередь его не касается. Одиночный merge
	// выкатывает сам, поэтому при занятой очереди он не отказывает, а
	// переводит себя в поездной режим: ветка льётся в main и ждёт свободной
	// очереди вместе с накопленным поездом (DK-306, решение 3), сессии к тому
	// моменту может уже не быть, и получателя у события освобождения нет.
	if !p.Train {
		if busy, err := checkQueue(root, baseSHA, b); err != nil {
			return "", err
		} else if len(busy) > 0 {
			p.Train = true
			queueFallback = fmt.Sprintf("очередь занята: %s в Check с выкатом без отметки smoke, поэтому слияние поездное: ветка ждёт свободной очереди в main, выкат потом одним деплоем (shipctl ship); отметка прогона сценария (shipctl smoke %s) очередь освобождает\n", strings.Join(busy, ", "), busy[0])
		}
	}
	// Одиночный merge при непустом поезде увёз бы на прод чужие непроверенные
	// правки, а в Check перевёл только свою задачу: инвариант ломается молча.
	train, strays, err := trainTasks(root, baseSHA, b)
	if err != nil {
		return "", err
	}
	if len(strays) > 0 {
		return "", fmt.Errorf("код в окне выката, а задача не в In progress: %s; вернуть задачу в In progress или откатить её коммиты, иначе они уедут на прод без Check", strayList(strays))
	}
	if !p.Train && len(train) > 0 {
		p.Train = true
		queueFallback = fmt.Sprintf("в поезде %s, поэтому слияние поездное: общий выкат выполнит shipctl ship\n", strings.Join(train, ", "))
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
	// Конфиг выката проверяется до ребейза: ошибка после
	// прогона тестов и слияния стоила бы куда дороже, чем сейчас.
	deploy, err := resolveDeploy(root, p.Deploy)
	if err != nil {
		return "", err
	}
	// Раскладка компонентов бьёт уже посчитанный mergePaths, тем же списком,
	// каким проверялась чистота дерева выше. Явный --deploy это одна команда
	// пользователя прямо сейчас, ей раскладка не указ (решение «раскладка»,
	// DK-894); без autonomous компонент никто не катит, и путь мимо раскладки
	// подождёт, пока выкат правда станет автономным.
	var comps []deployComponent
	if !p.Train && p.Deploy == "" && deploy.autonomous {
		if comps, err = matchComponents(root, mergePaths); err != nil {
			return "", err
		}
	}
	if !p.Train && (len(comps) > 0 || deploy.run != "") {
		if err := guardAttempt(root); err != nil {
			return "", err
		}
		result, err := readFirstDeployResult(root)
		if err != nil {
			return "", fmt.Errorf("журнал первого выката не прочитан: %w", err)
		}
		if result.Task != "" {
			return "", fmt.Errorf("первый выкат %s ждёт публикации результата через shipctl ship", result.Task)
		}
	}
	// Ворота готовности проверяются до изменения ветки, в обоих режимах
	// слияния. Отдельные проверки допускают исключение из файла задачи.
	// У обязательного отчёта ревью своё условие: он должен пройти валидацию.
	// Файл задачи и отчёт читаются из чекаута исходной ветки.
	// Так отказ не запускает ребейз и прогон общего тест-набора.
	// Дифф ветки против main осмыслен до ребейза, поэтому ворота идут здесь.
	taskDoc := readTaskDoc(reviewRoot, p.ID)
	docsBranch, err := rangeDocsOnly(root, main, branch)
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
		warns = append(warns, trainWarnings(root, main, branch, b, p.ID, train)...)
	}
	warn := ""
	if len(warns) > 0 {
		warn = strings.Join(warns, "\n") + "\n"
	}
	// Поездное слияние возвращается до блока выката, поэтому его
	// предупреждение о конфиге едет здесь, вместе с преребейзными.
	if deploy.warn != "" && p.Train {
		warn += "предупреждение: " + deploy.warn + "\n"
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
	if _, err := git(workDir, "merge-base", "--is-ancestor", baseSHA, "HEAD"); err != nil {
		if admission.Enforced {
			testDir, err = candidate.rebase(before, baseSHA)
			if err != nil {
				return "", err
			}
		} else if out, err := git(workDir, "rebase", baseSHA); err != nil {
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
	// Пока шли тесты, другая копия могла опубликовать новый main. Проверяем
	// origin до локального fast-forward, записи слияния и уборки ветки.
	if err := freshMain(root, main); err != nil {
		return "", err
	}
	doPush := p.Push || deploy.autonomous
	var recordHash, landedCode string
	land := func(base, tested string) error {
		landedCode = tested
		if doPush {
			var err error
			recordHash, err = publishMergeCandidate(root, main, p.ID, base, tested, p.Train)
			return err
		}
		return mergeLocalCandidate(root, main, tested)
	}
	var preSha, mergedSHA string
	var catchUps int
	if admission.Enforced {
		preSha, mergedSHA, catchUps, err = candidate.merge(baseSHA, sha, wt == "", land)
	} else {
		if wt == "" {
			if _, err := git(root, "checkout", main); err != nil {
				return "", err
			}
		}
		preSha, catchUps, err = ffCatchUp(root, workDir, wt, main, branch, baseSHA, sha, land)
	}
	if err != nil {
		return "", err
	}
	expectedBranch := landedCode
	if admission.Enforced {
		expectedBranch = before
	}
	branchHead, err := git(root, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("%s слита в %s, но вершина ветки не подтверждена: %w", p.ID, main, err)
	}
	pendingBranch := branchHead != expectedBranch
	var wtNote string
	var cleanupErr error
	if pendingBranch {
		cleanupErr = fmt.Errorf("ветка продвинулась после проверки")
	} else if admission.Enforced {
		cleanupErr = candidate.prepareCleanup(branch, wt, mergedSHA)
		expectedBranch = mergedSHA
		pendingBranch = cleanupErr != nil
	}
	if cleanupErr != nil {
		wtNote = fmt.Sprintf("ветка %s осталась после слияния: %v", branch, cleanupErr)
	} else if wt != "" {
		// Копия окна не сносится: в ней живёт окно редактора, и удалённая
		// директория убивает окно вместе с сессией (DK-192). Дерево на задачу
		// одноразовое, у него хозяин субагент, и уборка там нужное свойство.
		if samePath(wt, windowTree(root)) {
			wtNote, pendingBranch = detachWorktree(root, wt, branch, expectedBranch)
		} else {
			wtNote, pendingBranch = removeWorktree(root, wt, branch, expectedBranch)
		}
	} else {
		if _, err := git(root, "update-ref", "-d", "refs/heads/"+branch, expectedBranch); err != nil {
			pendingBranch = true
			wtNote = fmt.Sprintf("ветка %s сохранена для следующего слияния", branch)
		}
	}
	if !pendingBranch {
		if tip, err := git(root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			pendingBranch = tip != expectedBranch
		}
	}
	if pendingBranch {
		if doPush && !p.Train {
			tip, err := git(root, "rev-parse", "HEAD")
			if err != nil {
				return "", err
			}
			state, err := firstDeployOnBoard(root, tip, b)
			if err != nil {
				return "", err
			}
			if slices.Contains(state.active, p.ID) {
				claim, err := readFirstDeployResult(root)
				if err != nil || claim.Task != p.ID || claim.Outcome != "prepared" {
					return "", fmt.Errorf("%s слита, подготовленная запись первого выката недоступна: %v", p.ID, err)
				}
				handoff := firstDeployHandoff(claim.Base, claim.SHA)
				if err := publishFirstDeployState(root, main, p.ID, claim.SHA, handoff, ""); err != nil {
					return "", fmt.Errorf("%s слита, передача первого выката в поезд не опубликована: %w", p.ID, err)
				}
				if err := clearPreparedFirstDeploy(root, p.ID, claim.SHA); err != nil {
					return "", fmt.Errorf("%s передана в поезд, журнал первого выката не снят: %w", p.ID, err)
				}
			}
		}
		p.Train = true
		queueFallback += fmt.Sprintf("ветка %s сохранена; выкат ждёт проверки оставшейся правки\n", branch)
	}
	// Коммит записи слияния под docs/ не меняет признак груза поезда.
	docsRange := false
	if p.Train {
		if docsRange, err = rangeDocsOnly(root, preSha, "HEAD"); err != nil {
			return "", err
		}
	}
	if !doPush {
		recordHash, err = recordMergeRange(root, p.ID, preSha, "HEAD", "")
		if err != nil {
			return "", fmt.Errorf("%s слита в %s, но коммиты не записаны в файл задачи: %v", p.ID, main, err)
		}
	}
	// У локального поездного слияния начало окна хранится в локальном теге.
	// При публикации тега начальную границу уже сохранил push.
	if p.Train && !docsRange {
		if _, err := git(root, "rev-parse", "--verify", deployTag); err != nil {
			state, err := firstDeployOnBoard(root, preSha, b)
			if err != nil {
				return "", err
			}
			if state.base == "" {
				state.base = preSha
			}
			if _, err := git(root, "tag", "--no-sign", deployTag, state.base); err != nil {
				return "", err
			}
		}
	}
	msg := []string{warn + queueFallback + fmt.Sprintf("%s слита в %s fast-forward", p.ID, main)}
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
	if recordHash != "" {
		msg = append(msg, fmt.Sprintf("коммиты задачи записаны в docs/tasks/%s.md, коммит %s", p.ID, recordHash))
	}
	if doPush {
		if err := pushTag(root); err != nil {
			return "", err
		}
		msg = append(msg, "код запушен")
	}
	// Перевод доски публикуется после выката.
	push := func(note, failed string) error {
		if !doPush {
			return nil
		}
		if _, err := boardpush.Push(root); err != nil {
			return fmt.Errorf("%s: %v", failed, err)
		}
		msg = append(msg, note)
		return nil
	}
	// Поездная задача с кодом остаётся в In progress до cmdShip.
	// Для изменений одной документации merge сам переводит строку в Check.
	// Пересчёт состава здесь чисто информационный, слияние уже необратимо, и
	// его ошибка не должна хоронить отчёт о том, что реально сделано.
	if p.Train {
		// Ветка не тронула ничего вне docs/: везти на прод нечего, очередь такая
		// задача не держит, и ship её не подберёт. Молчащая задача застряла бы в
		// In progress до тех пор, пока кто-нибудь не заметит, поэтому в Check её
		// переводит сам merge, как переводит бескодовую задачу одиночный merge.
		if docsRange && !pendingBranch {
			if _, err := taskMove(root, p.ID, "check"); err != nil {
				return "", fmt.Errorf("слито, но доска не переведена: %v", err)
			}
			hash, err := commitBoard(root, fmt.Sprintf("docs(tasks): %s в Check", p.ID), p.ID)
			if err != nil {
				return "", err
			}
			msg = append(msg, "поезд задачу не везёт: ветка не трогает ничего вне docs/, выката ей не нужно",
				fmt.Sprintf("доска: %s в Check, коммит %s", p.ID, hash))
			if err := push("доска запушена",
				"перевод в Check прошёл, но пуш доски не прошёл, повторить git push руками"); err != nil {
				return "", err
			}
			if deploy.autonomous {
				if note := checkRunNote(root, []string{p.ID}); note != "" {
					msg = append(msg, note)
				}
			}
			if note := wakeNote(root, p.Push || deploy.autonomous); note != "" {
				msg = append(msg, note)
			}
			if note := syncWindowTree(root, main); note != "" {
				msg = append(msg, note)
			}
			msg = append(msg, nextAfterMerge(b, []string{p.ID}))
			return strings.Join(msg, "\n"), nil
		}
		if now, _, err := trainTasks(root, main, b); err == nil {
			msg = append(msg, fmt.Sprintf("в поезде: %s; выкат поезда: shipctl ship", strings.Join(now, ", ")))
			// Слитая задача может выпасть из состава, если последний связанный
			// коммит распознан как откат. Связь по ID или SHA при этом существует.
			// Задачи вне состава ship не переводит в Check.
			// Предупреждение нужно до следующего выката: соответствующие
			// коммиты уже находятся в main.
			if !slices.Contains(now, p.ID) {
				msg = append(msg, fmt.Sprintf("предупреждение: задача %s слита и не попала в поезд. Проверьте запись слияния и последний связанный коммит до выката", p.ID))
			}
		} else {
			msg = append(msg, fmt.Sprintf("в поезде (состав не пересчитался: %v); выкат поезда: shipctl ship", err))
		}
		// Поездное слияние тоже кладёт работу в main: ждущие слияния
		// поднимаются сразу, а не выкатом поезда (DK-932).
		if note := wakeNote(root, p.Push || deploy.autonomous); note != "" {
			msg = append(msg, note)
		}
		msg = append(msg, "следующий шаг: добрать поезд следующей задачей либо выкатить его (shipctl ship): выкат и перевод строк доски идут на весь состав разом")
		return strings.Join(msg, "\n"), nil
	}
	if deploy.warn != "" && !p.Train {
		msg = append(msg, "предупреждение: "+deploy.warn)
	}
	installedSHA, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	firstDoc, err := readTaskDocAt(root, installedSHA, p.ID)
	if err != nil {
		return "", err
	}
	wasFirst := false
	for _, line := range taskform.SectionLines(firstDoc, taskform.Merged) {
		wasFirst = wasFirst || strings.HasPrefix(strings.TrimSpace(line), singleDeployNote)
	}
	prepared := firstDeployResult{}
	if wasFirst {
		prepared, err = readFirstDeployResult(root)
		if err != nil {
			return "", fmt.Errorf("запись первого выката недоступна: %w", err)
		}
		if prepared.Task != p.ID || prepared.SHA != installedSHA || prepared.Outcome != "prepared" {
			return "", fmt.Errorf("первый выкат %s остановлен: подготовленный SHA или задача изменились", p.ID)
		}
	}
	machineFirst := wasFirst && (len(comps) > 0 || deploy.run != "")
	rememberFirstOutcome := func(outcome string) error {
		if !machineFirst {
			return nil
		}
		prepared.Outcome = outcome
		return saveFirstDeployResult(root, prepared)
	}
	if err := rememberFirstOutcome("installing"); err != nil {
		if publishErr := publishFirstDeployState(root, main, p.ID, installedSHA, firstDeployHandoff(prepared.Base, installedSHA), ""); publishErr != nil {
			return "", fmt.Errorf("установка не запускалась: журнал недоступен (%v), передача в поезд не опубликована: %w", err, publishErr)
		}
		if clearErr := clearPreparedFirstDeploy(root, p.ID, installedSHA); clearErr != nil {
			return "", fmt.Errorf("установка не запускалась, задача передана в поезд, журнал не снят: %w", clearErr)
		}
		return "", fmt.Errorf("установка не запускалась, задача передана в поезд: журнал первого выката недоступен: %w", err)
	}
	deployFailed := func(cause error) error {
		if !machineFirst {
			return cause
		}
		if err := rememberFirstOutcome("unknown"); err != nil {
			return fmt.Errorf("%w; завершение команды не сохранено: %v", cause, err)
		}
		outcome := failedFirstDeployOutcome(prepared)
		if err := publishFirstDeployState(root, main, p.ID, installedSHA, outcome, ""); err != nil {
			return fmt.Errorf("%w; запись исхода первого выката не опубликована: %v", cause, err)
		}
		if err := fastForwardMainFromOrigin(root, main); err != nil {
			return fmt.Errorf("%w; исход опубликован, локальный main ждёт синхронизации: %v", cause, err)
		}
		if err := clearFirstDeployResult(root); err != nil {
			return fmt.Errorf("%w; журнал первого выката не снят: %v", cause, err)
		}
		return cause
	}
	switch {
	case len(comps) > 0:
		// При частичном выкате отчёт сохраняет имена компонентов,
		// которые завершились до сбоя.
		done, failedComp, out, timedOut, rerr := runComponents(root, comps, deploy.timeout)
		if rerr != nil {
			short, full := deployProblem(failedComp.Command, timedOut, deploy.timeout)
			outSummary := cmdoutFrame(root, "deploy-"+failedComp.Name, out)
			doneNote := ""
			if len(done) > 0 {
				doneNote = "; уже выкачены: " + strings.Join(done, ", ")
			}
			result := deployFailed(fmt.Errorf("слито, но компонент %s выкатом %s, задача остаётся в In progress%s:\n%s", failedComp.Name, full, doneNote, outSummary))
			note := notify(root, p.ID, fmt.Sprintf("%s: выкат %s, компонент %s %s", filepath.Base(root), p.ID, failedComp.Name, short), full+"\n"+outSummary)
			return "", fmt.Errorf("%w%s", result, note)
		}
		msg = append(msg, "выкат компонентов прошёл: "+strings.Join(done, ", "))
	case deploy.run != "":
		if out, timedOut, err := runShellLimit(root, deploy.run, deploy.timeout, nil); err != nil {
			short, full := deployProblem(deploy.run, timedOut, deploy.timeout)
			outSummary := cmdoutFrame(root, "deploy", out)
			result := deployFailed(fmt.Errorf("слито, но выкат %s, задача остаётся в In progress:\n%s", full, outSummary))
			note := notify(root, p.ID, fmt.Sprintf("%s: выкат %s %s", filepath.Base(root), p.ID, short), full+"\n"+outSummary)
			return "", fmt.Errorf("%w%s", result, note)
		}
		msg = append(msg, "выкат прошёл")
	case deploy.manual != "":
		msg = append(msg, "выкат за пользователем ("+deploy.manual+")")
	default:
		msg = append(msg, "выкат за пользователем, по плейбуку проекта")
	}
	if err := rememberFirstOutcome("installed"); err != nil {
		return "", fmt.Errorf("установка прошла, результат первого выката не сохранён: %w", err)
	}
	// Одиночный выкат это тоже точка последнего выката: если проект уже живёт
	// с поездами (тег есть), тег двигается и здесь, иначе окно поезда тащило
	// бы за собой давно выкаченные и закрытые задачи.
	if _, err := taskMove(root, p.ID, "check"); err != nil {
		if machineFirst {
			reason, _, _ := strings.Cut(err.Error(), "\n")
			receipt := installedFirstNote + installedSHA + "\n- " + movePendingNote + reason
			if publishErr := publishFirstDeployState(root, main, p.ID, installedSHA, receipt, ""); publishErr != nil {
				return "", fmt.Errorf("установка прошла, перевод в Check отбит: %v; итог установки не опубликован: %w", err, publishErr)
			}
			if tagErr := finishSingleDeploy(root, installedSHA, doPush); tagErr != nil {
				return "", fmt.Errorf("установку записали, точка выката не опубликована: %w", tagErr)
			}
			return "", fmt.Errorf("установка подтверждена, перевод в Check ждёт доведения: %w", err)
		}
		return "", fmt.Errorf("слито, но доска не переведена: %v", err)
	}
	var firstReceipt string
	if wasFirst {
		firstReceipt = manualFirstNote + installedSHA
		if machineFirst {
			firstReceipt = installedFirstNote + installedSHA
		}
		changed, err := editFirstDeploy(root, p.ID, singleDeployNote+prepared.Base, firstReceipt+"\n")
		if err != nil {
			return "", fmt.Errorf("доска переведена, результат первого выката не записан: %w", err)
		}
		if !changed {
			return "", fmt.Errorf("%s: запись о начале первого выката изменилась до публикации Check", p.ID)
		}
	}
	hash, err := commitBoard(root, fmt.Sprintf("docs(tasks): %s в Check", p.ID), p.ID)
	if err != nil {
		return "", err
	}
	msg = append(msg, fmt.Sprintf("доска: %s в Check, коммит %s", p.ID, hash))
	if failReason != "" {
		msg = append(msg, fmt.Sprintf("признак провала (%s) снят переводом в Check, очередь выката свободна", failReason))
	}
	if err := push("доска запушена",
		"выкат и перевод в Check прошли, публикация доски остановилась"); err != nil {
		return "", err
	}
	if err := finishSingleDeploy(root, installedSHA, doPush); err != nil {
		return "", fmt.Errorf("выкат и перевод в Check завершены, точка выката не опубликована: %w", err)
	}
	if wasFirst {
		if err := confirmFirstDeployState(root, main, p.ID, installedSHA, firstReceipt); err != nil {
			return "", err
		}
		if err := clearFirstDeployResult(root); err != nil {
			return "", fmt.Errorf("выкат опубликован, журнал первого выката не снят: %w", err)
		}
	}
	// Прогон сценария поднимается тут же: человека в окне у автономного выката
	// нет, и без подъёма строка стояла бы в Check до следующей живой сессии,
	// держа очередь непроверенного выката.
	if deploy.autonomous {
		if note := checkRunNote(root, []string{p.ID}); note != "" {
			msg = append(msg, note)
		}
	}
	// Работа задачи легла в main: строки, ждавшие её слияния, поднимаются тут
	// же (DK-932).
	if note := wakeNote(root, p.Push || deploy.autonomous); note != "" {
		msg = append(msg, note)
	}
	if note := syncWindowTree(root, main); note != "" {
		msg = append(msg, note)
	}
	msg = append(msg, nextAfterMerge(b, []string{p.ID}))
	return strings.Join(msg, "\n"), nil
}

type ShipParams struct {
	Deploy                string // явная команда выката; пустую подхватывает .devkit/deploy.local
	Push                  bool
	Drain                 bool // разлив: чистые отказы молчат нулём вместо ошибки (LLD DK-306)
	ResolveFirst, Outcome string
}

// cmdShip выкатывает задачи, слитые после предыдущего deployed, либо
// передаёт выкат человеку. Автоматический выкат может идти по компонентам.
// После этого команда сдвигает тег и переводит строки в Check по одной.
// Отказ перевода сохраняется в карточке для следующего вызова.
//
// Drain это разлив (LLD DK-306, решение 2): close и watch зовут задачу без
// сессии, получателя у ошибки «разливать нечего» нет, и четыре чистых отказа
// (пустой поезд, занятая очередь, сломанный прод, занятый чужим заходом
// конвейер) под --drain выходят нулём с сообщением вместо error. Провал
// деплоя в их число не входит: это не «нечего разливать», а поломка, и
// --drain сам ставит признак провала на первую задачу состава тем же
// суффиксом, что taskctl fail. Повтор того же груза сдерживает отдельная
// запись неудачного выката. Собственный notify() тут не зовётся:
// его шлёт taskFailSet через taskctl fail, и звать оба значило бы дублировать
// уведомление на одно и то же событие.
func cmdShip(root string, p ShipParams) (string, error) {
	// Запуск из worktree допустим, но выкат и доска живут в основном дереве.
	root, _, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	if corpActive(root) {
		return "", corpRefused("ship")
	}
	if p.Deploy != "" || p.ResolveFirst != "" || p.Outcome != "" {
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
	firstResult, err := readFirstDeployResult(root)
	if err != nil {
		return "", fmt.Errorf("журнал первого выката не прочитан: %w", err)
	}
	if firstResult.Task != "" {
		return resumeFirstDeployment(root, p, firstResult)
	}
	if p.ResolveFirst != "" || p.Outcome != "" {
		return resolveFirstDeployment(root, p)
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
	done, left, err := finishPendingMoves(root, p, b)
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
		// Доска уехала, а по ней считаются очередь и состав.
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
	b, err = loadBoardRef(root, shipSHA)
	if err != nil {
		return "", err
	}
	first, err := firstDeployOnBoard(root, shipSHA, b)
	if err != nil {
		return withTail("", err)
	}
	if len(first.active) > 0 {
		return withTail(drainOr(p.Drain, fmt.Errorf("занят одиночный выкат %s", strings.Join(first.active, ", "))))
	}
	if len(first.failed) > 0 {
		return withTail(drainOr(p.Drain, fmt.Errorf("исход первого выката %s неизвестен; подтвердить через shipctl ship --resolve-first %s --outcome installed или not-installed", strings.Join(first.failed, ", "), first.failed[0])))
	}
	if baseErr != nil {
		baseSHA = first.base
	}
	if first.installed != "" && (baseSHA == "" || baseSHA != first.installed) {
		if _, err := git(root, "merge-base", "--is-ancestor", baseSHA, first.installed); err == nil || baseSHA == "" {
			if baseErr == nil {
				if err := finishSingleDeploy(root, first.installed, false); err != nil {
					return withTail("", err)
				}
			}
			baseSHA = first.installed
		}
	}
	busy, err := checkQueue(root, shipSHA, b)
	if err != nil {
		return "", err
	}
	if len(busy) > 0 {
		return withTail(drainOr(p.Drain, fmt.Errorf("очередь занята: %s в Check с выкатом без отметки smoke; по RULES.board.md непроверенный выкат один, сначала прогон агентской части сценария и shipctl smoke %s либо проверка и taskctl close", strings.Join(busy, ", "), busy[0])))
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
	admissions, err := shipUIAdmissions(root, shipSHA, train)
	if err != nil {
		return withTail("", err)
	}
	branches, err := git(root, "for-each-ref", "--format=%(refname)", "refs/heads/")
	if err != nil {
		return withTail("", err)
	}
	for _, id := range train {
		if err := failureGate(b, id); err != nil {
			return withTail(drainOr(p.Drain, fmt.Errorf("состав поезда (%s) заблокирован: %w", strings.Join(train, ", "), err)))
		}
		for _, ref := range strings.Fields(branches) {
			branch := strings.TrimPrefix(ref, "refs/heads/")
			if !branchOfTask(branch, id) {
				continue
			}
			remaining, err := queueCode(root, shipSHA, ref)
			if err != nil {
				return withTail("", err)
			}
			if remaining != "" {
				return withTail(drainOr(p.Drain, fmt.Errorf("выкат ждёт проверки оставшейся правки %s в ветке %s", id, branch)))
			}
		}
	}
	// Ворота перевода спрашиваются до выката, а не после (DK-781): состав
	// переводится в Check уже с прода, и строка без сценария роняла там перевод
	// всей пачки, оставляя точку выката сдвинутой. Отказ называет строку, и
	// точка остаётся на месте: поезд стоит целым, чинить надо файл задачи.
	for _, id := range train {
		if err := taskMoveGate(root, id); err != nil {
			return withTail("", fmt.Errorf("состав поезда (%s) не проходит ворота перевода в Check, выкат не запускался:\n%v",
				strings.Join(train, ", "), err))
		}
	}
	deploy, err := resolveDeploy(root, p.Deploy)
	if err != nil {
		return "", err
	}
	// Компоненты считаются по тому же baseSHA..shipSHA, что и состав
	// поезда. Первый выкат может взять базу из записи задачи (DK-1822).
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
	doPush := p.Push || deploy.autonomous
	if baseErr != nil {
		if _, err := git(root, "tag", "--no-sign", deployTag, baseSHA); err != nil {
			return withTail("", err)
		}
	}
	push := func(note, failed string) error {
		if !doPush {
			return nil
		}
		if _, err := git(root, "push"); err != nil {
			return fmt.Errorf("%s: %v", failed, err)
		}
		msg = append(msg, note)
		return nil
	}
	if err := push("код запушен", "пуш не прошёл, выкат не запускался"); err != nil {
		return "", err
	}
	// Пуш может вызвать внешние хуки. До установки сверяем все ссылки,
	// по которым был выбран состав, и рабочие файлы ворот.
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
				note := failNote(root, train[0], fmt.Sprintf("компонент %s %s", failedComp.Name, short), doPush)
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
				note := failNote(root, train[0], short, doPush)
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
	// Тег двигается после успешных команд выката или передачи работы
	// человеку. Поезд с этой точки копится заново. Если включён пуш,
	// тег публикуется до правок статуса, чтобы общая точка выката
	// была видна другому чекауту.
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
	publicationOK := true
	if doPush {
		// При отказе пуша тега продолжаем перевод статусов и добавляем
		// ошибку в отчёт. Другой чекаут со старым тегом может обнаружить
		// уже переведённые строки вне состава поезда.
		if err := pushTag(root); err != nil {
			publicationOK = false
			msg = append(msg, err.Error())
			if machineDeploy {
				msg = append(msg, "попытка остаётся на шаге installed; перед следующим выкатом нужна сверка")
			}
		}
	} else {
		msg = append(msg, "тег "+deployTag+" сдвинут локально, при пуше руками добавить: git push -f origin "+deployTag)
	}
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
	if err := push("доска запушена",
		"выкат и перевод в Check прошли, но пуш доски не прошёл, повторить git push руками"); err != nil {
		return "", err
	}
	if machineDeploy && publicationOK {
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
		msg = append(msg, nextAfterMerge(b, moved))
	}
	return strings.Join(msg, "\n"), nil
}

// finishPendingMoves доводит перевод строк, чей код уже на проде, а move
// отбили ворота: такая строка помечена в разделе «Выкат» своего файла задачи
// и до перевода не видна ни очереди, ни составу поезда (DK-781). Перевод идёт
// построчно: прошедшая уезжает в Check и гасит пометку, отбитая остаётся с ней
// и приходит вторым списком, чтобы ship назвал её и дальше не поехал.
func finishPendingMoves(root string, p ShipParams, b *board) (notes, left []string, err error) {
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
	// Коммит доски уезжает в origin сразу: правило доски, а не вежливость,
	// и вторая машина иначе считает эти строки всё ещё непереведёнными.
	// Решение о пуше то же, что у самого выката, поэтому автономность
	// спрашивается у настроек деплоя, а её разбор ниже повторится с отчётом.
	doPush := p.Push
	if d, e := resolveDeploy(root, p.Deploy); e == nil && d.autonomous {
		doPush = true
	}
	if doPush {
		if _, e := git(root, "push"); e != nil {
			notes = append(notes, fmt.Sprintf("пуш доски после доводки перевода не прошёл, повторить git push руками: %v", e))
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
	remote := "refs/remotes/origin/" + main
	if _, err := git(root, "merge-base", "--is-ancestor", remote, main); err == nil {
		return nil
	}
	if _, err := git(root, "merge-base", "--is-ancestor", main, remote); err == nil {
		return fmt.Errorf("%w: %s нужно подтянуть командой git pull --ff-only", errMainBehindOrigin, main)
	}
	return fmt.Errorf("локальный %s разошёлся с origin/%s, нужно сверить историю до слияния", main, main)
}

// fastForwardMainFromOrigin подтягивает отставшую ветку в её чекауте.
// Git сохраняет локальные изменения и отказывает при расхождении.
func fastForwardMainFromOrigin(root, main string) error {
	err := freshMain(root, main)
	if !errors.Is(err, errMainBehindOrigin) {
		return err
	}
	if current, headErr := git(root, "rev-parse", "--abbrev-ref", "HEAD"); headErr != nil || current != main {
		return err
	}
	if out, err := git(root, "merge", "--ff-only", "--no-autostash", "refs/remotes/origin/"+main); err != nil {
		return fmt.Errorf("не удалось подтянуть %s из origin: %w\n%s", main, err, cmdoutFrame(root, "git-merge", out))
	}
	return nil
}

// Публикуем проверенный кандидат с записью слияния до изменения локального
// main. При отказе удалённого fast-forward ветка задачи остаётся в очереди.
func publishMergeCandidate(root, main, id, base, sha string, train bool) (string, error) {
	if _, err := git(root, "merge-base", "--is-ancestor", base, sha); err != nil {
		return "", errMergeMainChanged
	}
	firstBase := ""
	if base != sha && !hasTag(root) {
		documentation, err := rangeDocsOnly(root, base, sha)
		if err != nil {
			return "", err
		}
		if !documentation {
			b, err := loadBoardRef(root, base)
			if err != nil {
				return "", err
			}
			state, err := firstDeployOnBoard(root, base, b)
			if err != nil {
				return "", err
			}
			firstBase = state.base
			if firstBase == "" {
				firstBase = base
			}
			if state.installed != "" {
				if _, err := git(root, "merge-base", "--is-ancestor", firstBase, state.installed); err == nil {
					firstBase = state.installed
				}
			}
		}
	}
	tree, _, cleanup, err := freshtree.Make(root, sha, freshtree.MergePrefix)
	if err != nil {
		return "", err
	}
	defer cleanup()
	boundary := firstBase
	if train {
		boundary = ""
	}
	recordHash, err := recordMergeRange(tree, id, base, sha, boundary)
	if err != nil {
		return "", fmt.Errorf("не записаны коммиты слияния %s: %w", id, err)
	}
	target, err := git(tree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	paths, err := mergeRangePaths(root, base, target)
	if err != nil {
		return "", err
	}
	// taskctl двигает main под замком доски, отдельно от замка shipctl.
	// Держим его между сверкой базы и локальным fast-forward, чтобы запись
	// соседней задачи не разошлась с уже опубликованной вершиной.
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := requireCleanScoped(root, paths); err != nil {
		return "", err
	}
	if current, err := git(root, "rev-parse", "HEAD"); err != nil || current != base {
		return "", errMergeMainChanged
	}
	args := []string{"push", "origin", target + ":refs/heads/" + main}
	if train && firstBase != "" {
		// Иначе origin после успешного пуша и отказа локального ff
		// получит код без начала окна поезда.
		args = []string{"push", "--atomic", "origin", target + ":refs/heads/" + main, firstBase + ":refs/tags/" + deployTag}
	}
	if !train && firstBase != "" {
		existing, err := readFirstDeployResult(root)
		if err != nil {
			return "", fmt.Errorf("журнал первого выката не прочитан: %w", err)
		}
		if existing.Task != "" {
			return "", fmt.Errorf("первый выкат %s ждёт публикации результата через shipctl ship", existing.Task)
		}
		prepared := firstDeployResult{Task: id, Base: firstBase, SHA: target, Outcome: "prepared"}
		if err := saveFirstDeployResult(root, prepared); err != nil {
			return "", fmt.Errorf("первый выкат не опубликован: начальная запись журнала не сохранена: %w", err)
		}
	}
	if out, err := git(root, args...); err != nil {
		behind := freshMain(root, main)
		if !train && firstBase != "" && (behind == nil || errors.Is(behind, errMainBehindOrigin)) {
			// A failed transport can still have landed the claim. Keep the
			// journal unless the freshly fetched main proves otherwise.
			remote := "refs/remotes/origin/" + main
			if common, commonErr := git(root, "merge-base", remote, target); commonErr == nil && common != target {
				if clearErr := clearPreparedFirstDeploy(root, id, target); clearErr != nil {
					return "", fmt.Errorf("пуш %s не прошёл, ветка задачи сохранена, журнал не снят: %w", id, clearErr)
				}
			}
		}
		if errors.Is(behind, errMainBehindOrigin) {
			return "", behind
		}
		if out == "" {
			return "", fmt.Errorf("пуш %s не прошёл, ветка задачи сохранена: %w", id, err)
		}
		return "", fmt.Errorf("пуш %s не прошёл, ветка задачи сохранена:\n%s", id, cmdoutFrame(root, "git-push", out))
	}
	if train && firstBase != "" {
		if _, err := git(root, "tag", "--no-sign", deployTag, firstBase); err != nil {
			return "", fmt.Errorf("%s опубликована, локальная точка выката не записана: %w", id, err)
		}
	}
	if err := mergeLocalCandidate(root, main, target); err != nil {
		// The queue can take over an ordinary merge once its code is in
		// origin. Its first deployment still starts before that code.
		if !train && firstBase != "" {
			if publishErr := publishFirstDeployState(root, main, id, target, firstDeployHandoff(firstBase, target), ""); publishErr != nil {
				return "", fmt.Errorf("%s опубликована, локальный fast-forward не прошёл: %v; передача первого выката: %w", id, err, publishErr)
			}
			if clearErr := clearPreparedFirstDeploy(root, id, target); clearErr != nil {
				return "", fmt.Errorf("%s передана в поезд, журнал первого выката не снят: %w", id, clearErr)
			}
			if _, tagErr := git(root, "tag", "--no-sign", deployTag, firstBase); tagErr != nil {
				return "", fmt.Errorf("%s опубликована, локальный fast-forward не прошёл и граница выката не записана: %v; %w", id, tagErr, err)
			}
		}
		return "", fmt.Errorf("%s опубликована, выкат ждёт синхронизации локальной ветки: %w", id, err)
	}
	return recordHash, nil
}

// Исход первого одиночного выката публикуется в записи задачи поверх
// актуального main. Другие клоны читают её до запуска установки.
func publishFirstDeployState(root, main, id, published, state, previous string) error {
	claim, err := firstDeployClaim(root, published, id)
	if err != nil {
		return err
	}
	wanted, _, _ := strings.Cut(state, "\n")
	limit, err := gitrun.Timeout()
	if err != nil {
		return err
	}
	branch := "refs/heads/" + main
	var pushErr error
	for attempt := 0; attempt < 3; attempt++ {
		tip, actual, err := remoteFirstDeploy(root, main, id, published)
		if err != nil {
			return err
		}
		if actual == wanted {
			return nil
		}
		if actual != claim && (previous == "" || actual != previous) {
			return compareFirstDeployRecord(id, actual, wanted)
		}
		tree, _, cleanup, err := freshtree.Make(root, tip, freshtree.MergePrefix)
		if err != nil {
			return err
		}
		changed, err := editFirstDeploy(tree, id, actual, state+"\n")
		if err == nil && !changed {
			err = fmt.Errorf("%s: запись первого выката отсутствует в снимке origin", id)
		}
		if err == nil {
			_, err = commitPaths(tree, fmt.Sprintf("docs(tasks): %s состояние первого выката", id), []string{"docs/tasks/" + id + ".md"})
		}
		if err != nil {
			cleanup()
			return err
		}
		out, err := gitrun.RunRawEnv(tree, []string{"push", "--porcelain", "origin", "HEAD:" + branch}, []string{"LC_ALL=C"}, limit)
		cleanup()
		if err == nil {
			return confirmFirstDeployState(root, main, id, published, wanted)
		}
		if !boardpush.RemoteAdvanced(out, branch, err) {
			return err
		}
		pushErr = err
	}
	return fmt.Errorf("origin/%s продолжает меняться: %w", main, pushErr)
}

func mergeLocalCandidate(root, main, target string) error {
	if out, err := git(root, "merge", "--ff-only", "--no-autostash", target); err != nil {
		return fmt.Errorf("fast-forward не прошёл:\n%s", cmdoutFrame(root, "git-merge", out))
	}
	if head, err := git(root, "rev-parse", "refs/heads/"+main); err != nil || head != target {
		return fmt.Errorf("%s изменился во время локального слияния, выкат остановлен", main)
	}
	return nil
}

type RevertParams struct {
	ID   string
	Test string // команда тестов после отката, пустая пропускает прогон
	Msg  string // своё сообщение коммита-отката вместо «revert: ...»
	Push bool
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

// ffCatchUp уводит main на ветку fast-forward, переживая коммиты доски, легшие
// в main за время прогона тестов: такой коммит идёт мимо замка конвейера
// (его кладёт taskctl соседней сессии) и оставляет ветку позади. Пока уехавшее
// это только доска, ff добирается повторным ребейзом без повторного прогона:
// тесты такой дельты не касаются. Возвращает preSha того захода, на котором ff
// прошёл, и число доборов.
func ffCatchUp(root, workDir, wt, main, branch, base, tested string, land func(base, tested string) error) (string, int, error) {
	for catchUps := 0; ; catchUps++ {
		// preSha переснимается на каждом заходе: со старым recordMerge записал бы
		// в файл задачи чужие коммиты доски, а тег поезда втащил бы их в окно
		// выката.
		preSha, err := git(root, "rev-parse", "HEAD")
		if err != nil {
			return "", catchUps, err
		}
		if head, err := git(root, "rev-parse", "refs/heads/"+branch); err != nil || head != tested {
			return "", catchUps, fmt.Errorf("ветка %s изменилась после проверки, повторить слияние", branch)
		}
		if preSha == base {
			return preSha, catchUps, land(preSha, tested)
		}
		if catchUps == catchUpLimit {
			return "", catchUps, fmt.Errorf("%w; доборов ребейза сделано %d", errMergeMainChanged, catchUps)
		}
		if err := checkMergeCatchUp(root, base, preSha); err != nil {
			return "", catchUps, err
		}
		// Без worktree ветка к этому моменту не в чекауте, там стоит main.
		// Ребейз чекаутит её сам, а выход отсюда обязан вернуть дерево на main,
		// как оставляет его красный ff.
		if wt == "" {
			if _, err := git(root, "checkout", branch); err != nil {
				return "", catchUps, err
			}
		}
		rebaseOut, rebaseErr := git(workDir, "rebase", "--no-autostash", preSha)
		if rebaseErr != nil {
			unmerged, _ := git(workDir, "diff", "--name-only", "--diff-filter=U")
			git(workDir, "rebase", "--abort")
			if unmerged != "" {
				rebaseErr = fmt.Errorf("%w: %v", errRebaseConflict, rebaseErr)
			}
		}
		if rebaseErr == nil {
			rebaseErr = reviewAuditGate(workDir, branchTaskID(workDir), true, "")
		}
		if wt == "" {
			if _, err := git(root, "checkout", main); err != nil {
				return "", catchUps, err
			}
		}
		if rebaseErr != nil {
			return "", catchUps, fmt.Errorf("после повторного ребейза на %s: %w\n%s", main, rebaseErr, cmdoutFrame(workDir, "git-rebase", rebaseOut))
		}
		rebased, err := git(root, "rev-parse", "refs/heads/"+branch)
		if err != nil {
			return "", catchUps, err
		}
		files, err := git(root, "diff", "--name-only", "--no-renames", tested, rebased)
		if err != nil {
			return "", catchUps, err
		}
		if files != "" && !boardOnly(root, files) {
			return "", catchUps, fmt.Errorf("код кандидата изменился при доборе, повторить слияние с тестами")
		}
		tested = rebased
		base = preSha
	}
}

// Добор допустим только при движении вперёд по коммитам доски от базы,
// по которой выбирался режим слияния и готовился кандидат.
func checkMergeCatchUp(root, base, next string) error {
	if _, err := git(root, "merge-base", "--is-ancestor", base, next); err != nil {
		return errMergeMainChanged
	}
	board, err := rangeBoardOnly(root, base, next)
	if err != nil {
		return err
	}
	if !board {
		return errMergeMainChanged
	}
	return nil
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
	shas, err := taskCommits(root, main, p.ID)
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
	// Откат одним коммитом: последовательность revert-коммитов на середине
	// умеет падать в конфликт и оставлять прод полупочиненным.
	if out, err := git(root, append([]string{"revert", "--no-commit"}, shas...)...); err != nil {
		git(root, "revert", "--abort")
		return "", fmt.Errorf("revert в конфликте, чинить форвард-фиксом:\n%s", cmdoutFrame(root, "git-revert", out))
	}
	// Заглушка на случай, когда прошлый откат шёл с нераспознаваемым -m и
	// граница по subject его не увидела: пустой revert значит уже откачено.
	if st, _ := git(root, "status", "--porcelain", "--untracked-files=no"); st == "" {
		git(root, "revert", "--quit")
		return "", fmt.Errorf("изменения коммитов %s уже откачены, дерево не поменялось", p.ID)
	}
	msg := p.Msg
	var short []string
	for _, sha := range shas {
		short = append(short, sha[:7])
	}
	if msg == "" {
		msg = fmt.Sprintf("revert: %s откат %s", p.ID, strings.Join(short, ", "))
	}
	if _, err := git(root, "commit", "-m", msg); err != nil {
		return "", err
	}
	if p.Test != "" {
		if out, err := runShell(root, p.Test); err != nil {
			return "", fmt.Errorf("тесты после отката красные:\n%s", cmdoutFrame(root, "test", out))
		}
	}
	// Автономия действует и на аварийном пути, здесь она нужнее всего: без
	// пуша отката повторный pull-выкат утащил бы с origin как раз тот код,
	// который только что откатили.
	plan, err := resolveDeploy(root, "")
	if err != nil {
		return "", err
	}
	out := []string{fmt.Sprintf("откачено коммитов: %d (%s)", len(shas), strings.Join(short, ", "))}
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
	push := func(note, failed string) error {
		if !p.Push && !plan.autonomous {
			return nil
		}
		if _, err := git(root, "push"); err != nil {
			return fmt.Errorf("%s: %v", failed, err)
		}
		if err := pushTag(root); err != nil {
			return err
		}
		out = append(out, note)
		return nil
	}
	if err := push("откат запушен", "откат закоммичен, но пуш не прошёл, повторный выкат не запускался"); err != nil {
		return "", err
	}
	switch {
	case docsRevert:
		out = append(out, "откачены только правки под docs/, прод не менялся, повторный выкат не нужен")
	case inTrain:
		out = append(out, "задача была в поезде и до прода не доехала, повторный выкат не нужен")
	case plan.run != "":
		if o, timedOut, err := runShellLimit(root, plan.run, plan.timeout, nil); err != nil {
			short, full := deployProblem(plan.run, timedOut, plan.timeout)
			oSummary := cmdoutFrame(root, "deploy", o)
			note := notify(root, p.ID, fmt.Sprintf("%s: повторный выкат %s %s", filepath.Base(root), p.ID, short), full+"\n"+oSummary)
			return "", fmt.Errorf("откат закоммичен, но повторный выкат %s:\n%s%s", full, oSummary, note)
		}
		out = append(out, "повторный выкат прошёл")
	case plan.manual != "":
		out = append(out, "повторный выкат за пользователем ("+plan.manual+")")
	default:
		out = append(out, "прод чинится выкатом откатанного "+main+" по плейбуку проекта")
	}
	// Повторный выкат это тоже точка выката, тег двигается как в merge и ship.
	// У задачи из поезда и у документной правки прод не менялся, тег стоит
	// где стоял.
	if !inTrain && !docsRevert && hasTag(root) {
		if _, err := git(root, "tag", "--no-sign", "-f", deployTag, main); err != nil {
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
	if err := push("доска запушена", "откат и повторный выкат прошли, но пуш доски не прошёл, повторить git push руками"); err != nil {
		return "", err
	}
	if note := syncWindowTree(root, main); note != "" {
		out = append(out, note)
	}
	return strings.Join(out, "\n"), nil
}
