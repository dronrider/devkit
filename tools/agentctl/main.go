package main

import (
	"errors"
	"flag"
	"fmt"
	"github.com/dronrider/devkit/internal/plannext"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/frame"
	"github.com/dronrider/devkit/internal/stage"
)

const usageText = `agentctl: выбор исполнителя под задачу по метаданным доски (RULES.board.md)

  pick <ID>               вердикт, каким исполнителем закрывать задачу: три
       [--role exec|      машинные строки model (модель активного харнеса),
        review]           effort: low|medium|high|xhigh|max и tier:
       [--goal <файл>]    mini|base|pro|max, четвёртая строка задачи и причина;
                          этап работы вердикт не отмечает, его кладёт хук
                          спавна субагента по определению агента (DK-911),
                          --role review отдаёт вердикт для агента-ревьювера
                          (уровень ниже исполнителя, пол base), --goal режет
                          вердикт потолком уровня из раздела «Бюджет» файла цели
  attest <ID> [--required] запустить доверенного наблюдателя и проверить подписи STYLE-001
                          --required берёт только цели с ограничением анализатора
                          --object ограничивает такой запуск выбранной целью
  check <ID>              кем прогонять сценарий проверки: те же машинные
                          строки model, effort, tier и via, что у pick, и
                          причина хвостом. Уровень идёт вердиктом роли ревью,
                          а модель разворачивает лестница подписки: совпадение
                          с моделью разработки выбор не режет, сценарий
                          прогоняет отдельная сессия, и ворота taskctl close
                          сверяют сессии. Модели у разрешённых автоматике
                          подписок нет, значит команда
                          отказывает и называет причину
  run <ID>                делегирование задачи: печатается тот же вердикт, что
      [--role exec|       у pick, а дальше режим [delegate] харнеса назначения
       review]            ступени решает, кто исполняет. native это инструкция
      [--goal <файл>]     диспетчеру спавнить субагента (выход 0), cli это
      [--workdir <dir>]   подпроцесс в рабочей директории с кодом выхода
                          наружу, none и уехавшая ступень с native это отказ
                          «делегировать нечем» выходом 3. Подпроцессу ставятся
                          DEVKIT_HARNESS харнеса назначения и ограничитель
                          вложенности DEVKIT_RUN_DEPTH=1; --workdir это дерево
                          задачи (по умолчанию корень проекта)
  stage <ID> [<вид>]      этап работы над задачей: без вида печатает живой этап
        [--note <текст>]  и накопленный пакет, с видом отмечает начало нового.
        [--by <модель>]   Руками ставится проверка и три ожидания («ждёт
        [--done]          человека», «ждёт события», «ждёт очереди»). Этапы
                          работы ставят инструменты: постановку, разработку,
                          вычитку, ревью и доработку хук спавна субагента,
                          слияние и выкат shipctl, и команда их отбивает.
                          Проверка это прогон сценария отдельной сессией, --by
                          называет прогнавшую модель, а taskctl close сверяет
                          сессию прогона с сессиями круга разработки. --done
                          не открывает
                          этап, а закрывает живой этап этого вида: так конец
                          ожидания называет оболочка конвейера, увидев приход
                          события или срок, и запись перестаёт висеть поверх
                          идущей работы. --note при --done дописывается хвостом
                          записи, а незакрытого этапа такого вида в записи нет,
                          значит закрывать нечего, и команда говорит это без
                          отказа
  spend --goal <файл>     гейт бюджета цели: первая строка машинная (gate: ok
       [--record|--peek]  либо gate: over), вторая называет потраченное по
                          каждому бакету против потолка из раздела «Бюджет»
                          файла цели. Расход считается суммой пошаговых дельт
                          между снимками квоты из раздела «Журнал» и текущим
                          снимком; --record дописывает текущий снимок в «Журнал».
                          --peek проверяет без регистрации носителя и не
                          сочетается с --record
  fit --goal <файл>       сверка бюджета цели с остатком бакетов до сброса на
                          постановке: первая строка машинная (fit: ok, tight
                          либо unknown), вторая называет бюджет, остаток и дату
                          сброса по каждому бакету раздела «Бюджет». Бюджет,
                          съедающий не меньше четырёх пятых остатка, даёт
                          tight; отказом это не становится, числа правит человек
  lap --goal <файл>       строка витка в «Журнал» файла цели: начало берётся из
      --note <текст>      последнего снимка квоты (его кладёт гейт первым шагом
      --marker <маркер>   витка), конец это момент вызова, --start ставит начало
      [--start <время>]   руками. Маркер стопа (done, over, wait-human, stuck)
                          добавляет к строке время цикла и число витков
  tally --goal <файл>     сводка итога: куда ушло время задач цели. Состав
                          берётся из раздела «Задачи цели», времена из «Хода
                          работы» файлов задач, разбивка идёт по видам этапов
  quota [refresh]         снимок остатка лимитов: без аргумента печатает
       [--harness <имя>]  разобранный ~/.devkit/quota/<харнес>.local активного
       [--if-stale]       харнеса (бакеты, возраст, pace,
                          статус), refresh снимает остаток тем способом, что
                          объявил профиль (панель /usage в одноразовой
                          tmux-сессии либо съёмщик из kit/harness/snap), и
                          переписывает файл; --if-stale снимает только протухший
                          снимок, на этом режиме стоит хук старта сессии
                          (hooks/README.md); --harness читает и снимает чужую
                          подписку, не поднимая её сессию; refresh --all
                          обходит все включённые харнесы с объявленной квотой,
                          на этом режиме стоит периодический съём (тик
                          сторожка цикла цели и демон дашборда); --json печатает
                          машинный вердикт по готовому снимку без съёма:
                          свежесть, полнота, возможность запуска
  harness [--harness      окно в резолв харнеса: активный инструмент и чем он
           <имя>]         определён, включённый список после слияния слоёв,
          [--json]        маппинг уровней, режим делегирования, снимок квоты;
                          --harness перебивает детект, как и DEVKIT_HARNESS.
                          --json печатает машинную раскладку подписок для чужой
                          программы: имя, признаки включён и по умолчанию, чем
                          поднимается клиент, имена пар окружения; значений
                          окружения в ответе нет никогда
  exec --harness <имя>    запуск команды на выбранной подписке: кладёт пары
       -- <команда>       окружения харнеса из машинного слоя и DEVKIT_HARNESS,
                          дальше поднимает команду и отдаёт наружу её код
                          выхода. Вердикта, уровней и ролей не считает, поэтому
                          годится и там, где вердикта нет (сессия конвейера,
                          груминг черновика). Ограничитель вложенности не
                          ставится: поднятая сессия делегировать вправе
  plan set <пункт>...     план работ сессии файлом ~/.devkit/plans: set кладёт
  plan step [<пункт>]     план целиком (пункт с переносами строк это список),
  plan done [<пункт>]     step начинает пункт и сохраняет незавершённый этап
  plan show               шаблона, done закрывает пункт, show печатает план
      [--sid <ID>]        живой сессии вместе с планами её субагентов. Пункт
      [--label <метка>]   называется номером с единицы или куском текста. Адрес
      [--force]           файла считает сама команда: DEVKIT_CHAT_SESSION_ID,
                          затем CLAUDE_CODE_SESSION_ID и DEVKIT_TMUX,
                          метка из --label либо DEVKIT_PLAN_LABEL кладёт план
                          файлом <ID>-sub-<метка>.json. Субагент зовёт план с
                          меткой и хвостом роли, иначе пачка пишет план поверх
                          соседского. set поверх плана, с которым новый набор
                          не совпал ни одним пунктом, отказывает: это чужой
                          заход, выходы --label со своим хвостом либо --force.
                          Порядок ведения в скилле work-plan, читает план
                          дашборд
  plan templates          набор шаблонов плана двумя слоями: встроенный
      [--dump <имя>]      kit/plans и проектный .devkit/plans, где одноимённый
  plan show               файл проекта замещает встроенный целиком. templates
      [--template <имя>]  печатает набор списком, --dump отдаёт файл как есть
                          для копии в проект, show --template печатает этапы
                          шаблона по порядку: кто ведёт, какой след остаётся,
                          какие ворота его спрашивают
  continuation <ID> --json   обработать событие привязанного запуска из stdin
  plan next <ID> [--json]  прочитать доступный переход и причину ожидания
  plan dispatch <ID> <этап>  выдать в Codex поручение на вычитку или ревью
  plan report <ID> <этап> --outcome passed|failed --note <итог>
                          передать ответ из назначенного чата исполнителя
  plan collect <ID> <этап>  сверить завершение с журналом Codex
  plan cancel <ID> <этап>   отменить прерванное поручение
  plan record <ID> <этап> --progress <отпечаток> --outcome started|passed|failed
              --note <результат>  записать явный результат работы
  plan test <ID> <этап> -- <команда теста>  сохранить итог тестов на версии
  plan show <ID> [--json] сохранённый план задачи, включая ключи этапов, источник
                          и историю поправок. Работает из обоих деревьев.
  codex bind <ID> [--json]  связать сохранённый план с исходным ходом
  codex status <ID>         сверить чат, проект и запуск
  codex resume <ID>         явно возобновить после сверки результата
  chat-wait arm <срок>    проверка в текущем обычном чате Codex
       [<билет>] [--command <ID процесса>]
  chat-wait signal <билет>  досрочная проверка для выдавшего билет чата
  chat-wait clear         снять проверку текущего чата
  wait <ID> <условие>     отметка машинного ожидания для оболочки конвейера:
       [--until <срок>]   ход кончается штатно, а проход с такой отметкой
       [--note <текст>]   заказа не получает и в воронку с потолком проходов не
       [--check]          идёт. Условия: срок (ждём только время), есть <путь>,
                          нет <путь>, чисто <путь> (в дереве нет
                          незакоммиченного), слита <ID> (работа задачи в main),
                          закрыта <ID> (строка в архиве), процесс <pid> (конец
                          процесса), час <02:00 | 2026-09-12 02:00> (срок это
                          сам час, --until не нужен). Срок вида 90s, 10m, 1h,
                          потолок из [head] wait_cap профиля харнеса, по
                          умолчанию два часа: ожидание длиннее паркует строку
                          доски, а не оболочку. Событие, которое уже пришло,
                          даёт отказ. Отметка ложится файлом на задачу в
                          ~/.devkit/waits, оболочка вернётся к работе по событию
                          либо по сроку. --check отметки не кладёт и проверяет
                          условие сейчас: выход 0 пришло, 1 нет, 2 ошибка
  budget                  потолок пачки для taskctl batch --limit: первая
                          строка машинная (batch: N), вторая называет бакет,
                          темп и причину потолка. Потолок не выводится своим
                          рассуждением про проценты, а спрашивается у
                          корректора на модели opus (том же, что тратит
                          вердикт pick); нет снимка или он протух, значит
                          потолок 3 по умолчанию, а строка зовёт agentctl
                          quota refresh
  rotate                  порог ротации: первая строка машинная (rotate: N),
       [--mark]           вторая называет источник числа. --mark дописывает
       [--old <ID>]       строку журнала сессий о ротации: прежний и новый
       [--new <ID>]       адрес, порог. Строка бронируется один раз общей
       [--dispatcher]     механикой (стык с DK-662). --dispatcher берёт порог
       [--self]           диспетчера (ключ dispatcher_rotate_tokens, умолчание
       [--session <ID>]   150k) вместо исполнительского. --self или --session
                          мерят контекст сессии токенами и печатают две
                          строки: context и verdict over|under, вердикт читает
                          оболочка при решении о ротации; --self берёт адрес
                          из CLAUDE_CODE_SESSION_ID. Счётчик стенда
                          DEVKIT_CONTEXT_TOKENS перебивает чтение транскрипта.
                          Исполнительский порог берётся из ключа
                          exec_rotate_tokens машинного конфига
                          ~/.devkit/harness.local, без ключа из умолчания
                          agentctl; то же число уезжает полем
                          exec_rotate_tokens в agentctl harness --json

Калибр исполнителя считается уровнями лестницы mini -> base -> pro -> max, а в
конкретную модель уровень разворачивается последним шагом, маппингом активного
харнеса. Харнес не определён или не настроен, значит в строке model прочерк, а
причина зовёт файл ~/.devkit/harness.local; уровень и effort при этом полноценны.

Вердикт pick корректируется остатком лимитов по снимку: дефицит бакета сдвигает
уровень на ступень вниз, профицит свежего снимка на ступень вверх. Нет снимка или
он протух, значит сдвига нет, и pick говорит об этом строкой причины: отсутствие
данных не ошибка, но и не молчание.

Свою модель сессия сменить не может, этот рычаг у пользователя, поэтому
вердикт применяется делегированием: сессия-диспетчер спавнит субагента с
моделью из вердикта, а effort приходит из определения агента (devkit/kit/agents,
exec-* для исполнения и review-* для ревью). Само делегирование гоняет команда
run: инструмент со своим спавном получает инструкцию, чужой поднимается
подпроцессом. Правила маппинга (тип, цена,
неопределённость из разбивки ранга) описаны в tools/agentctl/README.md.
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

func main() {
	if versionRequested() {
		return
	}
	// Порог свежести снимка настраивается машинным файлом, и подтягивается он
	// до разбора команды: порог держат и съём, и корректор вердикта, а кривое
	// значение валит команду с причиной, не съезжая молча на умолчание.
	if err := loadSnapshotMaxAge(); err != nil {
		fail(err)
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
	var signingSocket string
	if args[0] == "attest" {
		signingSocket = os.Getenv("SSH_AUTH_SOCK")
		if err := os.Unsetenv("SSH_AUTH_SOCK"); err != nil {
			fail(err)
		}
	}
	logStart, logCmd = gdir, args[0]
	touchWork(args)
	var msg string
	var err error
	switch args[0] {
	case "delegate-check":
		needArgs(args[1:], 2, 2, "delegate-check <ID> <роль>")
		err = checkDelegateWrites(gdir, args[1], args[2])
	case "pick":
		fs := flag.NewFlagSet("pick", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		role := fs.String("role", roleExec, "роль субагента: exec или review")
		goal := fs.String("goal", "", "файл цели, из него берётся потолок уровня")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "pick <ID> [--role exec|review] [--goal <файл>]")
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		msg, err = cmdPick(root, pos[0], *role, *goal)
	case "check", "attest":
		fs := flag.NewFlagSet(args[0], flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var required bool
		var objects []string
		if args[0] == "attest" {
			fs.BoolVar(&required, "required", false, "взять только цели с ограничением анализатора")
			fs.Func("object", "точный ключ цели, можно повторять с --required", func(object string) error {
				if strings.TrimSpace(object) == "" {
					return errors.New("нужен ключ цели")
				}
				objects = append(objects, object)
				return nil
			})
		}
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, args[0]+" <ID>")
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		if args[0] == "attest" {
			if len(objects) != 0 && !required {
				fail(errors.New("--object требует --required"))
			}
			msg, err = cmdAttest(root, pos[0], signingSocket, required, objects)
		} else {
			msg, err = cmdCheck(root, pos[0])
		}
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		role := fs.String("role", roleExec, "роль исполнителя: exec или review")
		goal := fs.String("goal", "", "файл цели, из него берётся потолок уровня")
		workdir := fs.String("workdir", "", "рабочая директория задачи, по умолчанию корень проекта")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "run <ID> [--role exec|review] [--goal <файл>] [--workdir <dir>]")
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		// Вывод подпроцесса идёт наружу по ходу дела, а не собирается в строку:
		// делегированная сессия живёт минутами, и молчащий терминал до её конца
		// неотличим от повисшего.
		code, rerr := cmdRun(root, pos[0], *role, *goal, *workdir, os.Stdout, os.Stderr)
		if rerr != nil {
			fail(rerr)
		}
		logRun(code)
		os.Exit(code)
	case "stage":
		fs := flag.NewFlagSet("stage", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		note := fs.String("note", "", "текст записи, он уедет в «Ход работы» файла задачи")
		by := fs.String("by", "", "кто прогнал сценарий: имя модели")
		done := fs.Bool("done", false, "не открыть этап, а закрыть живой этап этого вида")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 2, "stage <ID> [<вид>] [--note <текст>] [--by <модель>] [--done]")
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		kind := ""
		if len(pos) == 2 {
			kind = pos[1]
		}
		if *done {
			if *by != "" {
				fail(fmt.Errorf("--by называет прогонявшего сценарий у начала проверки, с --done он не едет"))
			}
			msg, err = cmdStageDone(root, pos[0], kind, *note, timeNow())
			break
		}
		msg, err = cmdStage(root, pos[0], kind, *note, *by, timeNow())
	case "spend":
		fs := flag.NewFlagSet("spend", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		goal := fs.String("goal", "", "файл цели с разделами «Бюджет» и «Журнал»")
		record := fs.Bool("record", false, "дописать текущий снимок квоты в «Журнал» файла цели")
		peek := fs.Bool("peek", false, "проверить бюджет без регистрации носителя цели")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 0, 0, "spend --goal <файл цели> [--record]")
		if *goal == "" {
			fail(fmt.Errorf("жду: spend --goal <файл цели>"))
		}
		if *peek && *record {
			fail(fmt.Errorf("--peek и --record вместе не работают: опрос не пишет состояние цели"))
		}
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		// Гейт стоит в начале каждого витка, и он же отмечает цель в реестре
		// сторожка: отметка идёт до счёта, потому что вставший цикл надо
		// заметить и тогда, когда сам гейт кончился ошибкой.
		if !*peek {
			watchRegister(root, *goal, timeNow())
		}
		msg, err = cmdSpend(root, *goal, *record, timeNow())
	case "fit":
		fs := flag.NewFlagSet("fit", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		goal := fs.String("goal", "", "файл цели с разделом «Бюджет»")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 0, 0, "fit --goal <файл цели>")
		if *goal == "" {
			fail(fmt.Errorf("жду: fit --goal <файл цели>"))
		}
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		// Сверка идёт на постановке, до запуска цикла, поэтому в реестре
		// сторожка цель она не отмечает: заведённая цель не работает.
		msg, err = cmdFit(root, *goal, timeNow())
	case "lap":
		fs := flag.NewFlagSet("lap", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		goal := fs.String("goal", "", "файл цели с разделом «Журнал»")
		note := fs.String("note", "", "что виток сделал")
		marker := fs.String("marker", "", "маркер выхода витка")
		from := fs.String("start", "", "начало витка, 2006-01-02 15:04; по умолчанию момент последнего снимка квоты")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 0, 0, "lap --goal <файл цели> --note <текст> --marker <маркер> [--start <время>]")
		if *goal == "" || *note == "" || *marker == "" {
			fail(fmt.Errorf("жду: lap --goal <файл цели> --note <текст> --marker <маркер>"))
		}
		var start time.Time
		if *from != "" {
			start, err = time.ParseInLocation(stage.LineStamp, *from, time.Local)
			if err != nil {
				fail(fmt.Errorf("начало витка %q не разобрано, жду «2006-01-02 15:04»", *from))
			}
		}
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		msg, err = cmdLap(root, *goal, *note, *marker, start, timeNow())
		if err == nil {
			// Стоп-маркер уезжает в запись реестра: держатель хода в чате
			// отпускает сессию только по нему (DK-971).
			watchMarker(root, *goal, *marker)
		}
	case "tally":
		fs := flag.NewFlagSet("tally", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		goal := fs.String("goal", "", "файл цели с разделом «Задачи цели»")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 0, 0, "tally --goal <файл цели>")
		if *goal == "" {
			fail(fmt.Errorf("жду: tally --goal <файл цели>"))
		}
		root, rerr := findRoot(*dir)
		if rerr != nil {
			fail(rerr)
		}
		msg, err = cmdTally(root, *goal)
	case "quota":
		// Корень с доской команде не нужен: снимок лежит на уровне машины, а не
		// проекта. Профиль харнеса при этом нужен: он говорит, чем снимать,
		// какие бакеты бывают и в какой файл директории они ложатся. Флаг
		// --harness читает и снимает чужую подписку из любой сессии: вторая
		// подписка активной бывает только внутри собственного подпроцесса, и
		// без флага её остаток снаружи недосягаем.
		fs := flag.NewFlagSet("quota", flag.ExitOnError)
		name := fs.String("harness", "", "имя харнеса, чей остаток читает команда, перебивает детект")
		ifStale := fs.Bool("if-stale", false, "снимать, только если снимок протух")
		all := fs.Bool("all", false, "снять остаток всех включённых харнесов с объявленной квотой")
		asJSON := fs.Bool("json", false, "машинный вердикт по готовому снимку JSON-ом, только чтение")
		pos := frame.ParseArgs(fs, args[1:])
		if *asJSON {
			logCmd = ""
		}
		if len(pos) > 1 || (len(pos) == 1 && pos[0] != "refresh") {
			fail(fmt.Errorf("жду: quota [refresh] [--harness <имя>] [--if-stale] [--all] [--json]"))
		}
		if *asJSON && (len(pos) > 0 || *all || *ifStale) {
			fail(fmt.Errorf("флаг --json только читает готовый снимок: с refresh, --all и --if-stale он не работает"))
		}
		if *all {
			if *name != "" {
				fail(fmt.Errorf("флаги --all и --harness вместе не работают: --all и так обходит все включённые харнесы"))
			}
			if len(pos) == 0 {
				fail(fmt.Errorf("флаг --all идёт вместе с refresh: quota refresh --all"))
			}
			specs, serr := quotaSpecsAll(gdir)
			if serr != nil {
				fail(serr)
			}
			msg, err = cmdQuotaRefreshAll(specs, timeNow(), *ifStale)
			break
		}
		q, qerr := quotaSpecFor(gdir, *name)
		if qerr != nil {
			fail(qerr)
		}
		if len(pos) == 0 {
			if *ifStale {
				fail(fmt.Errorf("флаг --if-stale идёт вместе с refresh: quota refresh --if-stale"))
			}
			if *asJSON {
				msg, err = cmdQuotaJSON(q, timeNow())
				break
			}
			msg, err = cmdQuota(q, timeNow())
			break
		}
		msg, _, err = cmdQuotaRefresh(q, timeNow(), *ifStale)
	case "harness":
		fs := flag.NewFlagSet("harness", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		name := fs.String("harness", "", "имя харнеса, перебивает детект")
		asJSON := fs.Bool("json", false, "машинная раскладка подписок JSON-ом")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "harness [--harness <имя>] [--json]")
		if *asJSON {
			logCmd = ""
			// Пара флагов бессмысленна вместе: машинный вид не резолвит активный
			// харнес вовсе, и перебивать в нём нечего.
			if *name != "" {
				fail(fmt.Errorf("флаги --json и --harness вместе не работают: --json отдаёт раскладку машины целиком, а --harness перебивает детект активного"))
			}
			msg, err = cmdHarnessJSON(*dir)
			break
		}
		msg, err = cmdHarness(*dir, *name)
	case "exec":
		fs := flag.NewFlagSet("exec", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		name := fs.String("harness", "", "имя харнеса, чьё окружение получает команда")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, -1, "exec --harness <имя> -- <команда>")
		// Вывод команды идёт наружу по ходу дела, а не собирается в строку: под
		// exec живут сессии агентов, и молчащий терминал до их конца неотличим от
		// повисшего.
		code, rerr := cmdExec(*dir, *name, pos, os.Stdout, os.Stderr)
		if rerr != nil {
			fail(rerr)
		}
		logRun(code)
		os.Exit(code)
	case "codex":
		msg, err = cmdCodex(gdir, args[1:], os.Stdin)
	case "continuation":
		fs := flag.NewFlagSet("continuation", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		asJSON := fs.Bool("json", false, "обмен JSON v1")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "continuation <ID> --json")
		if !*asJSON {
			fail(fmt.Errorf("нужен флаг --json"))
		}
		msg, err = cmdContinuation(*dir, pos[0], os.Stdin)
	case "plan":
		// Просмотр плана задачи ищет доску от стартовой директории. План
		// сессии хранится в домашнем каталоге процесса. Сессия без задачи
		// может вести план за пределами проекта.
		fs := flag.NewFlagSet("plan", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория, от неё ищется набор шаблонов")
		sid := fs.String("sid", "", "ID сессии, перебивает окружение")
		label := fs.String("label", "", "метка субагента в имени файла плана")
		force := fs.Bool("force", false, "положить план поверх лежащего, даже когда наборы не пересеклись ни одним пунктом")
		tpl := fs.String("template", "", "печатать не план сессии, а этапы шаблона по имени")
		dump := fs.String("dump", "", "печатать файл шаблона как есть, для копии в .devkit/plans")
		asJSON := fs.Bool("json", false, "вывести план или решение как JSON")
		progress := fs.String("progress", "", "отпечаток решения для записи результата")
		outcome := fs.String("outcome", "", "started, passed или failed")
		note := fs.String("note", "", "конкретный результат этапа")
		planArgs, command := splitPlanCommand(args[1:])
		pos := frame.ParseArgs(fs, planArgs)
		if len(pos) > 0 && pos[0] != "test" {
			pos = append(pos, command...)
		}
		needArgs(pos, 1, -1, "plan set|step|done|show|templates [<пункт>...] [--sid <ID>] [--label <метка>] [--force] [--template <имя>] [--dump <имя>]")
		switch pos[0] {
		case "next":
			logCmd = ""
			needArgs(pos, 2, 2, "plan next <ID> [--json]")
			if *tpl != "" || *sid != "" || *label != "" || *dump != "" || *force ||
				*progress != "" || *outcome != "" || *note != "" {
				fail(fmt.Errorf("plan next принимает только --json и -C"))
			}
			msg, err = planNext(*dir, pos[1], *asJSON)
		case "dispatch", "report", "collect", "cancel":
			if *asJSON || *tpl != "" || *sid != "" || *label != "" || *dump != "" || *force || *progress != "" ||
				pos[0] != "report" && (*outcome != "" || *note != "") {
				fail(fmt.Errorf("ключи --outcome и --note принимает только plan report, для остальных поручений разрешён только -C"))
			}
			needArgs(pos, 3, 3, "plan dispatch|report|collect|cancel <ID> <этап>")
			root, findErr := findRoot(*dir)
			if findErr != nil {
				fail(findErr)
			}
			msg, err = plannext.CodexWork(root, pos[1], pos[2], pos[0], *outcome, *note)
		case "record":
			needArgs(pos, 3, 3, "plan record <ID> <этап> --progress <отпечаток> --outcome <исход> --note <результат>")
			msg, err = planRecord(*dir, pos[1], plannext.Result{StepKey: pos[2], Progress: *progress, Outcome: *outcome, Note: *note})
		case "test":
			needArgs(pos, 3, 3, "plan test <ID> <этап> -- <команда теста>")
			msg, err = planTest(*dir, pos[1], pos[2], command, os.Stdout, os.Stderr)
		}
		if slices.Contains([]string{"next", "record", "test", "dispatch", "report", "collect", "cancel"}, pos[0]) {
			break
		}
		if *progress != "" || *outcome != "" || *note != "" {
			fail(fmt.Errorf("--progress, --outcome и --note относятся к plan record"))
		}
		if pos[0] == "show" && len(pos) > 1 {
			needArgs(pos, 2, 2, "plan show <ID> [--json]")
			if *tpl != "" || *sid != "" || *label != "" || *dump != "" || *force {
				fail(fmt.Errorf("plan show <ID> принимает только --json и -C"))
			}
			msg, err = planTaskShow(*dir, pos[1], *asJSON)
			break
		}
		if *asJSON {
			fail(fmt.Errorf("--json используется с plan show <ID> или plan next <ID>"))
		}
		if pos[0] == "templates" {
			msg, err = cmdPlanTemplates(*dir, *dump)
			break
		}
		if pos[0] == "show" && *tpl != "" {
			msg, err = planTemplateShow(*dir, *tpl)
			break
		}
		home, herr := os.UserHomeDir()
		if herr != nil {
			fail(fmt.Errorf("не видно дома пользователя, плану некуда лечь: %v", herr))
		}
		msg, err = planRun(home, pos[0], pos[1:], *sid, *label, *force, *dir, *tpl, os.Getenv)
	case "chat-wait":
		msg, err = chatWaitRun(args[1:], os.Getenv, time.Now())
	case "wait":
		fs := flag.NewFlagSet("wait", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		until := fs.String("until", "", "срок ожидания: 90s, 10m, 1h")
		note := fs.String("note", "", "чего ждём словами, эти слова видит человек в чате и в журнале")
		check := fs.Bool("check", false, "не класть отметку, а проверить условие сейчас: выход 0 пришло, 1 нет, 2 проверить нечем")
		pos := frame.ParseArgs(fs, args[1:])
		usage := "wait <ID> <условие> [<цель>] [--until <срок>] [--note <текст>] [--check]"
		needArgs(pos, 2, 4, usage)
		// Четвёртое слово бывает только у часа: дату и время человек пишет
		// через пробел и без кавычек.
		if len(pos) == 4 && pos[1] != waitHour {
			fail(fmt.Errorf("лишний аргумент %q: %s", pos[3], usage))
		}
		target := strings.Join(pos[2:], " ")
		root, rerr := findRoot(*dir)
		if *check {
			logCmd = ""
			if rerr != nil {
				logRun(2)
				fmt.Fprintln(os.Stderr, "ошибка:", rerr)
				os.Exit(2)
			}
			said, came, cerr := cmdWaitCheck(root, pos[0], pos[1], target, timeNow())
			if cerr != nil {
				logRun(2)
				fmt.Fprintln(os.Stderr, "ошибка:", cerr)
				os.Exit(2)
			}
			code := 1
			if came {
				code = 0
			}
			logRun(code)
			fmt.Println(said)
			os.Exit(code)
		}
		if rerr != nil {
			fail(rerr)
		}
		msg, err = cmdWait(root, pos[0], pos[1], target, *until, *note, os.Getenv, timeNow())
	case "budget":
		needArgs(args[1:], 0, 0, "budget")
		msg, err = cmdBudget(gdir, timeNow())
	case "rotate":
		fs := flag.NewFlagSet("rotate", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		mark := fs.Bool("mark", false, "дописать строку журнала о ротации")
		oldSess := fs.String("old", "", "прежний адрес сессии для отметки")
		newSess := fs.String("new", "", "новый адрес сессии для отметки")
		dispatch := fs.Bool("dispatcher", false, "порог ротации диспетчера вместо исполнительского")
		self := fs.Bool("self", false, "мерить контекст этой сессии")
		sess := fs.String("session", "", "мерить контекст названной сессии")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "rotate")
		measure := ""
		switch {
		case *self && *sess != "":
			fail(fmt.Errorf("--self и --session не складываются: адрес своей сессии кладёт клиент, второй источник незачем"))
		case *self:
			measure = "self"
		case *sess != "":
			measure = *sess
		}
		msg, err = cmdRotate(*dir, rotateOpts{oldSess: *oldSess, newSess: *newSess,
			mark: *mark, dispatch: *dispatch, measure: measure})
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
