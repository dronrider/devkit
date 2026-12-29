package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/control"
	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/trace"
)

// gitRun оборачивает обычные вызовы git из taskctl: закрытый запрос учётки и
// предел времени на разговоре с remote живут в общем пакете (DK-697), и второй
// копии списка переменных тут заводить незачем.
func gitRun(root string, args ...string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	return gitrun.Run(root, args, limit)
}

func boardPath(root string) string   { return filepath.Join(root, "docs", "TASKS.md") }
func archivePath(root string) string { return filepath.Join(root, "docs", "TASKS-archive.md") }

// findRoot ищет корень репозитория (директорию с docs/TASKS.md) вверх от start.
// Перед подъёмом смотрит редирект корп-контура: в корп-клоне рабочие файлы
// лежат в боковой директории, и её называет ключ devkit.local (corp.go).
func findRoot(start string) (string, error) {
	if local := corpLocal(start); local != "" {
		return local, nil
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(boardPath(dir)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", corpRootErr(start)
		}
		dir = parent
	}
}

func checkCell(name, s string) error {
	if strings.ContainsAny(s, "|\n") {
		return fmt.Errorf("%s не может содержать «|» и переводы строк", name)
	}
	return nil
}

// checkReason это checkCell плюс запрет на квадратные скобки: причина
// блокировки приклеивается к заголовку суффиксом «[блок: ...]», и скобка в
// её тексте притворилась бы ещё одним суффиксом (например, границей
// «[после ...]»), которую разбор заголовка потом не отличит от настоящей.
func checkReason(reason string) error {
	if err := checkCell("причина", reason); err != nil {
		return err
	}
	if strings.ContainsAny(reason, "[]") {
		return fmt.Errorf("причина не может содержать «[» и «]»")
	}
	return nil
}

// parkPrefixes это первые слова машинных причин blocked (LLD DK-400, решение 2):
// «вопрос:» паркует задачу вопросом человека, и по ней строку будит сторожок
// devkitctl watch, «окружение:» ждёт неготовой среды задачи. Ревью чужого MR
// добавило к ним ещё два (LLD DK-756, решения 5 и 6): «автор:» ждёт ответа
// коллеги в тредах, и такую строку сторожок опрашивает через API трекера,
// «спор:» это стоп на отказе автора чинить блокирующее, и его снимает человек.
// Ожидание соседа (DK-932) добавило «слияние:» и «закрытие:» с ID предпосылки
// первым словом: такую строку поднимает обход ждущих (wake.go), когда
// предпосылка слита в main либо закрыта.
var parkPrefixes = []string{"вопрос", "окружение", "автор", "спор", classMerge, classClose}

// checkParkPrefix отбивает сломанный машинный префикс. «вопрос :», «вопрос -»,
// заглавная форма и ведущий пробел после неаккуратной вставки разбирались бы
// как проза, и припаркованная вопросом строка осталась бы в Blocked
// безнадзорной: сторожок ищет в причине ровно «вопрос:».
func checkParkPrefix(reason string) error {
	first := strings.TrimSpace(reason)
	if i := strings.IndexAny(first, " \t"); i >= 0 {
		first = first[:i]
	}
	first = strings.ToLower(strings.TrimSuffix(first, ":"))
	for _, p := range parkPrefixes {
		if first == p && !strings.HasPrefix(reason, p+":") {
			return fmt.Errorf("причина начинается со слова «%s», а машинный префикс пишется «%s: ...»: по нему сторожок devkitctl watch отличает строку, ждущую ответа", p, p)
		}
	}
	return nil
}

// taskGoalLink достаёт из файла задачи строку связи с целью: add кладёт её
// первой строкой под заголовком («Цель: [tasks/XR-900.md](tasks/XR-900.md)»).
// Потолок висящих вопросов считается на цель (LLD DK-400, решение 5), и цель
// строки узнаётся по этой строке. Пустая ссылка значит задачу вне цели,
// потолок её не держит.
func taskGoalLink(root, id string) string {
	body, err := os.ReadFile(taskFileAbs(root, id))
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(body), "\n") {
		if s := strings.TrimSpace(ln); strings.HasPrefix(s, "Цель:") {
			return s
		}
	}
	return ""
}

