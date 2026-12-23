package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/reviewnote"
	"github.com/dronrider/devkit/internal/trace"
)

// PushParams это параметры команды push.
type PushParams struct {
	CheckOnly bool
	// RemoteSHA и LocalSHA нужны только с CheckOnly: их называет git в
	// строке stdin вызова pre-push, сама команда push вычисляет диапазон
	// сама через origin/main и текущий main.
	RemoteSHA, LocalSHA string
	// PushedRef это пушимая ссылка (remote_ref из строки pre-push, вида
	// refs/heads/dk-1324). По ней DK-1324 судит, что пуш идёт в ветку
	// задачи: обход идёт только когда пушимая ссылка это ветка задачи, а
	// не когда текущая ветка работы совпала с ней случайно (git push
	// HEAD:main из-под ветки задачи обходом не идёт). Пустая строка
	// обход не открывает: судить нечего.
	PushedRef        string
	HookRemote       string
	Question, Renew  bool
	AnswerID, Answer string
}

// cmdPush is the publication entry point. Merely requesting or answering
// a question never changes a Git ref.
func cmdPush(root string, p PushParams) (string, error) {
	if p.CheckOnly {
		if p.HookRemote != "" {
			return "", publication.CheckHook(root, p.HookRemote, p.PushedRef, p.RemoteSHA, p.LocalSHA)
		}
		return checkOnlyVerdict(root, p)
	}
	primary, _, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	root = primary
	if corpActive(root) {
		return "", corpRefused("push")
	}
	if p.Question || p.AnswerID != "" {
		return pushRequest(root, p)
	}
	unlock, err := acquireLock(root, lockWho("push", ""))
	if err != nil {
		return "", err
	}
	defer unlock()
	main, err := preflight(root)
	if err != nil {
		return "", err
	}
	waiting, err := readVerifiedRevert(root)
	if err != nil {
		return "", err
	}
	if waiting != nil {
		request, err := publication.CurrentRequest(root)
		if err != nil {
			return "", err
		}
		if waiting.matches(request) {
			head, err := git(root, "rev-parse", "--verify", "refs/heads/"+main+"^{commit}")
			if err != nil {
				return "", err
			}
			if head == waiting.Commit {
				return request.Text + "\nЗапрос " + request.ID + "\n" + waiting.resumeHint(), nil
			}
		}
	}
	// The publication primitive checks the actual push URL and remote SHA.
	// Keep the release queue and its pending attempt authoritative.
	result, err := publishMain(root, main, mainPublicationOptions{
		autonomous: autonomousOn(root), renew: p.Renew,
	})
	if err == nil && result.Record != nil && result.Record.Kind == publication.Mixed && !release.IsRevertMode(result.Record.ReleaseMode) {
		result.Message += "\nПродолжить выпуск опубликованного состава: shipctl deploy <ID> или shipctl ship."
	}
	return result.Message, err
}

func pushRequest(root string, p PushParams) (string, error) {
	if !p.Question {
		if err := publication.Reply(root, p.AnswerID, "console:"+p.AnswerID, p.Answer); err != nil {
			return "", err
		}
	}
	request, err := publication.CurrentRequest(root)
	if err != nil {
		return "", err
	}
	waiting, err := readVerifiedRevert(root)
	if err != nil {
		return "", err
	}
	if p.Question {
		if request == nil {
			return "запроса публикации нет", nil
		}
		text := request.Text + "\nЗапрос " + request.ID
		if waiting != nil && waiting.matches(request) {
			text += "\n" + waiting.resumeHint()
		}
		return text, nil
	}
	if waiting != nil && waiting.matches(request) && request.ID == p.AnswerID {
		return "ответ записан локально. " + waiting.resumeHint(), nil
	}
	return "ответ записан локально; состав перед отправкой сверит shipctl push", nil
}

type mainPublicationOptions struct {
	expectedSHA    string
	autonomous     bool
	renew          bool
	explicitDeploy bool
	revert         *verifiedRevert
	rollback       bool
	localRollback  bool
}

