package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/dronrider/devkit/internal/frame"
)

const usageText = `shipctl: слияние и откат задач по правилам доски (RULES.board.md)

  status                          очередь выката по секциям доски, поезд,
                                  worktree задач и вердикт, можно ли сливать
  start <ID> --from <проект чата>   продолжить из чата в отдельной копии
  handback <ID> --from <клон>      вернуть запуск после переноса ветки
  start <ID> [--slug хвост]       взять задачу в работу в отдельном дереве:
        [--push]                  ветка по ID в git worktree рядом с проектом
                                  (../<проект>-<id>), задача из Backlog
                                  переводится в In progress; основной чекаут
                                  остаётся на main, и параллельные сессии не
                                  толкаются в одном рабочем дереве
                                  Код 3 в Codex: план сохранён, проверьте
                                  привязку через agentctl codex status <ID>.
  code <ID> [--dry-run] [--probe] открыть окно vscode на копии окна
                                  (../<проект>-<поставщик>) и переключить её на
                                  ветку задачи; ключи второй подписки едут в
                                  настройки самой копии, а порядок первого
                                  запуска с нуля лежит в tools/shipctl/README.md.
                                  --dry-run печатает окружение и не запускает
                                  редактор, --probe стучится в endpoint
                                  подписки и называет модель из ответа
  merge <ID> [--test "cmd"]       проверки готовности, ребейз, тесты и
        [--lock-wait 30m]          локальное fast-forward-слияние в main.
        [--no-wait]               Независимые слияния не ждут очереди выката.
                                  Следующий шаг публикации: shipctl push.
                                  Занятый замок конвейера ждётся: держатель
                                  печатается сразу, срок задаёт --lock-wait
                                  (умолчание 30m), --no-wait возвращает
                                  мгновенный отказ для скриптов
  queue [--drain] [--test "cmd"]  очередь слияний: строки In progress с
        [--hold ID --reason "..."] веткой по убыванию ранга, с повторами и
        [--free ID] [--push]      причиной прошлого отказа. Без ключей печатает
                                  состав, --drain сливает одну готовую ветку
                                  поездом (зовёт тик devkitctl watch; пустая
                                  очередь и занятый конвейер
                                  выходят нулём со строкой «очередь слияний
                                  пуста»), --hold снимает строку с очереди,
                                  --free возвращает и обнуляет повторы.
                                  Отбитая нагрузочной краснотой вне диффа
                                  ветка встаёт в хвост сама, потолок повторов
                                  три; своя краснота и конфликт ребейза выводят
                                  строку из очереди с записью в файл задачи
  ship [--deploy "cmd"] [--push]  выпуск поезда. С origin сначала подтверждает
        [--drain]                 публикацию состава, затем выпускает принятую
                                  версию или сверяет выкат, начатый по пушу.
                                  После подтверждения выпуска обновляет тег
                                  deployed и переводит задачи выпуска в Check.
                                  --push требует origin и синхронизирует тег
                                  и доску после подтверждения выпуска.
                                  --drain для close и watch пропускает пустой
                                  поезд, занятую очередь или конвейер и
                                  ожидание зависимости с кодом 0. При сбое
                                  опубликованного выпуска результат хранится
                                  по компоненту. Повтор сверяет неизвестный
                                  итог и пропускает подтверждённые компоненты.
                                  В локальном проекте повтор прежнего сбоя
                                  ждёт запуска без --drain.
  deploy <ID>                     продолжить выпуск подтверждённой публикации задачи
  check-run [ID...] [--json]      поднять проверяющего по строкам Check без
                                  отметки smoke (все, когда ID не названы):
                                  отбор общий с выкатом, модель ярусом ревью,
                                  независимость несёт отдельная сессия
                                  прогона, голова командой taskctl run; зовёт
                                  тик devkitctl watch, --json для него, выход
                                  1 на отказе нужного подъёма
  control-run [ID...] [--json]    поднять инспектора контроля по строкам
                                  работы с контролем в окне срока (все, когда
                                  ID не названы): риски срыва кладутся
                                  черновиком, зовёт тик devkitctl watch,
                                  --json для него, выход 1 на отказе нужного
                                  подъёма
  smoke <ID> [--push]             отметить прогон агентской части сценария
                                  после выката: строка «smoke прогнан, <дата>»
                                  в разделе «Выкат» файла задачи; с отметкой
                                  очередь выката свободна, а закрытие идёт
                                  своим ходом: агентскую строку доводит до Done
                                  тик devkitctl watch, приёмка видов mixed и
                                  user остаётся в Check за человеком
                                  у архивной задачи отмечает проверку перед
                                  возвратом через taskctl reopen
  revert <ID> [--test "cmd"]      откат коммитов задачи с main (ищутся по ID
         [-m "..."] [--push]      в subject, коммиты доски не трогаются),
                                  возврат задачи в In progress и снятие
                                  признака провала проверки; задачу из
                                  невыкаченного поезда снимает без деплоя
  revert <ID> --resume [--renew]   продолжить проверенный откат после ответа
  foreign-fails --since срок    число слияний за срок, отбитых компонентом вне
                                  диффа задачи (24h, 30m, 7d, 2w): своя
                                  краснота в счёт не идёт, читает журнал
                                  .devkit/test-runs.log
  push [--question|--renew]       отправить состав main по правилам согласия.
                                  --question показывает сохранённый вопрос,
                                  --renew запрашивает согласие после отказа.
  push --answer ID yes|no         записать ответ без отправки
  push --check-only remote_sha local_sha [ref]
                                  проверить диапазон без отправки. Код-коммиты
                                  должны нести в subject ID задачи вне Backlog.
                                  hooks/pre-push передаёт ref, чтобы распознать
                                  автономный пуш в ветку задачи (DK-1324).

Команды тестов и выката передаются строкой и выполняются через sh -c.
merge берёт команду из --test или ключа test в .devkit/deploy.local.
Без команды merge отказывает. revert без --test пропускает тесты.

При autonomous=false публикация кода ждёт согласия с составом. При true
код можно опубликовать без нового вопроса. Уже открытый вопрос действует
в обоих режимах. Ответ принимает shipctl push --answer ID yes|no.
Повторный push сверяет состав перед отправкой. Чистая доска
синхронизируется отдельно.

С origin установка идёт после подтверждённой публикации, в том числе при
autonomous=false после согласия. Команды берутся из .devkit/deploy.local.
Для отдельной установки ship --deploy задаёт команду явно. При
deploy_on_push=true shipctl наблюдает уже начатый выкат через deploy_check.
Без origin ship запускает настроенную команду или компоненты при
autonomous=true. Явный --deploy действует в обоих режимах. Если нет ни
команды, ни выбранных компонентов, выкат остаётся за пользователем.
Ключ deploy_timeout ограничивает время команды (по умолчанию 30m).
По истечении срока команда останавливается с потомками.
Доску двигает taskctl из PATH.
Каталог конфига второй подписки лежит в машинном слое, вне репозиториев
(~/.devkit/claude-glm/settings.json): болванку раскладывает devkitctl doctor
--fix, endpoint и токен пользователь вписывает туда один раз, а нехватку ключей
называет devkitctl doctor. Токен shipctl не печатает никогда, у него только
признак «есть» или «нет».
Сообщение коммита-отката по умолчанию «revert: <ID> откат ...», флаг -m
задаёт своё, если в проекте белый список префиксов.
Общий флаг -C <dir>: откуда искать корень (директорию с docs/TASKS.md),
ставится и перед командой, и после неё.
Флаги подкоманд стоят где угодно относительно позиционных: и до ID, и после,
и между ними; лишний позиционный не выбрасывается молча, а отбивается ошибкой.
`