// parkedQuestions перечисляет висящие вопросы цели: строки в Blocked с
// причиной «вопрос:» и той же связью с целью, что у спрашивающей, в любой
// форме записи. Вышедшие из Blocked к ней не относятся, их будит сторожок.
func parkedQuestions(b *Board, root, goal string) []string {
	key := taskform.GoalKey(goal)
	var ids []string
	for _, r := range b.Rows {
		if r.Sect != SectBlocked {
			continue
		}
		_, _, _, _, _, _, _, _, _, _, blockSuf := splitTitle(r.Title)
		if !strings.HasPrefix(blockReason(blockSuf), "вопрос:") {
			continue
		}
		if taskform.GoalKey(taskGoalLink(root, r.ID)) == key {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// checkQuestionCeiling держит потолок висящих вопросов на цель (LLD DK-400,
// решение 5): при двух припаркованных вопросах новый не принимается, иначе
// человек вернётся к простыне вместо пачки. Отказавшему исполнителю остаётся
// правило доезжать до рубежа: вопрос пишется строкой в файл задачи, заход
// кончается, задача разбирается планировщиком на общих основаниях.
func checkQuestionCeiling(b *Board, root, id string) error {
	goal := taskGoalLink(root, id)
	if goal == "" {
		return nil
	}
	hanging := parkedQuestions(b, root, goal)
	if len(hanging) < questionCeiling() {
		return nil
	}
	return fmt.Errorf("вопросов висит %d из %d (%s): новый вопрос не принимается, доехать до ближайшего рубежа и записать вопрос строкой в файл задачи, ответ разберёт следующий заход",
		len(hanging), questionCeiling(), strings.Join(hanging, ", "))
}

// nextID берёт префикс из существующих строк, а на пустой доске из шапки
// «(префикс XX)», чтобы первая задача заводилась без --id. Черновики считаются
// наравне с доской и архивом: ID выдаётся им при заведении, чтобы на черновик
// можно было сослаться («оформи DK-073»), и занятый номер второй раз выдавать
// нельзя. Зарезервированные номера подготовленных задач считаются тем же
// счётом (DK-1564, решение 6): ключи полного вида в reserved заняты с
// сохранения разбора и освобождаются только применением решения.
func nextID(b *Board, a *Archive, drafts []Draft, reserved map[string]bool) (string, error) {
	prefix := b.Prefix
	max := 0
	scan := func(id string, num int) error {
		m := idRe.FindStringSubmatch(id)
		if prefix == "" {
			prefix = m[1]
		} else if prefix != m[1] {
			return fmt.Errorf("на доске и в архиве разные префиксы ID: %s и %s", prefix, m[1])
		}
		if num > max {
			max = num
		}
		return nil
	}
	for _, r := range b.Rows {
		if err := scan(r.ID, r.Num); err != nil {
			return "", err
		}
	}
	for _, r := range a.Rows {
		if err := scan(r.ID, r.Num); err != nil {
			return "", err
		}
	}
	for _, d := range drafts {
		if err := scan(d.ID, d.Num); err != nil {
			return "", err
		}
	}
	for id := range reserved {
		m := idRe.FindStringSubmatch(id)
		if m == nil {
			continue
		}
		num, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		if err := scan(id, num); err != nil {
			return "", err
		}
	}
	if prefix == "" {
		return "", fmt.Errorf("ни одной задачи и нет «(префикс XX)» в шапке доски, укажи --id явно")
	}
	return fmt.Sprintf("%s-%03d", prefix, max+1), nil
}

// reservedAll собирает занятые номера вокруг дерева: резервы prepared-файлов,
// закрепления общей области распределения и текущие номера основного чекаута
// (DK-1564). Локального снимка мало дважды: связанный worktree не видит
// незафиксированных номеров соседа, а его собственный снимок доски снят с
// прошлой точки ветки и не знает номеров, занятых в основном дереве после
// ответвления. Общий ledger этому не помощник: номер, занятый до его заведения,
// отметки не имеет. Авторитетно текущее состояние основного дерева.
func reservedAll(root string) (map[string]bool, error) {
	reserved, err := draftproposal.ReservedIDs(root)
	if err != nil {
		return nil, err
	}
	claimed, err := drafttx.ClaimedBoardIDs(root)
	if err != nil {
		return nil, err
	}
	for id := range claimed {
		reserved[id] = true
	}
	if main := stage.MainRoot(root); main != root {
		if err = mergeMainReserved(reserved, main); err != nil {
			return nil, err
		}
	}
	return reserved, nil
}

// mergeMainReserved дописывает номера, занятые текущим состоянием основного
// чекаута: строки доски и архива, черновики и prepared-файлы.
func mergeMainReserved(reserved map[string]bool, main string) error {
	b, err := LoadBoard(boardPath(main))
	if err != nil {
		return err
	}
	for _, r := range b.Rows {
		reserved[r.ID] = true
	}
	arch, err := LoadArchive(archivePath(main))
	if err != nil {
		return err
	}
	for _, r := range arch.Rows {
		reserved[r.ID] = true
	}
	drafts, err := loadDraftsWithHistory(main, true)
	if err != nil {
		return err
	}
	for _, d := range drafts {
		reserved[d.ID] = true
	}
	mainReserved, err := draftproposal.ReservedIDs(main)
	if err != nil {
		return err
	}
	for id := range mainReserved {
		reserved[id] = true
	}
	return nil
}

// allocID выдаёт следующий свободный номер и закрепляет его в общей области
// распределения. Закрепление атомарно захватом файла в общем каталоге git, без
// опоры на lock вызывающего: осечка захвата означает чужой номер, и поиск идёт
// дальше.
func allocID(root string, b *Board, a *Archive, drafts []Draft) (string, error) {
	return allocIDChecked(root, b, a, drafts, nil)
}

func allocIDChecked(root string, b *Board, a *Archive, drafts []Draft, check func(string) error) (string, error) {
	reserved, err := reservedAll(root)
	if err != nil {
		return "", err
	}
	for n := 0; n < 1000; n++ {
		id, err := nextID(b, a, drafts, reserved)
		if err != nil {
			return "", err
		}
		if check != nil {
			if err := check(id); err != nil {
				return "", err
			}
		}
		switch err := drafttx.ClaimBoardID(root, id); {
		case err == nil:
			return id, nil
		case errors.Is(err, os.ErrExist):
			reserved[id] = true
		default:
			return "", err
		}
	}
	return "", fmt.Errorf("общая область закрепления не дала свободного номера")
}

// CommitOpts это флаги -m/--push изменяющих команд: закоммитить (и запушить)
// ровно те файлы, которые тронула операция, не задевая чужой индекс.
type CommitOpts struct {
	Msg               string
	Push              bool
	cleanCommit       bool
	cleanSnapshot     *boardCommitSnapshot
	uiCapture         *uiCaptureCommit
	originalDraftPath string
	requireRepeated   bool
}

// validate зовётся до первой записи на диск, чтобы кривая пара флагов не
// оставляла доску изменённой, но не закоммиченной.
func (c CommitOpts) validate() error {
	if c.cleanCommit && (c.Msg == "" || c.Push) {
		return fmt.Errorf("--clean-commit требует локального коммита с -m")
	}
	if c.Push && c.Msg == "" {
		return fmt.Errorf("--push работает только вместе с -m")
	}
	// Значение -m, начинающееся с дефиса, это почти всегда проглоченный флаг:
	// flag.StringVar берёт значением -m следующий аргумент, даже если тот сам
	// флаг, и тогда -m --push коммитит с сообщением "--push", а сам --push
	// молча пропадает. Отбиваем до записи на диск.
	if c.Msg != "" && strings.HasPrefix(c.Msg, "-") {
		return fmt.Errorf("значение -m начинается с дефиса: после -m, видимо, идёт флаг, а не текст; передай -m \"сообщение\"")
	}
	return nil
}

var addIndexLockBusy = regexp.MustCompile(`fatal: Unable to create '[^\r\n]*/index\.lock': File exists\.?(?:[\r\n)]|$)`)

const (
	boardIndexAttempts = 4
	boardIndexPause    = 50 * time.Millisecond
)

// apply возвращает хвост для сообщения команды («, коммит abc1234») либо
// пустую строку, когда -m не передан.
func (c CommitOpts) apply(root string, paths []string) (result string, finalErr error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	if c.Msg == "" {
		return "", nil
	}
	if c.cleanSnapshot != nil && cliTx != nil {
		if err := c.cleanSnapshot.capture(root, paths); err != nil {
			return "", err
		}
	}
	if cliQueuePublication(root, paths, c) {
		return "", nil
	}
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", err
	}
	if slices.Contains(paths, startBoard) {
		if err := guardPendingStarts(root, paths); err != nil {
			lock.Close()
			return "", err
		}
	}
	token, err := lock.BeginPublication()
	closeErr := lock.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	defer func() {
		if err := drafttx.FinishPublication(root, token); err != nil {
			if finalErr != nil {
				finalErr = fmt.Errorf("%v; журнал публикации не снят: %w", finalErr, err)
			} else {
				finalErr = fmt.Errorf("публикация завершена, журнал не снят: %w", err)
			}
		}
	}()
	git := func(args ...string) (string, error) {
		out, err := gitRun(root, args...)
		if err != nil {
			return "", err
		}
		return out, nil
	}
	hash, err := func() (string, error) {
		unlock, err := publication.LockLocal(root)
		if err != nil {
			return "", err
		}
		defer unlock()
		if c.cleanSnapshot != nil {
			snapshot := c.cleanSnapshot
			restored := false
			hash, err := publication.CommitSnapshot(root, c.Msg, snapshot.branch, snapshot.base, snapshot.changes, func() error {
				err := snapshot.restoreRejected(root)
				restored = err == nil
				return err
			})
			if restored {
				return "", fmt.Errorf("Git отклонил публикацию, правки операции возвращены: %w", err)
			}
			if err != nil {
				return "", err
			}
			return git("rev-parse", "--short", hash)
		}
		if c.uiCapture != nil {
			if err := c.uiCapture.commit(root, c.Msg, paths); err != nil {
				return "", err
			}
		} else {
			// В add идут только существующие пути: файл, уехавший через git mv, уже
			// в индексе, а pathspec по нему упал бы. В pathspec коммита нужны все
			// пути, тогда staged-переименование попадает в коммит, а что агент
			// стейджил до этого, не попадает.
			var addPaths []string
			for _, p := range paths {
				if _, err := os.Stat(filepath.Join(root, p)); err == nil {
					addPaths = append(addPaths, p)
				}
			}
			if len(addPaths) > 0 {
				// Повторяем только отказ git add из-за занятого индекса.
				// После ошибки commit ветка уже могла сдвинуться.
				limit, err := gitrun.Timeout()
				if err != nil {
					return "", err
				}
				args := append([]string{"add", "--"}, addPaths...)
				for attempt := 1; ; attempt++ {
					_, err := gitrun.RunRawEnv(root, args, []string{"LC_ALL=C"}, limit)
					if err == nil {
						break
					}
					if attempt == boardIndexAttempts || !addIndexLockBusy.MatchString(err.Error()) {
						return "", err
					}
					time.Sleep(boardIndexPause)
				}
			}
			if _, err := git(append([]string{"commit", "-m", c.Msg, "--"}, paths...)...); err != nil {
				return "", err
			}
		}
		return git("rev-parse", "--short", "HEAD")
	}()
	if err != nil {
		return "", err
	}
	suffix := ", коммит " + hash
	if c.Push {
		tail, err := pushCommit(root, git)
		if err != nil {
			return "", err
		}
		suffix += tail
	}
	return suffix, nil
}

// pushCommit синхронизирует чистую доску либо явную ветку задачи.
// У ветки без upstream назначение фиксируется при первой отправке.
func pushCommit(root string, git func(args ...string) (string, error)) (string, error) {
	branch, err := git("symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return "", err
	}
	if publication.Protected(branch) {
		outcome, err := publication.Publish(root, branch, publication.Options{BoardSync: true})
		if err != nil {
			return "", err
		}
		return ", " + outcome.Message, nil
	}
	upstream, err := git("for-each-ref", "--format=%(upstream:remotename)%09%(upstream:remoteref)", branch)
	if err != nil {
		return "", err
	}
	remote, ref, _ := strings.Cut(upstream, "\t")
	setUpstream := remote == "" || ref == ""
	if setUpstream {
		remote, ref = "origin", branch
	}
	if publication.Protected(ref) {
		return "", fmt.Errorf("ветку задачи нельзя синхронизировать в %s: используйте shipctl push", ref)
	}
	args := []string{"push"}
	if setUpstream {
		args = append(args, "-u")
	}
	if _, err := git(append(args, "--", remote, "HEAD:"+ref)...); err != nil {
		return "", err
	}
	if setUpstream {
		return ", запушено, upstream ветки поставлен", nil
	}
	return ", запушено", nil
}

// normalizeStatus приводит статус к ключу секции: «In progress» = in-progress.
func normalizeStatus(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	return strings.ReplaceAll(s, "_", "-")
}

var barePathRe = regexp.MustCompile(`^[0-9A-Za-z._/~-]+$`)

// wrapLink оборачивает голый путь вида tasks/XR-001.md в markdown-ссылку,
// иначе ячейка не кликается и выпадает из проверки ссылок в lint. Путь,
// написанный естественно от корня репозитория (docs/tasks/XR-001.md), режется
// до docs-относительного вида: checkLinks резолвит цель от docs/, и голый
// префикс docs/ разворачивался бы в несуществующий docs/docs/... (DK-176).
func wrapLink(link string) string {
	if barePathRe.MatchString(link) && (strings.Contains(link, "/") || strings.HasSuffix(link, ".md")) {
		link = strings.TrimPrefix(link, "docs/")
		return fmt.Sprintf("[%s](%s)", link, link)
	}
	return link
}

type AddParams struct {
	ID, Title, Type, Rank, Cost, Link, Status, Accept, Barrier, BodyFile string
	// Debt это метка технического долга (DK-624): её ставит груминг, когда
	// заводит строку, после которой пользователь снаружи ничего не замечает.
	Debt   bool
	Commit CommitOpts
	// OwnsReserve разрешает занять номер, закреплённый за подготовленной
	// задачей: его ставит только подтверждение владельца резерва, явное
	// заведение человека чужой резерв забрать не может (DK-1564, решение 6).
	OwnsReserve           bool
	DeferUIClassification bool
	bodyData              []byte
	bodyRead              bool
}

func cmdAdd(root string, p AddParams) (string, error) {
	if err := p.Commit.validate(); err != nil {
		return "", err
	}
	if err := boardGuard(root, "add"); err != nil {
		return "", err
	}
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	arch, err := LoadArchive(archivePath(root))
	if err != nil {
		return "", err
	}
	drafts, err := loadDraftsWithHistory(root, true)
	if err != nil {
		return "", err
	}
	id := p.ID
	explicit := id != ""
	if explicit {
		if !idRe.MatchString(id) {
			return "", fmt.Errorf("ID %q не вида PREFIX-NNN", id)
		}
		// Охрана чужого номера нужна явному ID: закрепление подготовленной
		// задачи или выдача в другом дереве не должна обходиться ручным номером.
		// Номер черновика, живого или исторического, разбирают свои проверки
		// ниже.
		if !p.OwnsReserve && findDraft(drafts, id) == nil {
			reserved, err := reservedAll(root)
			if err != nil {
				return "", err
			}
			if reserved[id] {
				return "", fmt.Errorf("ID %s закреплён за подготовленной задачей или выдан в другом дереве, подтверждение владельца заведёт строку этим номером", id)
			}
		}
		if d := findDraft(drafts, id); d != nil && d.History {
			return "", fmt.Errorf("ID %s занят историей черновика", id)
		}
		if b.find(id) != nil || arch.has(id) {
			return "", fmt.Errorf("ID %s уже занят", id)
		}
	}
	if strings.TrimSpace(p.Title) == "" {
		return "", fmt.Errorf("нужен --title")
	}
	if err := checkCell("заголовок", p.Title); err != nil {
		return "", err
	}
	// Вид приёмки при заведении обязателен (LLD DK-292, решение 3): без
	// пометки отсутствие суффикса значило бы «не думали вовсе», а не «решили,
	// что агентский». Переходный период, когда add без --accept проходил с
	// предупреждением, кончился: форму дашборда научил слать флаг DK-301, и
	// молчаливого умолчания больше нет.
	if p.Accept == "" {
		if p.Barrier != "" {
			return "", fmt.Errorf("--barrier без --accept не имеет смысла: барьер называют вместе с видом")
		}
		return "", fmt.Errorf("нужен --accept agent|mixed|user: вид приёмки обязателен, agent это агентский вид")
	}
	if !validAccept(p.Accept) {
		return "", fmt.Errorf("--accept %q не из {agent, mixed, user}", p.Accept)
	}
	if p.Accept == acceptAgent {
		if p.Barrier != "" {
			return "", fmt.Errorf("--barrier не имеет смысла у агентского вида: барьер называют там, где вида нет")
		}
	} else {
		if p.Barrier == "" {
			return "", fmt.Errorf("для --accept %s нужен --barrier <ключ> из шести барьеров (глаза, доступ, необратимость, секрет, согласие, событие)", p.Accept)
		}
		if _, ok := trace.BarrierWanted[p.Barrier]; !ok {
			return "", fmt.Errorf("--barrier %q не из закрытого списка (глаза, доступ, необратимость, секрет, согласие, событие)", p.Barrier)
		}
	}
	if err := checkType(p.Type); err != nil {
		return "", err
	}
	total, parts, err := parseRank(p.Rank)
	if err != nil {
		return "", err
	}
	cost := p.Cost
	if cost == "" {
		cost = "-"
	}
	if err := checkCost(cost); err != nil {
		return "", err
	}
	status := normalizeStatus(p.Status)
	if status == "" {
		status = SectBacklog
	}
	sec, ok := b.Sects[status]
	if !ok {
		return "", fmt.Errorf("неизвестный статус %q, жду backlog / in-progress / check / blocked", status)
	}
	title := p.Title
	if p.Debt {
		title += debtSuffix
	}
	title += acceptSuffix(p.Accept)
	if status == SectBlocked {
		// Новая строка в Blocked обходила бы тот же инвариант, что и move из
		// Backlog (RULES.board.md, «Трекинг задач» п. 4): заблокированной
		// бывает только начатая задача, а новую блокировать нечему. Причина
		// отсюда ушла вместе со статусом, скобки в ней проверяет move.
		return "", fmt.Errorf("новую задачу в blocked не заводят: блокировать нечего, пока её не взяли в работу; строка ждёт в Backlog, а зависимость от своей задачи ставится через taskctl dep add")
	}
	rankLine := fmt.Sprintf("`%d+%d+%d+%d+%d = %d`, %s.", parts[0], parts[1], parts[2], parts[3], parts[4], total, bucket(total))
	// Проверка до allocID оставляет номер свободным при отказе.
	var checkID func(string) error
	if id == "" && p.BodyFile != "" && !isStagingBoard(root) && needsDoD(p.Type, p.Title) {
		p.bodyData, err = readAddBody(p.BodyFile)
		if err != nil {
			return "", err
		}
		p.bodyRead = true
		checkID = func(candidate string) error {
			return validateAddUI(root, candidate, p, string(p.bodyData), false)
		}
	}
	if id == "" {
		if id, err = allocIDChecked(root, b, arch, drafts, checkID); err != nil {
			return "", err
		}
	}
	body, promoted, err := prepareTaskBody(root, id, p, rankLine)
	if err != nil {
		return "", err
	}
	staged := false
	if promoted {
		staged, err = gitMv(root, draftPath(root, id), taskFileAbs(root, id))
		if err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(taskFileAbs(root, id)), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(taskFileAbs(root, id), []byte(body), 0o644); err != nil {
		return "", err
	}
	row := &Row{ID: id, Num: mustNum(id), Title: title, Type: p.Type, P: bucket(total), RTotal: total, RParts: parts, Cost: cost}
	rel := fmt.Sprintf("tasks/%s.md", id)
	taskFile := filepath.Join("docs", rel)
	link := fmt.Sprintf("[%s](%s)", rel, rel)
	// При --link связь с целью живёт в файле задачи, а не в ячейке: ссылка на
	// файл цели уходит в болванку под заголовок, ячейку занимает файл задачи.
	// Состав цели и сегодня читается из «Задачи цели» файла цели, так что
	// переезд ссылки ничего не ломает, а связь читается одним местом раньше.
	if gl := wrapLink(p.Link); gl != "" {
		if err := appendUnderHeading(taskFileAbs(root, id), "Цель: "+gl); err != nil {
			return "", err
		}
	}
	// Не агентский вид держит причину в файле задачи: add дописывает в него
	// раздел «Приёмка» (LLD DK-292, решение 3). Исполнитель дописывает per
	// строку обхода исход, имена обходов лежат в ACCEPTANCE.md (задача DK-299).
	// Раздел соседствует с заголовками болванки: разделы дополняют друг друга,
	// а не перезаписывают, а место ему выбирает форма (TASKFORM.md), иначе он
	// встал бы за «Ходом работы», который по форме идёт позже. Есть ли раздел, спрашивается у readSectionFromPath
	// тем же порядком, что у gate и lint: заголовок «## Приёмка» внутри блока
	// кода это цитата, а не раздел, и поиск подстрокой считал её разделом (DK-329).
	if p.Accept != "" && p.Accept != acceptAgent {
		abs := taskFileAbs(root, id)
		section := fmt.Sprintf("%s\n\n- вид: %s\n- барьер «%s»:\n", acceptanceHeading, p.Accept, p.Barrier)
		if _, found, _ := readSectionFromPath(abs, acceptanceHeading); !found {
			body, err := os.ReadFile(abs)
			if err != nil {
				return "", err
			}
			body = insertFormSection(body, acceptanceHeading, section)
			if err := os.WriteFile(abs, body, 0o644); err != nil {
				return "", err
			}
		}
	}
	if err := checkCell("ссылка", link); err != nil {
		return "", err
	}
	row.Link = link
	if err := insertRowLine(b, sec, row, formatRow(row)); err != nil {
		return "", err
	}
	// Свежая строка получает свой хвост поправок сразу: бонус за цену
	// производный, и строка без него легла бы на доску уже красной по lint.
	if _, b, err = rehydrate(b); err != nil {
		return "", err
	}
	if err := b.Save(); err != nil {
		return "", err
	}
	paths := []string{filepath.Join("docs", "TASKS.md"), taskFile}
	if promoted && staged {
		// Обе стороны переноса едят pathspec, только когда перенос шёл через
		// git mv: неотслеживаемый черновик git не знает, и pathspec по
		// исчезнувшему пути drafts/ ронял бы коммит. Сам файл уже на новом
		// месте через rename, и в коммит попадает как вновь добавленный.
		paths = append(paths, filepath.Join("docs", "tasks", "drafts", id+".md"))
	}
	tail, err := p.Commit.apply(root, paths)
	if err != nil {
		return "", err
	}
	msg := fmt.Sprintf("%s заведена в %s: %s, R=%d", id, status, row.P, total)
	if promoted {
		msg += ", черновик перенесён в docs/tasks/" + id + ".md"
	}
	// Открытые развилки цели печатаются тут же: условие родителя доезжает до
	// наследной строки руками того, кто её заводит (LLD DK-552, решение 2), а
	// молчащий перенос это ровно та ошибка, которую задача снимает.
	return msg + tail + decideGoalForks(root, wrapLink(p.Link)), nil
}

func mustNum(id string) int {
	m := idRe.FindStringSubmatch(id)
	n := 0
	fmt.Sscanf(m[2], "%d", &n)
	return n
}

// Содержимое причины не пускает «[»: иначе при перепутанном порядке
// суффиксов («[блок: ...] [после ...]» вместо «[после ...] [блок: ...]»)
// жадный класс дотягивался до конца строки и съедал маркер зависимости
// целиком, делая его невидимым для lint, move и close.
var blockSufRe = regexp.MustCompile(`\s*\[блок: [^|\[]*\]\s*$`)

func cmdMove(root, id, target, reason string, c CommitOpts) (string, error) {
	return moveTask(root, id, target, reason, c, moveContext{})
}

type moveContext struct {
	start       string
	beforeWrite func() error
}

func moveTask(root, id, target, reason string, c CommitOpts, context moveContext) (_ string, finalErr error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	target = normalizeStatus(target)
	if c.cleanCommit && target == SectBlocked && strings.HasPrefix(reason, "вопрос:") {
		return "", fmt.Errorf("парковка вопроса требует taskctl move без --clean-commit")
	}
	if err := tasklink.AdmitMove(taskMainRoot(root), id, os.Getenv("DEVKIT_CLONE_TOKEN")); err != nil {
		return "", err
	}
	if err := boardGuard(root, "move"); err != nil {
		return "", err
	}
	b, err := c.loadBoardForCommit(root, id, target == SectInProgress)
	if err != nil {
		return "", err
	}
	if _, ok := b.Sects[target]; !ok {
		return "", fmt.Errorf("неизвестный статус %q, жду backlog / in-progress / check / blocked", target)
	}
	row := b.find(id)
	if row == nil {
		return "", fmt.Errorf("%s нет на доске", id)
	}
	if err := needTaskFile(root, id); err != nil {
		return "", err
	}
	if target == SectInProgress {
		if err := taskReady(root, row); err != nil {
			return "", err
		}
	}
	if row.Sect == target && target == SectInProgress && os.Getenv("DEVKIT_CLONE_TOKEN") == "" {
		registered, err := tasklink.Exists(taskMainRoot(root), strings.ToUpper(id))
		if err != nil {
			return "", err
		}
		if registered {
			return "", fmt.Errorf("запуск %s уже в работе. Сверьте agentctl plan next %s", id, id)
		}
	}
	if row.Sect == target && target != SectInProgress {
		return "", fmt.Errorf("%s уже в %s", id, target)
	}
	// Рёбра предпосылок проверяются при старте из Backlog (решение 2 LLD DK-933).
	// Ребро начатой строки может вернуться откатом или провалом предпосылки, и
	// такую строку держат ворота слияния shipctl. Возврат из Check и выход из
	// Blocked рёбер не проверяют, иначе зависимую, чей код уже в main, не
	// вернуть на доработку до нового слияния предпосылки.
	if target == SectInProgress && row.Sect == SectBacklog {
		arch, err := LoadArchive(archivePath(root))
		if err != nil {
			return "", err
		}
		ed, err := newEdgesChecked(root, b, arch)
		if err != nil {
			return "", err
		}
		if held := ed.held(row); len(held) > 0 {
			return "", fmt.Errorf("%s ждёт предпосылку: %s; ребро «после» снимает слияние её работы в main либо закрытие, нельзя перевести в in-progress", id, edgeWords(held))
		}
	}
	if c.Msg != "" {
		var paths []string
		if target == SectInProgress {
			path, _ := plans.TaskPath(id)
			paths = []string{filepath.ToSlash(path)}
		}
		if err := guardPendingStarts(root, paths); err != nil {
			return "", err
		}
	}
	admission, err := moveUIAdmission(root, context.start, id, target)
	if err != nil {
		return "", err
	}
	if c.cleanCommit && admission.NeedsImplementationReceipt() {
		return "", fmt.Errorf("для %s нужна квитанция UI, перевод выполнит штатный обход ждущих", id)
	}
	if target == SectCheck {
		if err := checkGate(root, row); err != nil {
			return "", err
		}
	}
	if row.Sect == target && target == SectInProgress && c.Msg != "" {
		if msg, resumed, err := resumeStart(root, id, admission, c); resumed || err != nil {
			return msg, err
		}
	}
	if row.Sect == target && !admission.NeedsImplementationReceipt() {
		return "", fmt.Errorf("%s уже в %s", id, target)
	}
	if c.Msg == "" {
		if err := admission.RequireReceipt(); err != nil {
			return "", err
		}
	}
	if row.Sect == target {
		card, err := saveMove(root, id, nil, nil, admission, &c, context.beforeWrite)
		if err != nil {
			return "", err
		}
		tail, err := c.apply(root, []string{card})
		return fmt.Sprintf("%s: допуск UI записан, строка в %s%s", id, target, tail), err
	}
	// Вопрос человеку паркует строку из любого статуса (RULES.board.md,
	// «Трекинг задач» п. 4): ждать ответа может и нетронутая строка, и
	// парковка тут отметка «ждёт человека», а не блокировка работы. Прочие
	// блоки по-прежнему требуют начатой задачи: нетронутую строку
	// разблокировать некому, и Blocked у неё значил бы просто «не начали».
	if target == SectBlocked && row.Sect == SectBacklog && !strings.HasPrefix(reason, "вопрос:") {
		return "", fmt.Errorf("%s ещё не в работе, блокировать нечего: задача ждёт в Backlog, а зависимость от своей задачи ставится через taskctl dep add %s <ID>", id, id)
	}
	line := b.Lines[row.LineIdx]
	moved := *row
	switch {
	case target == SectBlocked:
		if strings.TrimSpace(reason) == "" {
			return "", fmt.Errorf("для blocked обязателен --reason, одна строка почему")
		}
		if err := checkReason(reason); err != nil {
			return "", err
		}
		if err := checkParkPrefix(reason); err != nil {
			return "", err
		}
		if err := checkWaitReason(b, root, id, reason); err != nil {
			return "", err
		}
		if strings.HasPrefix(reason, "вопрос:") {
			if err := checkQuestionCeiling(b, root, id); err != nil {
				return "", err
			}
			// Память секции едет с самой парковкой, а не только с ask: ответ
			// на move-парковку иначе уводил бы строку в In progress (DK-839).
			if err := rememberAskFrom(root, id, row.Sect, reason); err != nil {
				return "", err
			}
		}
		moved.Title = row.Title + " [блок: " + reason + "]"
	case row.Sect == SectBlocked:
		// На выходе из Blocked причина в заголовке больше не нужна.
		moved.Title = blockSufRe.ReplaceAllString(row.Title, "")
	}
	// Выход из Backlog снимает взвод (решение 3 LLD DK-933): согласие человека
	// на самостоятельный старт своё сделало, и строка, которая потом вернётся
	// в Backlog, по старому согласию сама уже не стартует. Вместе со взводом
	// уходит и файл последнего отказа ворот ёмкости.
	disarmed := ""
	if base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf := splitTitle(moved.Title); row.Sect == SectBacklog && armSuf != "" {
		moved.Title = joinTitle(base, deps, debtSuf, "", planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf)
		disarmed = ", взвод снят"
	}
	// После перехода в Check задача ждёт нового прогона. Снимаем отметку
	// прошлого провала вместе с переводом строки. Ту же команду вызывают
	// shipctl merge и ship после выката, поэтому отдельная правка доски
	// им не нужна.
	quenched := ""
	if base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf := splitTitle(moved.Title); target == SectCheck && failSuf != "" {
		moved.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, "", blockSuf)
		quenched = ", признак провала снят"
	}
	if moved.Title != row.Title {
		line = formatRow(&moved)
	}
	b2, err := relocate(b, row, target, &moved, line)
	if err != nil {
		return "", err
	}
	now := time.Now()
	var plan *plans.Snapshot
	if target == SectInProgress {
		plan, err = startPlan(root, row, now)
		if err != nil {
			return "", err
		}
	}
	card, err := saveMove(root, id, b2, plan, admission, &c, context.beforeWrite)
	if err != nil {
		return "", err
	}
	snapshot := c.cleanSnapshot
	paths := []string{boardPath("")}
	if plan != nil {
		planPath, _ := plans.TaskPath(id)
		paths = append(paths, planPath)
	}
	if snapshot != nil {
		rollbackPaths := paths[:len(paths):len(paths)]
		defer func() {
			if finalErr != nil {
				finalErr = errors.Join(finalErr, snapshot.rollback(root, rollbackPaths))
			}
		}()
	}
	if disarmed != "" {
		dropArmRefusal(root, id)
	}
	// Задача доехала до Check или встала на блокере: повод громкий, и звучит
	// он тут же, где меняется статус, а не в shipctl или где-то ещё, кто бы
	// move ни позвал (RULES.board.md, «Ветки, ревью и деплой» п. 8).
	var note string
	base, _, _, _, _, _, _, _, _, _, _ := splitTitle(row.Title)
	switch target {
	case SectCheck:
		note = notify(root, reasonCheck, id, fmt.Sprintf("%s: %s в Check", filepath.Base(root), id), base)
	case SectBlocked:
		note = notify(root, reasonBlocked, id, fmt.Sprintf("%s: %s на блокере", filepath.Base(root), id), reason)
	}
	// Пакет этапов уезжает в карточку до открытия нового ожидания.
	doc, stages, stageErr := flushMoveStages(root, id, now, c.uiCapture, snapshot)
	if snapshot != nil && stageErr != nil {
		return "", fmt.Errorf("перенос этапов: %w", stageErr)
	}
	if snapshot == nil {
		openWait(root, id, target, reason, now)
	}
	if card != "" {
		paths = append(paths, card)
	}
	if doc != "" && doc != card {
		paths = append(paths, doc)
	}
	// Сдача в Check открывает отметку долга (DK-1356): хвост разбора виден
	// всякому маршруту, закрывает его board-debt у ручной сдачи и проверяющий
	// у конвейерной. Отметка не пишется только в обход файла задачи, и молчать
	// об этом нельзя: невидимый хвост это тот же потерянный.
	if target == SectCheck {
		if p, err := openDebtMark(root, id, now, snapshot); err != nil {
			if snapshot != nil {
				return "", fmt.Errorf("отметка долга: %w", err)
			}
			note += fmt.Sprintf("\n%s: отметка долга не записана: %v", id, err)
		} else if p != "" && p != doc && p != card {
			paths = append(paths, p)
		}
	}
	tail, err := c.apply(root, paths)
	if err != nil {
		return "", err
	}
	if snapshot != nil {
		cliAfterUnlock = append(cliAfterUnlock, func() string {
			openWait(root, id, target, reason, now)
			return ""
		})
	}
	// Правка промптов доезжает до пользователя иначе, чем правка кода: она
	// меняет поведение агентов, и проверяется прогоном стенда, а не тестами
	// ветки. Повод называется тут, на последнем рубеже, где задача ещё на
	// виду, и без отказа.
	hint := ""
	if target == SectCheck {
		hintOf := func() string {
			tpl, _, _ := templateOf(root, row)
			return promptHint(root, id, tpl)
		}
		if cliTx != nil {
			cliAfterUnlock = append(cliAfterUnlock, func() string {
				if h := hintOf(); h != "" {
					return "\n" + h
				}
				return ""
			})
		} else if h := hintOf(); h != "" {
			hint = h + "\n"
		}
	}
	advice := ""
	if cliTx != nil {
		cliAfterUnlock = append(cliAfterUnlock, func() string {
			return "\n" + nextAfterMove(root, id, target)
		})
	} else {
		advice = "\n" + nextAfterMove(root, id, target)
	}
	return fmt.Sprintf("%s: %s -> %s%s%s%s%s%s\n%s%s", id, row.Sect, target, quenched, disarmed, stages, tail, note, hint, advice), nil
}

// relocate вырезает строку из её секции и вставляет line в секцию target,
// отдавая перечитанную доску: после выреза индексы строк уезжают, поэтому
// разбор идёт заново.
func relocate(b *Board, row *Row, target string, moved *Row, line string) (*Board, error) {
	b.remove(row.LineIdx)
	b2, err := parseLines(b.Path, b.Lines)
	if err != nil {
		return nil, err
	}
	if err := insertRowLine(b2, b2.Sects[target], moved, line); err != nil {
		return nil, err
	}
	return b2, nil
}

type SetParams struct {
	ID, Title, Type, Rank, Cost, Link, Accept, Due, Assign, Control string
	Commit                                                          CommitOpts
}

func cmdSet(root string, p SetParams) (string, error) {
	if err := p.Commit.validate(); err != nil {
		return "", err
	}
	if p.Title == "" && p.Type == "" && p.Rank == "" && p.Cost == "" && p.Link == "" && p.Accept == "" && p.Due == "" && p.Assign == "" && p.Control == "" {
		return "", fmt.Errorf("нечего менять, жду --title, --type, --rank, --cost, --link, --accept, --due, --assign и/или --control")
	}
	if err := boardGuard(root, "set"); err != nil {
		return "", err
	}
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	row := b.find(p.ID)
	if row == nil {
		return "", fmt.Errorf("%s нет на доске", p.ID)
	}
	if err := needTaskFile(root, p.ID); err != nil {
		return "", err
	}
	var changes []string
	if p.Title != "" {
		if err := checkCell("заголовок", p.Title); err != nil {
			return "", err
		}
		title := p.Title
		// У строки с зависимостью, меткой долга, взводом, приёмкой, провалом
		// проверки и/или причиной блокировки эти хвосты живут в заголовке, при
		// замене текста они переносятся в новый (в исходном порядке: «после»,
		// «долг», «взвод», «план», «срок», «контроль», «приёмка», «провал»,
		// «блок»).
		_, deps, debtSuf, armSuf, planSuf, _, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf := splitTitle(row.Title)
		if len(deps) > 0 && !strings.Contains(title, "[после") {
			title = joinTitle(title, deps, "", "", "", "", "", "", "", "", "")
		}
		if debtSuf != "" && !strings.Contains(title, "[долг]") {
			title += debtSuf
		}
		if armSuf != "" && !strings.Contains(title, "[взвод") {
			title += armSuf
		}
		if planSuf != "" && !strings.Contains(title, "[план:") {
			title += planSuf
		}
		if dueSuf != "" && !strings.Contains(title, "[срок:") {
			title += dueSuf
		}
		if controlSuf != "" && !strings.Contains(title, "[контроль:") {
			title += controlSuf
		}
		if acceptSuf != "" && !strings.Contains(title, "[приёмка:") {
			title += acceptSuf
		}
		if failSuf != "" && !strings.Contains(title, "[провал:") {
			title += failSuf
		}
		if blockSuf != "" && !strings.Contains(title, "[блок:") {
			title += blockSuf
		}
		if title != row.Title {
			changes = append(changes, "заголовок")
			row.Title = title
		}
	}
	if p.Accept != "" {
		// Пересмотр вида по ходу работы (LLD DK-292, решение 4): значение в
		// строке доски правит только set --accept, причину (обход или барьер)
		// исполнитель дописывает в раздел «Приёмка» файла задачи сам. Барьер
		// «согласие» повышения не подлежит, и это единственный запрет.
		if !validAccept(p.Accept) {
			return "", fmt.Errorf("--accept %q не из {agent, mixed, user}", p.Accept)
		}
		old := acceptOf(row.Title)
		if p.Accept == acceptAgent && old != acceptAgent {
			// Повышение до агентского: непреходящий барьер «согласие» повышения
			// не подлежит (LLD DK-292, решение 1: обхода у него нет по
			// определению).
			if text, found, _ := acceptanceSection(root, p.ID); found {
				if bar, _ := trace.Acceptance(text); bar == "согласие" {
					return "", fmt.Errorf("%s: барьер «согласие» не подлежит повышению (LLD DK-292, решение 1: у него нет обхода по определению)", p.ID)
				}
			}
		}
		if p.Accept != old {
			base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, _, failSuf, blockSuf := splitTitle(row.Title)
			row.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuffix(p.Accept), failSuf, blockSuf)
			changes = append(changes, fmt.Sprintf("вид %s -> %s", old, p.Accept))
		}
	}
	if p.Due != "" {
		// Срок ставится абсолютной датой и живёт суффиксом заголовка рядом с
		// приёмкой: постоянное свойство строки, порядок держит ранг, а срок
		// группирует и подсвечивает (DK-1464). Прочерк снимает срок, «назначить
		// срок» значением не бывает: пустое поле значит «не трогать».
		date, err := parseDue(p.Due)
		if err != nil {
			return "", err
		}
		// Срок читается разбором заголовка, а не dueOf: за сроком могут
		// стоять контроль и приёмка, и якорная регулярка на такой строке
		// молчит, отчего снятие срока выглядело бы пустой правкой.
		_, _, _, _, _, _, dueSuf, controlSuf, _, _, _ := splitTitle(row.Title)
		if old := sufText(dueSuf, "срок"); date != old {
			if date == "" {
				// Контроль считается от срока, и срок без контроля не снять:
				// окно «за N дней до» повисало бы без даты, а молча снимать
				// контроль вместе со сроком значило бы терять взятую строку с
				// карандаша незамеченно.
				if controlSuf != "" && p.Control != "-" {
					return "", fmt.Errorf("%s: у строки стоит контроль, сначала сними его (set %s --control -) либо переведи на другой срок", p.ID, p.ID)
				}
			}
			base, deps, debtSuf, armSuf, planSuf, assignSuf, _, _, acceptSuf, failSuf, blockSuf := splitTitle(row.Title)
			row.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuffix(date), controlSuf, acceptSuf, failSuf, blockSuf)
			if date == "" {
				changes = append(changes, "срок снят")
			} else {
				changes = append(changes, fmt.Sprintf("срок %s -> %s", noDue(old), date))
			}
		}
	}
	if p.Control != "" {
		// Контроль задачи (DK-1470, развилка «контроль-потолки» закрыта
		// исполнителем): строка берётся на карандаш, за N дней до срока
		// контроль поднимает проверку работ, риски срыва кладутся черновиком,
		// отдельных строк контроль не заводит. Срок считается после правки
		// этим же вызовом: взять контроль и назначить срок можно одной
		// командой, а контроль без срока не встаёт вовсе.
		days, err := parseControl(p.Control)
		if err != nil {
			return "", err
		}
		if days >= 0 {
			// Срок читается разбором заголовка, а не dueOf: суффикс срока не
			// всегда последний, за ним могут стоять контроль и приёмка, и
			// якорная регулярка на такой строке молчит.
			_, _, _, _, _, _, dueSuf, _, _, _, _ := splitTitle(row.Title)
			due := sufText(dueSuf, "срок")
			if p.Due != "" && p.Due != "-" {
				if d, derr := parseDue(p.Due); derr == nil {
					due = d
				}
			}
			if due == "" {
				return "", fmt.Errorf("%s: контроль считается от срока, поставь срок этим же вызовом (--due YYYY-MM-DD) либо раньше", p.ID)
			}
		}
		old, had := controlOf(row.Title)
		switch {
		case days < 0 && had:
			base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, _, acceptSuf, failSuf, blockSuf := splitTitle(row.Title)
			row.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, "", acceptSuf, failSuf, blockSuf)
			changes = append(changes, "контроль снят")
		case days >= 0 && !had:
			base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, _, acceptSuf, failSuf, blockSuf := splitTitle(row.Title)
			row.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, control.Suffix(days), acceptSuf, failSuf, blockSuf)
			changes = append(changes, fmt.Sprintf("контроль взят: проверка за %d %s до срока", days, pluralDays(days)))
		case days >= 0 && had && days != old:
			base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, _, acceptSuf, failSuf, blockSuf := splitTitle(row.Title)
			row.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, control.Suffix(days), acceptSuf, failSuf, blockSuf)
			changes = append(changes, fmt.Sprintf("контроль %d -> %d %s до срока", old, days, pluralDays(days)))
		}
	}
	if p.Assign != "" {
		// Назначение участника команды на строку (DK-1468): живёт суффиксом
		// «[исп: имя]» рядом со сроком и переживает close. Имя проверяется по
		// составу команды на месте: назначение мимо команды оставило бы
		// суффикс, на который pick отвечал бы предупреждением на каждом
		// вызове. Прочерк снимает назначение, пустое поле не трогает.
		handle, err := parseAssign(p.Assign)
		if err != nil {
			return "", err
		}
		if old := assignOf(row.Title); handle != old {
			base, deps, debtSuf, armSuf, planSuf, _, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf := splitTitle(row.Title)
			row.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuffix(handle), dueSuf, controlSuf, acceptSuf, failSuf, blockSuf)
			if handle == "" {
				changes = append(changes, "назначение снято")
			} else {
				changes = append(changes, fmt.Sprintf("назначение %s -> %s", noAssign(old), handle))
			}
		}
	}
	if p.Type != "" {
		if err := checkType(p.Type); err != nil {
			return "", err
		}
		if p.Type != row.Type {
			changes = append(changes, fmt.Sprintf("тип %s -> %s", row.Type, p.Type))
			row.Type = p.Type
		}
	}
	if p.Cost != "" {
		if err := checkCost(p.Cost); err != nil {
			return "", err
		}
		if p.Cost != row.Cost {
			changes = append(changes, fmt.Sprintf("цена %s -> %s", row.Cost, p.Cost))
			row.Cost = p.Cost
		}
	}
	if p.Link != "" {
		link := wrapLink(p.Link)
		if err := checkCell("ссылка", link); err != nil {
			return "", err
		}
		if link != row.Link {
			changes = append(changes, "ссылка")
			row.Link = link
		}
	}
	if p.Rank != "" {
		total, parts, err := parseRank(p.Rank)
		if err != nil {
			return "", err
		}
		// Сравнивается собственная сумма: итог в ячейке несёт ещё и поправки,
		// и сверка с ним объявляла бы изменением каждый повтор той же разбивки.
		if total != row.ROwn || parts != row.RParts {
			changes = append(changes, fmt.Sprintf("разбивка %d -> %d", row.ROwn, total))
			row.RTotal, row.ROwn, row.RParts = total, total, parts
		}
	}
	if len(changes) == 0 {
		return "", fmt.Errorf("у %s уже такие значения, менять нечего", p.ID)
	}
	b.updateLine(row.LineIdx, formatRow(row))
	// В Backlog позиция строки зависит от ранга, и правка ранга или цены
	// двигает не только эту строку: поправки считаются по всей доске, поэтому
	// пересчёт и перестановку ведёт rehydrate, а не вставка одной строки.
	moves, b, err := rehydrate(b)
	if err != nil {
		return "", err
	}
	if err := b.Save(); err != nil {
		return "", err
	}
	tail, err := p.Commit.apply(root, []string{filepath.Join("docs", "TASKS.md")})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s: %s%s%s", p.ID, strings.Join(changes, ", "), movesTail(moves), tail), nil
}

var commitRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

type CloseParams struct {
	ID, Commits, Date, Link string
	MixedCheck              bool
	Commit                  CommitOpts
}

func cmdClose(root string, p CloseParams) (string, error) {
	if err := p.Commit.validate(); err != nil {
		return "", err
	}
	if err := boardGuard(root, "close"); err != nil {
		return "", err
	}
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	arch, err := LoadArchive(archivePath(root))
	if err != nil {
		return "", err
	}
	row := b.find(p.ID)
	if row == nil {
		return "", fmt.Errorf("%s нет на доске", p.ID)
	}
	// Подтверждение с дашборда могло прийти после возврата строки в работу
	// или нового выката. CLI держит тот же замок, под которым доску меняют
	// move и set, поэтому сверяем состояние до любых изменений.
	if p.MixedCheck {
		if row.Sect != SectCheck || acceptOf(row.Title) != acceptMixed {
			return "", fmt.Errorf("%s уже не ждёт смешанной приёмки в Check", p.ID)
		}
		doc, err := os.ReadFile(taskFilePath(root, p.ID))
		if err != nil {
			return "", fmt.Errorf("%s: прочитать файл для сверки smoke: %w", p.ID, err)
		}
		if !taskform.SmokeCovers(string(doc)) {
			return "", fmt.Errorf("%s: нет актуальной отметки smoke, обновите карточку и запустите проверку", p.ID)
		}
	}
	if arch.has(p.ID) {
		return "", fmt.Errorf("%s уже есть в архиве", p.ID)
	}
	// Закрыть задачу с непогашенным провалом значит увезти в архив сломанный
	// прод: строка с доски уйдёт, и очередь выката отпустит его молча.
	if _, _, _, _, _, _, _, _, _, failSuf, _ := splitTitle(row.Title); failSuf != "" {
		return "", fmt.Errorf("у %s непогашенный провал проверки%s: сначала починить прод (shipctl revert %s либо форвард-фикс и shipctl merge %s), а если он уже починен мимо shipctl, снять признак: taskctl fail %s --clear",
			p.ID, failSuf, p.ID, p.ID, p.ID)
	}
	// closeGate сверяет сценарий, обкатку, обходы и выкат по этапам шаблона.
	// Если записан прогон, проверяем его независимость.
	// Это общий проход для закрытия из Check и из работы.
	if err := closeGate(root, row); err != nil {
		return "", err
	}
	// Открытая человеческая развилка держит и закрытие, тем же чтением
	// перечня, что и старт (LLD DK-552, решение 2).
	if err := closeForkGate(root, p.ID); err != nil {
		return "", err
	}
	// Открытая отметка долга держит закрытие тем же порядком (DK-1356): хвост
	// разбора закрывается одной командой, и называет её ворот.
	if err := closeDebtGate(root, p.ID); err != nil {
		return "", err
	}
	// Ворота нарезки проверяют кандидатов принятой LLD с учётом исключений;
	// команда и кнопка дашборда сходятся в одном closeCutGate.
	if err := closeCutGate(root, row, b, arch); err != nil {
		return "", err
	}
	date := p.Date
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	if !dateRe.MatchString(date) {
		return "", fmt.Errorf("дата %q не вида ГГГГ-ММ-ДД", date)
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return "", fmt.Errorf("дата %q не разбирается: %v", date, err)
	}
	var commits []string
	if p.Commits != "" {
		for _, c := range strings.Split(p.Commits, ",") {
			c = strings.TrimSpace(c)
			if !commitRe.MatchString(c) {
				return "", fmt.Errorf("%q не похоже на хеш коммита", c)
			}
			commits = append(commits, c)
		}
	}
	// Пакет этапов уезжает в файл задачи до архивации: после git mv писать в
	// него уже некуда, а ожидание человека, открытое переводом в Check, иначе
	// пропало бы вместе с записью.
	_, stagesTail := flushStages(root, p.ID, time.Now())
	// Итог токенов записывается после пакета этапов, до переноса файла
	// в архив, чтобы свод расхода остался вместе с закрытой задачей.
	spendTail := writeSpendTotal(root, p.ID, time.Now())
	year := date[:4]
	moved := ""
	var changedFiles []string
	taskFile := filepath.Join(root, "docs", "tasks", p.ID+".md")
	if _, err := os.Stat(taskFile); err == nil {
		dst := filepath.Join(root, "docs", "tasks", "archive", year, p.ID+".md")
		if _, err := gitMv(root, taskFile, dst); err != nil {
			return "", err
		}

		oldBaseDir := filepath.Join(root, "docs", "tasks")
		newBaseDir := filepath.Join(root, "docs", "tasks", "archive", year)
		if err := rewriteLinksInFile(dst, oldBaseDir, newBaseDir); err != nil {
			return "", err
		}
		if err := rewriteSatelliteRefs(dst, p.ID, year); err != nil {
			return "", err
		}

		var err2 error
		changedFiles, err2 = findAndRewriteReferencesToFile(root, taskFile, dst)
		if err2 != nil {
			return "", err2
		}

		moved = fmt.Sprintf("tasks/archive/%s/%s.md", year, p.ID)
	}
	// Журнал чужого ревью уезжает в архив вместе с файлом задачи (LLD DK-756,
	// решение 2): оставленный в docs/tasks, он пережил бы закрытую строку и
	// висел бы там без хозяина.
	journal := reviewDraftAbs(root, p.ID)
	journalMoved := ""
	if _, err := os.Stat(journal); err == nil {
		if _, err := gitMv(root, journal, filepath.Join(root, "docs", "tasks", "archive", year, p.ID+".review.md")); err != nil {
			return "", err
		}
		journalMoved = filepath.Join("docs", "tasks", "archive", year, p.ID+".review.md")
	}
	// Файлы-спутники <ID>-* (сценарии проверки, логи прогонов) уезжают в
	// архив тем же порядком, что и файл задачи: оставленный в docs/tasks,
	// спутник переживал бы закрытую строку и висел бы среди живых задач без
	// хозяина.
	satellitePaths, err := moveTaskSatellites(root, p.ID, year)
	if err != nil {
		return "", err
	}
	linkCell := p.Link
	if linkCell == "" {
		var parts []string
		if moved != "" {
			parts = append(parts, fmt.Sprintf("[%s](%s)", moved, moved))
		}
		for _, c := range commits {
			parts = append(parts, "`"+c+"`")
		}
		if len(parts) == 0 {
			parts = append(parts, row.Link)
		}
		linkCell = strings.Join(parts, ", ")
	}
	if err := checkCell("ссылка", linkCell); err != nil {
		return "", err
	}
	// В архивную строку маркер зависимости не попадает: закрытая задача
	// саму себя ждать больше не заставит. Суффикс приёмки переживает закрытие
	// наравне с «[блок: ...]» (LLD DK-292, решение 3): вид это свойство самой
	// задачи, а не её положения в очереди, и без него сводке нечего считать.
	// Срок переживает закрытие тем же правилом: дата это свойство задачи, и
	// по архивной строке видно, укладывалась ли она в срок.
	archBase, _, archDebtSuf, _, _, archAssignSuf, archDueSuf, _, archAcceptSuf, _, archBlockSuf := splitTitle(row.Title)
	cells := []string{p.ID, joinTitle(archBase, nil, archDebtSuf, "", "", archAssignSuf, archDueSuf, "", archAcceptSuf, "", archBlockSuf), row.Type, row.P, date, linkCell, row.RCell, row.Cost, acceptOf(row.Title)}
	if err := appendArchiveRow(archivePath(root), cells); err != nil {
		return "", err
	}
	// Закрытая зависимость выполнена: снять «[после <ID>]» со всех
	// остальных строк доски, протухшие маркеры на ней не живут.
	var depTouched []string
	for _, r := range b.Rows {
		if r.ID == p.ID {
			continue
		}
		base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf := splitTitle(r.Title)
		idx := -1
		for i, d := range deps {
			if d == p.ID {
				idx = i
				break
			}
		}
		if idx == -1 {
			continue
		}
		deps = append(deps[:idx], deps[idx+1:]...)
		r.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf)
		b.updateLine(r.LineIdx, formatRow(r))
		depTouched = append(depTouched, r.ID)
	}
	b.remove(row.LineIdx)
	// После удаления задачи пересчитываем ранги и порядок оставшихся строк:
	// закрытая задача больше не участвует в наследовании ранга (DK-428).
	moves, b, err := rehydrate(b)
	if err != nil {
		return "", err
	}
	if err := b.Save(); err != nil {
		return "", err
	}
	paths := []string{filepath.Join("docs", "TASKS.md"), filepath.Join("docs", "TASKS-archive.md")}
	if moved != "" {
		paths = append(paths, filepath.Join("docs", "tasks", p.ID+".md"), filepath.Join("docs", moved))
	}
	// Журнал чужого ревью едет в коммит закрытия вместе с файлом задачи: без
	// своего пути в pathspec переименование осталось бы в индексе, и дерево
	// доски стояло бы грязным до чужого коммита.
	if journalMoved != "" {
		paths = append(paths, reviewDraftRel(p.ID), journalMoved)
	}
	paths = append(paths, satellitePaths...)
	paths = append(paths, changedFiles...)
	tail, err := p.Commit.apply(root, paths)
	if err != nil {
		return "", err
	}
	msg := fmt.Sprintf("%s закрыта %s, строка в архиве%s%s", p.ID, date, stagesTail, spendTail)
	if moved != "" {
		msg += ", файл задачи в " + moved
	}
	if len(depTouched) > 0 {
		msg += ", маркер «после» снят у: " + strings.Join(depTouched, ", ")
	}
	msg += movesTail(moves)
	message := msg + tail
	// Обход ждущих идёт раньше разлива: разлив может катить поезд минутами, а
	// строке, ждавшей закрытия, голова нужна сразу (DK-932).
	if cliTx != nil {
		cliAfterUnlock = append(cliAfterUnlock, func() string { return wakeNote(root, p.Commit) + shipDrainNote(root) + "\n" + nextAfterClose() })
		return message, nil
	}
	message += wakeNote(root, p.Commit) + shipDrainNote(root) + "\n" + nextAfterClose()
	return message, nil
}