var errRollbackJoinsTrain = errors.New("откат сохранён локально. Оставшийся поезд публикуется через shipctl ship")

func publishMain(root, main string, options mainPublicationOptions) (publication.Result, error) {
	cfg, err := loadDeployConfig(root)
	if err != nil {
		return publication.Result{}, err
	}
	if releaseByPush(cfg) && options.explicitDeploy {
		return publication.Result{}, fmt.Errorf("на проекте с выпуском по пушу команда проверки берётся из deploy_check")
	}
	resume := options.revert != nil && options.revert.RemoteKey != ""
	validateQueue := func(s *publication.Snapshot, b *board, destination publication.Destination) error {
		revert := options.revert
		if err := publicationQueue(root, s, b, destination, revert); err != nil {
			return err
		}
		if resume && !revert.compensated {
			return fmt.Errorf("проверенная компенсация больше не совпадает с очередью на origin; сверить состояние выката")
		}
		if revert != nil && revert.compensated && !resume && (!options.autonomous || releaseByPush(cfg)) {
			return saveVerifiedRevert(root, revert)
		}
		return nil
	}
	var validateCurrent func(*publication.Record, publication.Destination) error
	if resume {
		validateCurrent = func(rec *publication.Record, destination publication.Destination) error {
			if options.renew {
				return fmt.Errorf("откат уже на origin, новый запрос не нужен; сверить состояние через shipctl revert %s --resume", options.revert.ID)
			}
			r := options.revert
			if rec == nil || rec.State != "confirmed" || rec.ObservedSHA != r.Commit || !r.matchesSnapshot(rec.Snapshot) {
				return fmt.Errorf("нет подтверждённой публикации точного отката; сверить origin и состояние выката")
			}
			if err := guardAttempt(root); err != nil {
				return err
			}
			b, err := loadBoardRef(root, r.Commit)
			if err != nil {
				return err
			}
			return validateQueue(&rec.Snapshot, b, destination)
		}
	}
	return publication.Publish(root, "refs/heads/"+main, publication.Options{
		Autonomous: options.autonomous, ExpectedSHA: options.expectedSHA, Renew: options.renew,
		ValidateCurrent: validateCurrent,
		Validate: func(s *publication.Snapshot, destination publication.Destination) error {
			if err := rangeVerdict(root, s.BaseSHA, s.PublishedSHA); err != nil {
				return err
			}
			b, err := loadBoardRef(root, s.PublishedSHA)
			if err != nil {
				return err
			}
			if err := guardAttempt(root); err != nil {
				return err
			}
			switch {
			case options.rollback && releaseByPush(cfg):
				s.ReleaseMode = release.ByRevertPush
			case options.rollback:
				s.ReleaseMode = release.ByRevert
			case releaseByPush(cfg):
				s.ReleaseMode = release.ByPush
			default:
				s.ReleaseMode = release.ByCommand
			}
			if !options.rollback {
				pending, err := pendingPublication(root, main)
				if err != nil {
					return err
				}
				if pending != nil {
					return fmt.Errorf("публикация ждёт завершения выпуска %s (%s): shipctl ship", pending.ID, pending.PublishedSHA)
				}
			}

			if err := publicationTasks(root, s, b, options.explicitDeploy); err != nil {
				return err
			}
			if len(s.Apps) == 0 {
				return validateQueue(s, b, destination)
			}
			if options.localRollback {
				// The remote tag can prove a real compensation even when the
				// local tag still places the task in the unpublished train.
				if err := publicationQueue(root, s, b, destination, options.revert); err != nil {
					return err
				}
				if options.revert == nil || !options.revert.compensated {
					return errRollbackJoinsTrain
				}
			}
			train, strays, err := trainTasksFrom(root, s.BaseSHA, s.PublishedSHA, b)
			if err != nil {
				return err
			}
			if len(strays) != 0 {
				return fmt.Errorf("публикация остановлена: код к выпуску есть у задач вне In progress: %s", strayList(strays))
			}
			if err := releaseTreeAt(root, s.PublishedSHA, train); err != nil {
				return err
			}
			admissions, err := releaseAdmissions(root, s.PublishedSHA, b, train)
			if err != nil {
				return err
			}
			if err := confirmUIAdmissions(root, admissions...); err != nil {
				return err
			}
			if err := releaseTreeAt(root, s.PublishedSHA, train); err != nil {
				return err
			}
			return validateQueue(s, b, destination)
		},
	})
}