// globalDir вырезает -C до выбора команды, как в taskctl: справка обещает
// общий флаг, значит он обязан работать и перед подкомандой.
func globalDir(args []string) (string, []string, error) {
	dir := ""
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "-C" || a == "--C":
			if len(args) < 2 {
				return "", nil, fmt.Errorf("флагу -C нужно значение")
			}
			dir = args[1]
			args = args[2:]
		case strings.HasPrefix(a, "-C="), strings.HasPrefix(a, "--C="):
			dir = a[strings.Index(a, "=")+1:]
			args = args[1:]
		default:
			return dir, args, nil
		}
	}
	return dir, args, nil
}

// helpRequested ищет -h/--help среди аргументов до разбора, как в taskctl:
// «merge --help» без этого отбивался как merge без ID, а не показывал справку.
func helpRequested(args []string) bool {
	for _, a := range args {
		if a == "-h" || a == "-help" || a == "--help" {
			return true
		}
	}
	return false
}

func fail(err error) {
	logRun(1)
	fmt.Fprintln(os.Stderr, "ошибка:", err)
	os.Exit(1)
}

// needArgs проверяет число позиционных через общий frame.NeedArgs, а выход
// через os.Exit держит локальный fail. Разбор позиционных сам по себе
// (frame.ParseArgs) снимает позиционные из хвоста после fs.Parse, так что флаг
// стоит где угодно, а лишний позиционный отбивается здесь, а не молчит
// (DK-236).
func needArgs(pos []string, min, max int, usage string) {
	if err := frame.NeedArgs(pos, min, max, usage); err != nil {
		fail(err)
	}
}