// shipDrainNote зовёт разлив поезда сразу после закрытия задачи (LLD DK-306,
// решение 4): очередь выката освободилась, и копящийся поезд надо увозить,
// пока есть кому увидеть его вывод. close не держит ship.lock (его держат
// только команды shipctl), поэтому дедлока нет. Вызов best-effort: доска уже
// записана и запушена, и держать закрытие ради чужого выката нельзя, провал
// дописывается в отчёт close предупреждением, а не ошибкой.
func shipDrainNote(root string) string {
	if _, err := exec.LookPath("shipctl"); err != nil {
		return "\nразлив не позван: shipctl не найден в PATH, поставить набор утилит devkit (python3 ~/projects/devkit/tools/devkitctl/devkitctl.py update)"
	}
	out, err := exec.Command("shipctl", "-C", root, "ship", "--drain").CombinedOutput()
	if err != nil {
		return fmt.Sprintf("\nпредупреждение: разлив упал: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if note := strings.TrimSpace(string(out)); note != "" {
		return "\n" + note
	}
	return ""
}

// gitMv переносит файл через git mv, а вне git-репозитория (или для
// неотслеживаемого файла) обычным rename. Возвращаемое staged=true значит, что
// перенос шёл через git mv и git знал исходный путь: только тогда исходный путь
// уместен в pathspec коммита. На неотслеживаемом файле git mv отбивается,
// срабатывает rename, и pathspec по исчезнувшему пути ронял бы коммит.
func gitMv(root, from, to string) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, err
	}
	if isStagingBoard(root) {
		return false, os.Rename(from, to)
	}
	if cliTx != nil {
		if err := os.Rename(from, to); err != nil {
			return false, err
		}
		cliIndexAction(root, from, to)
		return true, nil
	}
	cmd := exec.Command("git", "-C", root, "mv", from, to)
	if out, err := cmd.CombinedOutput(); err != nil {
		if renameErr := os.Rename(from, to); renameErr != nil {
			return false, fmt.Errorf("git mv: %v (%s); rename: %v", err, strings.TrimSpace(string(out)), renameErr)
		}
		return false, nil
	}
	return true, nil
}