func publicationQueue(root string, s *publication.Snapshot, b *board, destination publication.Destination, revert *verifiedRevert) error {
	remote, err := destination.TagCommit(deployTag)
	if err != nil {
		return err
	}
	ref := remote
	if ref == "" {
		ref = s.PublishedSHA
	} else if _, err := git(root, "merge-base", "--is-ancestor", remote, s.BaseSHA); err != nil {
		return fmt.Errorf("тег %s не входит в историю ветки на origin; сверить точку выката и повторить публикацию", deployTag)
	}
	refs := []string{ref}
	if destination.SharesFetch() {
		local, err := git(root, "rev-parse", "--verify", "--quiet", "refs/tags/"+deployTag+"^{commit}")
		if err == nil {
			if _, err := git(root, "merge-base", "--is-ancestor", local, ref); err != nil {
				// A local deployment may be ahead while its tag still awaits synchronization.
				refs = append(refs, local)
			}
		}
	}
	for _, ref := range refs {
		busy, _, err := checkQueueAt(root, ref, b)
		if err != nil {
			return err
		}
		if ref == remote && revert != nil && slices.Contains(busy, revert.ID) {
			allowed, err := revert.covers(root, s, remote)
			if err != nil {
				return err
			}
			if allowed {
				busy = slices.DeleteFunc(busy, func(id string) bool { return id == revert.ID })
				revert.compensated = true
			}
		}
		if len(busy) != 0 {
			return fmt.Errorf("публикация ждёт проверки выката: %s", strings.Join(busy, ", "))
		}
	}
	return nil
}