func root(dir string) string {
	r, err := findRoot(dir)
	if err != nil {
		fail(err)
	}
	return r
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "__check-codex" {
		codexCheckWorker(os.Args[2])
		return
	}
	if versionRequested() {
		return
	}
	gdir, args, gerr := globalDir(os.Args[1:])
	if gerr != nil {
		fail(gerr)
	}
	if gdir == "" {
		gdir = "."
	}
	if len(args) < 1 {
		fmt.Fprint(os.Stderr, usageText)
		os.Exit(2)
	}
	if helpRequested(args) {
		fmt.Print(usageText)
		return
	}
	logStart, logCmd = gdir, args[0]
	touchWork(args)
	var msg string
	var err error
	switch args[0] {
	case "status":
		fs := flag.NewFlagSet("status", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "status")
		msg, err = cmdStatus(root(*dir))
	case "start":
		fs := flag.NewFlagSet("start", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		from := fs.String("from", "", "путь к проекту исходного чата")
		p := StartParams{}
		fs.StringVar(&p.Slug, "slug", "", "хвост имени ветки: <id>-<хвост>")
		fs.BoolVar(&p.Push, "push", false, "запушить коммит доски после перевода в In progress")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "start <ID> [--slug хвост] [--push]")
		p.ID = pos[0]
		project := root(*dir)
		if *from != "" {
			msg, err = startClone(project, *from, p)
			break
		}
		msg, err = cmdStart(project, p)
		if err == nil {
			var confirmation string
			confirmation, err = bindCodexStart(project, p.ID)
			if err != nil {
				fmt.Println(msg)
				fmt.Fprintln(os.Stderr, err)
				logRun(3)
				os.Exit(3)
			}
			msg += confirmation
		}
	case "handback":
		fs := flag.NewFlagSet("handback", flag.ExitOnError)
		dir := fs.String("C", gdir, "исходный проект")
		from := fs.String("from", "", "отдельная копия запуска")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "handback <ID> --from <клон>")
		msg, err = handback(root(*dir), *from, pos[0])
	case "code":
		fs := flag.NewFlagSet("code", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		p := CodeParams{}
		fs.BoolVar(&p.DryRun, "dry-run", false, "напечатать окружение и не запускать редактор")
		fs.BoolVar(&p.Probe, "probe", false, "сходить в endpoint второй подписки и назвать модель из ответа")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "code <ID> [--dry-run] [--probe]")
		p.ID = pos[0]
		msg, err = cmdCode(root(*dir), p)
	case "merge":
		fs := flag.NewFlagSet("merge", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		p := MergeParams{}
		fs.StringVar(&p.Test, "test", "", "команда тестов проекта (sh -c)")
		fs.StringVar(&p.Deploy, "deploy", "", "флаг совместимости. Команду выката задаёт ship --deploy")
		fs.BoolVar(&p.Train, "train", false, "слить в поезд: без выката, задача остаётся в In progress")
		fs.BoolVar(&p.Push, "push", false, "флаг совместимости. Публикацию выполняет shipctl push")
		wait := fs.Duration("lock-wait", lockWaitDefault, "сколько ждать занятый замок конвейера")
		noWait := fs.Bool("no-wait", false, "не ждать замок: мгновенный отказ, как до DK-1218")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "merge <ID> --test \"cmd\" [--deploy \"cmd\"] [--push] [--lock-wait 30m] [--no-wait]")
		p.ID = pos[0]
		p.LockWait, p.Say = *wait, sayNow
		if *noWait {
			p.LockWait = 0
		}
		msg, err = cmdMerge(root(*dir), p)
	case "queue":
		fs := flag.NewFlagSet("queue", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		p := QueueParams{Say: sayNow}
		asJSON := fs.Bool("json", false, "машинный исход очереди")
		fs.BoolVar(&p.Drain, "drain", false, "слить одну готовую ветку из головы очереди")
		fs.StringVar(&p.Hold, "hold", "", "снять строку с очереди: ID задачи")
		fs.StringVar(&p.Free, "free", "", "вернуть строку в очередь и обнулить повторы: ID задачи")
		fs.StringVar(&p.Reason, "reason", "", "причина снятия с очереди")
		fs.StringVar(&p.Test, "test", "", "команда тестов проекта (sh -c)")
		fs.BoolVar(&p.Push, "push", false, "флаг совместимости. Публикацию выполняет shipctl push")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "queue [--drain] [--hold ID --reason \"...\"] [--free ID]")
		if *asJSON {
			if !p.Drain || p.Hold != "" || p.Free != "" {
				fail(fmt.Errorf("--json требует queue --drain"))
			}
			msg, err = cmdQueueJSON(root(*dir), p)
		} else {
			msg, err = cmdQueue(root(*dir), p)
		}
	case "deploy":
		fs := flag.NewFlagSet("deploy", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "deploy <ID>")
		msg, err = cmdDeploy(root(*dir), pos[0])
	case "ship":
		fs := flag.NewFlagSet("ship", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		p := ShipParams{}
		fs.StringVar(&p.Deploy, "deploy", "", "команда отдельного выката поверх настройки .devkit/deploy.local")
		fs.BoolVar(&p.Push, "push", false, "публикация в origin перед установкой. Синхронизация тега и доски после подтверждения выпуска")
		fs.BoolVar(&p.Drain, "drain", false, "разлив для close и watch. Сбой опубликованного выпуска хранится по компоненту")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "ship [--deploy \"cmd\"] [--push] [--drain]")
		msg, err = cmdShip(root(*dir), p)
	case "control-run":
		fs := flag.NewFlagSet("control-run", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		asJSON := fs.Bool("json", false, "машинный вид: исход по строкам")
		pos := frame.ParseArgs(fs, args[1:])
		out, failed, cerr := cmdControlRun(root(*dir), pos, *asJSON)
		if cerr != nil {
			fail(cerr)
		}
		fmt.Println(out)
		if failed {
			logRun(1)
			os.Exit(1)
		}
		logRun(0)
		return
	case "check-run":
		fs := flag.NewFlagSet("check-run", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		asJSON := fs.Bool("json", false, "машинный вид: исход по строкам")
		pos := frame.ParseArgs(fs, args[1:])
		out, failed, cerr := cmdCheckRun(root(*dir), pos, *asJSON)
		if cerr != nil {
			fail(cerr)
		}
		fmt.Println(out)
		// Причина отказа уже напечатана в выбранном формате.
		if failed {
			logRun(1)
			os.Exit(1)
		}
		logRun(0)
		return
	case "smoke":
		fs := flag.NewFlagSet("smoke", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		p := SmokeParams{}
		fs.BoolVar(&p.Push, "push", false, "запушить коммит отметки")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "smoke <ID> [--push]")
		p.ID = pos[0]
		msg, err = cmdSmoke(root(*dir), p)
	case "revert":
		fs := flag.NewFlagSet("revert", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		p := RevertParams{}
		fs.StringVar(&p.Test, "test", "", "команда тестов после отката (sh -c)")
		fs.StringVar(&p.Msg, "m", "", "сообщение коммита-отката")
		fs.BoolVar(&p.Push, "push", false, "запушить откат и доску")
		fs.BoolVar(&p.Resume, "resume", false, "продолжить сохранённый проверенный откат")
		fs.BoolVar(&p.Renew, "renew", false, "открыть новый вопрос после отказа")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "revert <ID> [--test \"cmd\"] [-m \"...\"] [--push] | revert <ID> --resume [--renew]")
		p.ID = pos[0]
		msg, err = cmdRevert(root(*dir), p)
	case "foreign-fails":
		fs := flag.NewFlagSet("foreign-fails", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		since := fs.String("since", "", "срок, за который считать (24h, 30m, 7d, 2w)")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "foreign-fails --since срок")
		msg, err = cmdForeignFails(root(*dir), *since)
	case "push":
		fs := flag.NewFlagSet("push", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		p := PushParams{}
		fs.BoolVar(&p.CheckOnly, "check-only", false, "только проверить диапазон remote_sha local_sha, не пушить (для hooks/pre-push)")
		fs.StringVar(&p.HookRemote, "hook-remote", "", "адрес назначения из pre-push")
		fs.BoolVar(&p.Question, "question", false, "показать сохранённый вопрос о публикации")
		fs.BoolVar(&p.Renew, "renew", false, "заново запросить подтверждение отклонённого состава")
		fs.StringVar(&p.AnswerID, "answer", "", "записать ответ на вопрос с этим ID, без отправки")

		pos := frame.ParseArgs(fs, args[1:])
		if p.CheckOnly {
			needArgs(pos, 2, 3, "push --check-only <remote_sha> <local_sha> [ref]")
			p.RemoteSHA, p.LocalSHA = pos[0], pos[1]
			if len(pos) == 3 {
				p.PushedRef = pos[2]
			}
			// Проверка диапазона стоит и в репозитории без доски: ворот следа
			// ревью там единственный, и отказ поиска доски запирал бы пуш
			// вместо разбора.
			checked, cerr := checkRoot(*dir)
			if cerr != nil {
				fail(cerr)
			}
			msg, err = cmdPush(checked, p)
		} else {
			if p.AnswerID != "" {
				needArgs(pos, 1, 1, "push --answer <ID запроса> yes|no")
				p.Answer = pos[0]
			} else {
				needArgs(pos, 0, 0, "push [--question|--renew]")
			}
			msg, err = cmdPush(root(*dir), p)
		}
	case "help":
		fmt.Print(usageText)
		return
	default:
		fmt.Fprintf(os.Stderr, "неизвестная команда %q\n\n%s", args[0], usageText)
		logRun(2)
		os.Exit(2)
	}
	if err != nil {
		fail(err)
	}
	logRun(0)
	fmt.Println(msg)
}