// fullLinkRe находит markdown-ссылки вида [текст](цель)
var fullLinkRe = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)

// codeSpanRe находит инлайн-код в обратных кавычках: ссылка в примере команды
// это текст, а не ссылка.
var codeSpanRe = regexp.MustCompile("`+[^`]*`+")

// fenceRe находит забор блока кода: по CommonMark отступ не больше трёх
// пробелов, дальше три и больше символов ` или ~ подряд.
var fenceRe = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")

// rewriteLinksSkippingCodeBlocks переписывает ссылки в тексте функцией resolve,
// которая получает цель ссылки без якоря и возвращает новый путь (пустая строка
// значит «оставить как было»). Содержимое блоков кода не трогается.
func rewriteLinksSkippingCodeBlocks(text string, resolve func(path string) string) string {
	lines := strings.Split(text, "\n")
	fence := ""
	for i, line := range lines {
		if m := fenceRe.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			// Закрывает только забор из того же символа и не короче
			// открывающего, иначе вложенный ``` оборвал бы внешний ````.
			case m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(line[len(m[0]):]) == "":
				fence = ""
			}
			continue
		}
		if fence == "" {
			lines[i] = rewriteLinksInLine(line, resolve)
		}
	}
	return strings.Join(lines, "\n")
}

// rewriteLinksInLine отделяет у каждой ссылки якорь, отбрасывает пустые,
// внешние и mailto-цели и собирает ссылку обратно с путём от resolve.
func rewriteLinksInLine(line string, resolve func(path string) string) string {
	var out strings.Builder
	pos := 0
	for _, span := range codeSpanRe.FindAllStringIndex(line, -1) {
		out.WriteString(rewriteLinksOutsideCode(line[pos:span[0]], resolve))
		out.WriteString(line[span[0]:span[1]])
		pos = span[1]
	}
	out.WriteString(rewriteLinksOutsideCode(line[pos:], resolve))
	return out.String()
}