func releaseTreeAt(root, revision string, ids []string) error {
	current, err := git(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if current != revision {
		return fmt.Errorf("основное дерево и состав публикации различаются; повторите shipctl push из основной ветки")
	}
	return requireCleanShip(root, ids)
}

// taskRolledBack checks the published range from its tip back to this merge.
func taskRolledBack(lines []string, task publication.Task) bool {
	for _, line := range lines {
		sha, subject, _ := strings.Cut(line, "\t")
		if isRevertSubject(subject) && ownsSubject(subject, task.ID) {
			return true
		}
		if sha == task.MergeSHA {
			break
		}
	}
	return false
}

func publicationTasks(root string, s *publication.Snapshot, b *board, explicitDeploy bool) error {
	subjects, err := git(root, "log", "--topo-order", "--format=%H%x09%s", s.BaseSHA+".."+s.PublishedSHA)
	if err != nil {
		return err
	}
	outgoing := make(map[string]bool, len(s.Commits))
	for _, sha := range s.Commits {
		outgoing[sha] = true
	}
	subjectsByTask := make(map[string][]string)
	recorded := make(map[string][]string)
	lines := strings.Split(subjects, "\n")
	for _, line := range slices.Backward(lines) {
		sha, subject, _ := strings.Cut(line, "\t")
		if id := firstID(subject, b.prefixOr("DK")); id != "" {
			subjectsByTask[id] = append(subjectsByTask[id], sha)
		}
	}
	for _, rows := range b.sects {
		for _, row := range rows {
			shas := subjectsByTask[row.ID]
			var sha string
			if len(shas) > 0 {
				sha = shas[len(shas)-1]
			}
			// The merge record gives the actual tip even after a board commit.
			merges, err := latestMergedShasAt(root, s.PublishedSHA, row.ID)
			if err != nil {
				return err
			}
			for _, merged := range merges {
				full, err := git(root, "rev-parse", "--verify", merged+"^{commit}")
				if err == nil && outgoing[full] {
					recorded[row.ID] = append(recorded[row.ID], full)
				}
			}
			if shas := recorded[row.ID]; len(shas) > 0 {
				sha = shas[0]
			}
			task := publication.Task{ID: row.ID, MergeSHA: sha}
			if sha != "" && (release.IsRevertMode(s.ReleaseMode) || !taskRolledBack(lines, task)) {
				s.Tasks = append(s.Tasks, task)
			}
		}
	}
	sort.Slice(s.Tasks, func(i, j int) bool { return s.Tasks[i].ID < s.Tasks[j].ID })
	paths, err := mergeRangePaths(root, s.BaseSHA, s.PublishedSHA)
	if err != nil {
		return err
	}
	if len(nonDocsPaths(paths)) == 0 {
		return nil
	}
	var comps []deployComponent
	if !explicitDeploy {
		comps, err = matchComponents(root, paths)
		if err != nil {
			return err
		}
	}
	s.Apps = componentNames(comps)
	if len(s.Apps) == 0 {
		s.Apps = []string{"default"}
	}
	for i := range s.Tasks {
		task := &s.Tasks[i]
		var touched []string
		for _, sha := range append(recorded[task.ID], subjectsByTask[task.ID]...) {
			raw, err := git(root, "diff-tree", "-r", "-m", "--no-commit-id", "--no-renames", "--name-only", sha, "--")
			if err != nil {
				return err
			}
			touched = append(touched, pathLines(raw)...)
		}
		if len(touched) == 0 {
			continue
		}
		if len(s.Apps) == 1 && s.Apps[0] == "default" && len(comps) == 0 {
			if len(nonDocsPaths(touched)) > 0 {
				task.Apps = s.Apps
			}
			continue
		}
		matches, err := matchComponents(root, touched)
		if err != nil {
			return err
		}
		task.Apps = componentNames(matches)
	}
	return nil
}

func syncBoardPush(root, main string) (string, error) {
	result, err := publication.Publish(root, "refs/heads/"+main, publication.Options{BoardSync: true})
	return result.Message, err
}

// checkOnlyVerdict судит пару sha вместо пуша: что пропустить, а что отбить,
// решает калитка DK-602 (диапазон коммитов), ворот следа ревью и автономный
// режим DK-1324. Порядок важен: новый пуш (нулевой remote_sha) мерить не с
// чего, его судит только автономность по пушимой ссылке, а остальное идёт
// прежним ходом.
func checkOnlyVerdict(root string, p PushParams) (string, error) {
	zero := "0000000000000000000000000000000000000000"
	branch := pushedBranchName(p.PushedRef)
	// DK-1324: в автономном режиме ворот следа ревью для веток задач
	// снимается, коммиты с легитимным ID задачи проходят без спроса. Судит
	// обход пушимую ссылку, а не текущую ветку работы: git push HEAD:main
	// из-под ветки задачи обходом не идёт, main остаётся вопросом человеку.
	// Ветка первой: имя проверить дешевле, чем открыть deploy.local.
	autonomousTask := branch != "" && taskIDFromBranch(root, branch) != "" && autonomousOn(root)
	if p.RemoteSHA == zero {
		// Первый пуш ветки: remote_sha нулевой, движение вперёд от
		// известного ремоута мерять не с чего. Пусть судит калитка: ветка
		// задачи в автономном режиме проходит, остальное под отбой.
		// Диапазон первых коммитов меряется от origin/main, когда remote в
		// дереве есть, чтобы голый код без ID не ушёл молча; после пуша
		// опорой следующих становится вершина ветки, а слияние в main
		// держат ворота shipctl merge.
		if !autonomousTask {
			name := strings.TrimSpace(p.PushedRef)
			if name == "" {
				name = "ссылка без имени"
			}
			return "", fmt.Errorf("новая ветка %s: первый пуш из сессии агента идёт только в автономном режиме и только на ветку задачи", name)
		}
		if main, merr := mainBranch(root); merr == nil {
			if base, berr := git(root, "rev-parse", "--verify", "--quiet", "origin/"+main); berr == nil {
				if err := rangeVerdict(root, strings.TrimSpace(base), p.LocalSHA); err != nil {
					return "", err
				}
			}
		}
		return fmt.Sprintf("новая ветка %s пропущена: автономный режим, ветка задачи", branch), nil
	}
	if err := rangeVerdict(root, p.RemoteSHA, p.LocalSHA); err != nil {
		return "", err
	}
	if autonomousTask {
		return fmt.Sprintf("диапазон %s..%s пропущен: автономный режим, ветка задачи",
			short(p.RemoteSHA), short(p.LocalSHA)), nil
	}
	if err := reviewTraceGate(root, p.RemoteSHA, p.LocalSHA); err != nil {
		return "", err
	}
	return fmt.Sprintf("диапазон %s..%s пропущен: доска либо код со следом ревью",
		short(p.RemoteSHA), short(p.LocalSHA)), nil
}

// autonomousOn говорит, включён ли автономный режим (DK-1324) по deploy.local
// основного чекаута: файл gitignored и лежит в нём, из worktree задачи он не
// виден, поэтому читается через primaryRoot.
func autonomousOn(root string) bool {
	primary, _, err := primaryRoot(root)
	if err != nil {
		return false
	}
	cfg, err := loadDeployConfig(primary)
	return err == nil && cfg.Autonomous
}

// rangeVerdict решает критерий DK-602 для диапазона remote..local: пуск
// разрешён, если каждый коммит диапазона либо чистая доска (boardOnly), либо
// код с ID задачи в subject, которая на доске сейчас не в Backlog. Голый код
// без такого ID и код с ID из Backlog отбивают весь диапазон разом, отказ
// называет первый такой коммит по имени, чтобы находка сразу показывала, что
// чинить. ID ищется тем же способом, что и владение коммитом в revert
// (firstID): первый токен вида «<префикс>-<число>» в subject, префикс берётся
// с доски, а не гадается по любым заглавным буквам, иначе «UTF-8» в тексте
// коммита занял бы его место (как уже бывало у ownsSubject).
func rangeVerdict(root, remoteSHA, localSHA string) error {
	if remoteSHA == "" || localSHA == "" {
		return fmt.Errorf("пустой sha в диапазоне пуша")
	}
	log, err := git(root, "log", "--reverse", remoteSHA+".."+localSHA, "--format=%H%x09%s")
	if err != nil {
		return err
	}
	log = strings.TrimSpace(log)
	if log == "" {
		return nil
	}
	b, err := loadBoard(root)
	if err != nil {
		// Доски в репозитории нет вовсе (MR чужого трекера, ветка без
		// трекера): ID задачи взять неоткуда, и критерий DK-602 тут
		// неприменим. Код такого репозитория судит ворот следа ревью, он
		// стоит следом и доски не требует.
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	pref := b.prefixOr("DK")
	for _, ln := range strings.Split(log, "\n") {
		sha, subj, ok := strings.Cut(ln, "\t")
		if !ok {
			continue
		}
		// --no-renames: без него --name-only печатает у переименования
		// только путь назначения, и перенос кода в docs/tasks/ сошёл бы за
		// доску (та же дыра, которую закрывал старый хук до этой калитки).
		files, err := git(root, "show", "--no-renames", "--name-only", "--pretty=", sha)
		if err != nil {
			return err
		}
		if boardOnly(root, files) {
			continue
		}
		id := firstID(subj, pref)
		if id == "" {
			return fmt.Errorf("код без ID задачи в subject у %s %q: рубеж пускает диапазон, только когда каждый код-коммит несёт ID вида %s-NNN не из Backlog", short(sha), subj, pref)
		}
		switch b.sectOf(id) {
		case "backlog":
			return fmt.Errorf("%s ещё в Backlog у %s %q: код с её ID до взятия задачи в работу рубеж считает чужим", id, short(sha), subj)
		case "":
			// Живой доски мало: loadBoard не видит docs/TASKS-archive.md, а
			// фикс уже закрытой и заархивированной задачи это обычный,
			// ожидаемый код-коммит (сама DK-602 сюда попадёт после своего
			// закрытия). Отбой только когда ID не найден нигде, ни в
			// работе, ни в архиве: тогда это опечатка, выдуманный номер или
			// задача, которую ещё не завели.
			inArchive, err := archiveHas(root, id)
			if err != nil {
				return err
			}
			if !inArchive {
				return fmt.Errorf("%s не найдена ни на доске, ни в архиве у %s %q: похоже на опечатку, выдуманный номер или незаведённую задачу; легитимный код закрытой задачи нашёлся бы в docs/TASKS-archive.md", id, short(sha), subj)
			}
		}
	}
	return nil
}

// short укорачивает sha для сообщений и ошибок, полный sha возвращается как
// есть, когда он и так короче.
func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// reviewTraceGate требует след ревью у диапазона, в котором есть код. Правило
// одно на все происхождения правки: код агента не уходит в origin и не
// становится MR без ревью, а ревью идёт по скиллу review свежим контекстом, не
// тем, который правку писал. Ворот требует актуальный полный отчёт и след
// одного из двух видов: git-заметка ревью ровно на HEAD (её пишет `taskctl review level` и
// `taskctl review clean` там, где доски нет) либо строка уровня в файле задачи
// ветки доски. Заметка судится по отправляемому SHA, а не по любому предку: код, дописанный
// после ревью, ревью не проходил, и след предка про него ничего не говорит.
//
// Чистая доска без единого код-коммита проходит без следа: правило требует
// пушить коммит доски сразу, а ревьюить там нечего. Прямая команда пользователя
// (DEVKIT_PUSH_OK=1) снимает этот ворот вместе с рубежом пуша: она снимается
// раньше, в самом хуке, и до проверки дело не доходит. Имя переменной в текст
// отказа не идёт (DK-763). Субагент читает отказ как список того, что можно
// сделать самому, а подсказка человеческого обхода в нём читается инструкцией.
func reviewTraceGate(root, remoteSHA, localSHA string) error {
	code, err := hasCodeCommit(root, remoteSHA, localSHA)
	if err != nil || !code {
		return err
	}
	head, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	noted, err := reviewnote.Has(root, localSHA)
	if err != nil {
		return err
	}
	if noted {
		note, err := reviewnote.Read(root, localSHA)
		if err != nil {
			return err
		}
		label := ""
		for _, line := range strings.Split(note, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "Ярлык:") {
				if label != "" {
					return fmt.Errorf("в заметке ревью повторён ярлык отчёта")
				}
				label = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "Ярлык:"))
			}
		}
		if label == "" {
			return fmt.Errorf("в заметке ревью нет ярлыка отчёта; выполните taskctl review audit <ярлык> --base <база> и повторите ревью")
		}
		return reviewAuditGate(root, label, false, localSHA)
	}
	seen := "заметки ревью на HEAD нет"
	if id := branchTaskID(root); id != "" {
		if trace.HasReviewLevel(readTaskDoc(root, id)) {
			if head != localSHA {
				return fmt.Errorf("отчёт задачи %s относится к текущей ветке; для пуша %s переключитесь на отправляемую ветку либо запишите её ревью git-заметкой", id, short(localSHA))
			}
			return reviewAuditGate(root, id, true, localSHA)
		}
		seen = fmt.Sprintf("заметки ревью на HEAD нет, строки уровня в docs/tasks/%s.md тоже", id)
	}
	return fmt.Errorf(`нет следа ревью у кода в диапазоне %s..%s (%s, HEAD %s).
Ревью идёт по скиллу review свежим контекстом, а не тем, который писал правку.
След ставится одной командой:
  вне доски: taskctl review level <ярлык> <0-3> "причина" (заметка git на HEAD, ref %s),
    ревью без замечаний это taskctl review clean <ярлык> "пояснение";
  у ветки задачи доски: taskctl review level <ID> <0-3> "причина", строка встаёт в docs/tasks/<ID>.md.
Обход остаётся за человеком, он описан в README shipctl.`,
		short(remoteSHA), short(localSHA), seen, short(head), reviewnote.Ref)
}