func rewriteLinksOutsideCode(line string, resolve func(path string) string) string {
	return fullLinkRe.ReplaceAllStringFunc(line, func(match string) string {
		m := fullLinkRe.FindStringSubmatch(match)
		if m == nil {
			return match
		}
		path, anchor, hasAnchor := strings.Cut(m[2], "#")
		if path == "" || strings.Contains(path, "://") || strings.HasPrefix(path, "mailto:") {
			return match
		}
		newPath := resolve(path)
		if newPath == "" {
			return match
		}
		if hasAnchor {
			anchor = "#" + anchor
		}
		return fmt.Sprintf("[%s](%s%s)", m[1], newPath, anchor)
	})
}

// rewriteLinksInFile переписывает относительные ссылки в файле при его переносе.
// Ссылка, которая разрешалась от oldBaseDir, переписывается так, чтобы разрешаться
// от newBaseDir в один и тот же целевой файл. Ссылки внутри блоков кода пропускаются.
func rewriteLinksInFile(filePath, oldBaseDir, newBaseDir string) error {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}

	result := rewriteLinksSkippingCodeBlocks(string(content), func(path string) string {
		newPath, err := filepath.Rel(newBaseDir, filepath.Join(oldBaseDir, path))
		if err != nil {
			return ""
		}
		return newPath
	})

	return os.WriteFile(filePath, []byte(result), 0o644)
}

// rewriteSatelliteRefs правит в перенесённом файле задачи пути собственных
// спутников docs/tasks/<ID>-... на архивный путь. Команды запуска сценариев
// живут в код-блоках, которые rewriteLinksInFile пропускает, поэтому это
// отдельная замена по подстроке, а не редактор ссылок.
func rewriteSatelliteRefs(filePath, id, year string) error {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	result := strings.ReplaceAll(string(content),
		"docs/tasks/"+id+"-",
		fmt.Sprintf("docs/tasks/archive/%s/%s-", year, id))
	return os.WriteFile(filePath, []byte(result), 0o644)
}

// moveTaskSatellites переносит файлы-спутники docs/tasks/<ID>-* в архивный
// каталог года тем же gitMv, что и файл задачи. Файл задачи <ID>.md и журнал
// ревью <ID>.review.md под шаблон <ID>-* не попадают, каталоги не трогаются.
// Возвращаются пути для pathspec коммита: прежний путь уместен только у
// файлов, которых git знал до переноса.
func moveTaskSatellites(root, id, year string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(root, "docs", "tasks", id+"-*"))
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, src := range matches {
		if fi, statErr := os.Stat(src); statErr != nil || fi.IsDir() {
			continue
		}
		rel := filepath.Join("docs", "tasks", filepath.Base(src))
		dstRel := filepath.Join("docs", "tasks", "archive", year, filepath.Base(src))
		staged, mvErr := gitMv(root, src, filepath.Join(root, dstRel))
		if mvErr != nil {
			return nil, mvErr
		}
		if staged {
			paths = append(paths, rel)
		}
		paths = append(paths, dstRel)
	}
	return paths, nil
}