// reviewAuditGate проверяет файлы выпускаемого коммита, не смешивая их
// с незакоммиченной работой других сессий в общем дереве.
func reviewAuditGate(root, id string, board bool, sha string) error {
	if sha == "" {
		var err error
		sha, err = git(root, "rev-parse", "HEAD")
		if err != nil {
			return err
		}
	}
	path, err := reviewaudit.Path(root, id, board)
	if err != nil {
		return err
	}
	if err := reviewaudit.ValidateAt(root, path, id, sha); err != nil {
		return fmt.Errorf("отчёт ревью %s не готов: %w", id, err)
	}
	return nil
}

// hasCodeCommit говорит, есть ли в диапазоне хоть один код-коммит, то есть
// коммит с диффом за пределами доски. Критерий тот же, что у rangeVerdict, и
// --no-renames тут по той же причине: без него перенос кода в docs/tasks/ сошёл
// бы за доску.
func hasCodeCommit(root, remoteSHA, localSHA string) (bool, error) {
	if remoteSHA == "" || localSHA == "" {
		return false, fmt.Errorf("пустой sha в диапазоне пуша")
	}
	log, err := git(root, "log", "--format=%H", remoteSHA+".."+localSHA)
	if err != nil {
		return false, err
	}
	for _, sha := range strings.Fields(log) {
		files, err := git(root, "show", "--no-renames", "--name-only", "--pretty=", sha)
		if err != nil {
			return false, err
		}
		if !boardOnly(root, files) {
			return true, nil
		}
	}
	return false, nil
}

// branchTaskID достаёт ID задачи из имени текущей ветки: ветку задачи зовут
// строчным ID с хвостом-слагом или без (`dk-005`, `dk-005-worktree`), тем же
// правилом её узнаёт merge (branchOfTask). Пустая строка значит, что ветка не
// про задачу доски или доски тут нет вовсе, и след ревью остаётся искать в
// заметке.
func branchTaskID(root string) string {
	branch, err := git(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return taskIDFromBranch(root, branch)
}

// taskIDFromBranch то же имя задачи, но по названной ветке: её зовёт
// автономный обход DK-1324 по пушимой ссылке, когда текущая ветка работы
// может быть и не пушимой.
func taskIDFromBranch(root, branch string) string {
	b, err := loadBoard(root)
	if err != nil {
		return ""
	}
	pref := b.prefixOr("DK")
	m := regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(pref) + `-([0-9]+)($|-)`).
		FindStringSubmatch(strings.TrimSpace(branch))
	if m == nil {
		return ""
	}
	return pref + "-" + m[1]
}

// pushedBranchName срезает с пушимой ссылки префикс refs/heads/: по остатку
// автономный режим узнаёт ветку задачи. Тег и прочие refs дают пустую
// строку, голое имя ветки проходит как есть: без префикса регексп задачи
// всё равно не соберётся на случайном тексте.
func pushedBranchName(ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "refs/heads/") {
		return strings.TrimPrefix(ref, "refs/heads/")
	}
	if strings.HasPrefix(ref, "refs/") {
		return ""
	}
	return ref
}

// checkRoot находит дерево для проверки диапазона. Доска главнее: в проекте с
// доской проверка идёт от её корня и ничего не меняется. Без доски берётся
// вершина git-дерева, потому что ворот следа ревью стоит и там, где задач нет
// вовсе, а прежний отказ «не нашёл docs/TASKS.md» запирал бы там любой пуш.
func checkRoot(dir string) (string, error) {
	if root, err := findRoot(dir); err == nil {
		return root, nil
	}
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("ни доски, ни git-дерева вверх от %s: проверять диапазон не в чем", dir)
	}
	return strings.TrimSpace(top), nil
}