// skipDirs это директории, которые пропускаются при поиске файлов
var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "target": true,
	"local-docs": true, ".venv": true, "venv": true, "__pycache__": true,
	".idea": true, ".vscode": true,
}

// findAndRewriteReferencesToFile заменяет ссылки на oldPath ссылками на
// newPath. Возвращает изменённые Markdown-файлы из обойдённых каталогов.
// Ссылки внутри блоков кода пропускаются.
func findAndRewriteReferencesToFile(root, oldPath, newPath string) ([]string, error) {
	var changed []string
	moves := map[string]string{filepath.Clean(oldPath): filepath.Clean(newPath)}
	err := walkReferenceFiles(root, false, func(path string, _ os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		rewritten := rewriteReferenceLinks(string(content), filepath.Dir(path), moves)
		if rewritten == string(content) {
			return nil
		}
		if err := os.WriteFile(path, []byte(rewritten), 0o644); err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		changed = append(changed, rel)
		return nil
	})
	return changed, err
}

func walkReferenceFiles(root string, skipDocs bool, visit func(string, os.FileInfo, error) error) error {
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if info != nil && info.IsDir() && (skipDirs[info.Name()] || (skipDocs && path == filepath.Join(root, "docs"))) {
			return filepath.SkipDir
		}
		if err != nil {
			return visit(path, info, err)
		}
		if !info.IsDir() && strings.HasSuffix(path, ".md") {
			return visit(path, info, nil)
		}
		return nil
	})
}

func rewriteReferenceLinks(text, dir string, moves map[string]string) string {
	return rewriteLinksSkippingCodeBlocks(text, func(linkPath string) string {
		target, ok := moves[filepath.Join(dir, linkPath)]
		if !ok {
			return ""
		}
		relative, err := filepath.Rel(dir, target)
		if err != nil {
			return ""
		}
		return relative
	})
}

func cmdSort(root string, c CommitOpts) (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	if err := boardGuard(root, "sort"); err != nil {
		return "", err
	}
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	before := append([]string{}, b.Lines...)
	legacy := b.Legacy
	// Сортировка это же и пересчёт поправок: хвост скобки производный, и
	// команда, переставляющая Backlog по R_eff, обязана сперва этот R_eff
	// посчитать (DK-428).
	moves, b, err := rehydrate(b)
	if err != nil {
		return "", err
	}
	changed := 0
	for i, ln := range b.Lines {
		if i < len(before) && before[i] != ln {
			changed++
		}
	}
	// Разбор доски старого формата уже перевёл строки в памяти, sort тогда
	// сохраняет файл даже без перестановок: это штатный способ миграции.
	if changed == 0 && !legacy {
		return "Backlog уже отсортирован", nil
	}
	if err := b.Save(); err != nil {
		return "", err
	}
	tail, err := c.apply(root, []string{filepath.Join("docs", "TASKS.md")})
	if err != nil {
		return "", err
	}
	if changed == 0 {
		return "доска переведена в формат с колонкой «Цена»" + tail, nil
	}
	return fmt.Sprintf("Backlog пересортирован, строк переставлено: %d%s%s", changed, movesTail(moves), tail), nil
}

func cmdID(root string) (string, error) {
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	arch, err := LoadArchive(archivePath(root))
	if err != nil {
		return "", err
	}
	drafts, err := loadDraftsWithHistory(root, true)
	if err != nil {
		return "", err
	}
	reserved, err := reservedAll(root)
	if err != nil {
		return "", err
	}
	return nextID(b, arch, drafts, reserved)
}
