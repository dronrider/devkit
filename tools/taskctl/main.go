package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/frame"
	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskhead"
)

const usageText = `taskctl: механика канбан-доски docs/TASKS.md

Смотреть доску:
  list [backlog|in-progress|check|blocked] [--debt]
                                              доска по секциям без прозы; без
                                              аргумента Backlog обрезан до 10 строк.
                                              Под строкой Check пометка «держит
                                              очередь или нет, сценарий агентский
                                              или пользовательский», под любой
                                              строкой возраст («строка не
                                              двигалась N дней»), когда его видно
                                              посчитать; нет данных, нет и строки
  show <ID>                                   строка задачи, секция, те же пометки,
                                              файл задачи (закрытые ищутся в архиве)
  progress <ID> [--json]                      рубеж задачи числом F (0.00 строка
                                              заведена, 0.35 первый коммит кода,
                                              0.56 код и тесты готовы, 0.89 слито
                                              и выкачено, 1.00 приёмка пройдена)
                                              с признаком, по которому получен;
                                              считается по меткам доски, git и
                                              файла задачи, смену статуса переживает
  elapsed <ID>                                минуты с открытия этапа исполнителя
                                              записи задачи против планового лимита
                                              жизненного цикла (по умолчанию 120 минут,
                                              DEVKIT_EXEC_CEILING_MINUTES для
                                              стендов), «в пределах» или «пройден:
                                              сдавай хвост»; без открытого этапа не
                                              падает, говорит об этом честно
  spend <ID>                                  токены по этапам задачи из транскриптов
  spend --from ... --to ...                   харнеса claude: ходы, вывод, свежий вход
                                              и чтение кэша на этап, вложенная работа
                                              под тем этапом, который её поднял;
                                              этап без номера работы и работа без
                                              транскрипта печатаются строкой «нет
                                              данных» с причиной; со сроками это свод
                                              по всем задачам с медианой и хвостом
  id                                          следующий свободный ID
  draft list [--json]                         накопитель черновиков: ID,
                                              заголовок, возраст, метка уровня
                                              разбора, пометка «отложен»; список
                                              идёт от высокого уровня к низкому,
                                              немаркированные и отложенные
                                              стоят в конце
  batch [--limit N]                           кандидаты в поезд выката и причина
                                              отказа по каждой остальной строке
  slot [--limit N] [--resource slot|quota]    планировщик слота: порядок
                                              кандидатов внутри полосы P со
                                              слагаемыми R, C, F, V и причиной
                                              отказа по каждому отсеянному
                                              воротами; лимит приходит из
                                              agentctl budget, как у batch
  kinds                                       сводка по видам приёмки: счёт,
                                              ошибки назначения, пересмотры
  pilot --since 2026-09-01 [--runs DIR]       счётчики пилота полосы base:
                                              доля возвратов с ревью, заходы до
                                              слияния, краснота Check, откаты
                                              выката по окну задач от даты
                                              старта и вердикт отката против
                                              истории до старта; читает файлы
                                              задач, записи runs и историю
                                              коммитов доски, --runs подменяет
                                              каталог записей для стендов
  stops [--since 2026-09-01] [--runs DIR]     счёт остановок конвейера по
                                              четырём разрядам парковки
                                              (вопрос, окружение, автор, спор):
                                              число, доля и медиана простоя в
                                              часах у каждого; читает раздел
                                              «Ход работы» файлов задач и живые
                                              записи runs для ещё не закрытых
                                              остановок, --runs для стендов
  closable                                    кого из Check вправе закрыть
                                              автоматика: вид приёмки agent,
                                              отметка smoke на последний выкат,
                                              непустой раздел «Проверка».
                                              Готовые идут голыми ID по строке,
                                              остальные под строкой «отказано:»
                                              с причиной

Менять доску:
  draft [--prio high|mid|low] ["текст"]       записать сырую идею мимо доски:
                                              файл docs/tasks/drafts/<ID>.md,
                                              ID берётся сам, без текста читается
                                              stdin; первая строка идёт
                                              заголовком, её потолок 72 символа
                                              (форма в TASKFORM.md); уровень
                                              разбора необязателен, его можно
                                              изменить через draft prio;
                                              оформляет черновик потом add --id
                                              <ID> (файл переезжает в docs/tasks
                                              сам)
  draft types [--json | --dump <тип>]           список типов или файл определения
  draft meta <ID> [--type <тип>] [--source <источник>] [--lock locked|unlocked]
                                              изменить поля записи
  draft list --history [--json]               показать историю разбора
  draft defer <ID> "причина" [--until 2026-11-05]
                                              отложить разобранный черновик:
                                              раздел «Грумминг» в его файле,
                                              --until называет день возврата
                                              в очередь разбора
  draft defer <ID> --clear                    снять пометку об отложенном
  draft prio <ID> high|mid|low                пересмотреть уровень разбора
                                              записанного черновика: строка в
                                              шапке файла, сортировка накопителя
                                              от высокого к низкому
  draft prio <ID> --clear                     снять метку уровня разбора
  draft attach <ID> <TASK-ID>                 приписать черновик к стоящей
                                              строке: текст разделом в файл
                                              задачи, черновик удаляется
  draft drop <ID> --reason "..."              удалить протухший черновик,
                                              причина уезжает в коммит
  draft ask <ID> [--question "..."] [--session SID]
                                              внутренний писатель признака, не
                                              команда агента: кладёт вопрос
                                              файлом признака без срока и
                                              паркует запись накопителя
  add --title "..." --type bug|task|LLD --rank "а+б+в+г+д" --accept agent|mixed|user
      [--cost S|M|L|XL] [--link "..."] [--status ...] [--id XR-NNN] [--reason "..."]
      [--barrier глаза|доступ|необратимость|секрет|согласие|событие] [--debt]
      [--defer-ui-classification]            отложить классификацию при ручном вводе
      [--body-file путь|-]                     готовая постановка; без флага только
                                              оформление черновика через --id
                                              завести задачу (по умолчанию в Backlog;
                                              в ячейке ссылка на файл задачи)
  move <ID> <статус> [--reason "..."]         перевести между статусами
      [--dry-run]                             прогнать ворота перевода и
                                              оставить строку на месте: так
                                              shipctl ship проверяет состав
                                              поезда до выката
  ask <ID> [--question "..."] [--session SID]
                                              внутренний писатель признака, не
                                              команда агента: агент спрашивает
                                              блоком печати развилок, и она же
                                              зовёт эту команду; пачка
                                              вопросов с вариантами читается
                                              JSON со stdin, признак ложится
                                              без срока и паркует задачу
                                              причиной «вопрос: ...»
  ui set <ID> --file <путь|->                   записать классификацию UI из JSON
  ui check <ID> [--json | --work | --classify] показать допуск UI, проверить право работы или запуска классификации
  ui deliver <ID> --remote <имя>               опубликовать Git-редакцию макетов
  decide <ID> --ui-present [--ui-remote <имя>] [--json]
                                              сохранить и показать снимок UI
  decide <ID> --ui-answer <снимок> --ui-verdict approve|reject --source <сообщение>
      --by человек "<дословный ответ>"         записать ответ на предъявленный снимок
  decide <ID> --ask «имя» [--who человек|исполнитель] --hint "..."|--tie "..." [--option "..."] "вопрос"
                                              завести открытую развилку в
                                              разделе «Развилки» записи
                                              (черновик, файл задачи или файл
                                              цели); по умолчанию решает
                                              человек, и такая развилка держит
                                              старт задачи
  decide <ID> «имя» --option "..." [--option "..."]
                                              дописать вариант ответа в
                                              открытую развилку: вопрос,
                                              заведённый без вариантов,
                                              печатается человеку с одной
                                              рекомендацией, и выбирать ему
                                              не из чего
  decide <ID> «имя» --by человек|агент|исполнитель "ответ и довод"
                                              закрыть развилку: строка «решено
                                              <автором> <дата>» со штампами от
                                              команды
  decide <ID> «имя» --leave [--by человек|агент] ["причина"]
                                              оставить развилку исполнителю:
                                              поле «решает» правится, след с
                                              датой дописывается, старт она
                                              больше не держит
  decide <ID> [--open]                        напечатать перечень с
                                              состояниями, --open только
                                              открытые
  decide <ID> --chat                          напечатать вопрос человеку в
                                              форме захода: в окне панели и в
                                              заходе автоматики блок с именем
                                              развилки и нумерованными
                                              вариантами, рекомендованный
                                              первым, агент вставляет его в
                                              реплику как есть; в живом
                                              терминале указание задать те же
                                              варианты диалогом выбора; в
                                              сессии панели та же команда
                                              кладёт признак ожидания и
                                              паркует строку
  decide <ID> --answer "имя 1, имя 2"         закрыть развилки ответом человека
                                              на блок; «по рекомендации»
                                              закрывает пачку рекомендациями,
                                              неразобранное команда называет
                                              и оставляет агенту
  fail <ID> --reason "..." [--class постановка|правила|реализация]
                                              провал проверки: прод сломан,
                                              задача обратно в In progress,
                                              очередь выката встаёт; класс
                                              причины уезжает в «Ход работы»
                                              и считается review stats
  fail <ID> --clear                           прод починен, признак снят (сами
                                              его гасят shipctl merge, ship, revert)
  set <ID> [--title "..."] [--type ...] [--rank "..."] [--cost ...] [--link "..."]
      [--accept agent|mixed|user] [--due YYYY-MM-DD] [--control N] [--assign имя]
                                              поправить ячейки строки
  file <ID>                                   создать docs/tasks/<ID>.md и ссылку в строке
  team add <имя> --kind human|agent [--role exec|review|check|inspect]
                                              [--channel ...]
                                              завести участника команды (повторный add
                                              перезаписывает запись), team rm убирает,
                                              team list печатает состав, team show
                                              показывает профиль срезом review stats
  remind <ID> [--to имя] [--note "..."]         напоминание в канал участника,
                                              назначенного на строку (--to зовёт
                                              любого, --note заменяет собранный текст)
  rehearse <ID> [--step "команда"] [--timeout 10m]
                                              обкатать сценарий до Check: шаги из
                                              ограждённых блоков раздела «Сценарий
                                              проверки» (или названные --step)
                                              гоняются в свежем дереве на HEAD и с
                                              временным HOME, вывод целиком ложится
                                              в раздел «Проверка», зелёный прогон
                                              ставит отметку, которую спрашивает
                                              move check
  reopen <ID> --reason "..."                 вернуть из архива в Backlog
  reopen stats [--json]                      число задач и событий возврата
  close <ID> [--commit sha1,sha2] [--date ГГГГ-ММ-ДД] [--link "..."]
                                              в архив + файл задачи в tasks/archive/<год>/,
                                              со всех строк снимается «[после <ID>]»
  dep add <ID> <DEP-ID>                       ID делается после DEP-ID
  dep rm <ID> <DEP-ID>                        снять зависимость
  dep list [ID]                               кто после кого; без ID вся доска
  debt <ID> [--off]                           метка технического долга: строку
                                              берёт не очередь по рангу, а скилл
                                              board-debt при сдаче соседней
                                              задачи с тем же диффом, --off
                                              снимает метку
  arm <ID> [--at <время>] [--off]             взвод строки Backlog: со снятыми
                                              рёбрами она стартует сама ближайшим
                                              обходом ждущих; --at 02:00 либо
                                              2026-09-12 02:00 держит старт до
                                              назначенного часа, --off снимает
                                              взвод
  plan <ID> [<имя>] [--off]                   суффикс [план: имя]: план строки
                                              собирается из названного шаблона,
                                              минуя выбор по типу; --off снимает,
                                              без суффикса работает тип строки
  chain [--after ID,...] "уровень 1" ["уровень 2" ...] [--dry-run]
                                              рёбра и взвод уровнями одной
                                              командой, вместо dep add и arm на
                                              каждую строку; --dry-run печатает
                                              план и доску не трогает
  sort                                        пересортировать Backlog по R
  lint                                        проверить инварианты доски и архива
  init --prefix XR [--name "..."] [--here]   скелет доски в корне репозитория,
                                             с --here в названной директории

Поднимать голову задачи:
  run <ID> [--harness имя] [--model ярус] [--order "..."|--reply] [--again "..."] [--hidden] [--continue-stopped]
                                              лестница носителей: реплика в живое
                                              окно задачи, новое окно tmux с
                                              task-run.py, headless, громкий зов
                                              человеку с готовой командой; замок
                                              ~/.devkit/task-<ID>.lock. Коды: 0
                                              голова поднята, 1 позван человек,
                                              2 раскладка, 3 замок занят
  wake [<ID>...] [--push] [--no-commit] [--quiet]
                                              обход ждущих: строки Blocked с
                                              причиной «слияние: <ID>» или
                                              «закрытие: <ID>», чья предпосылка
                                              слита либо закрыта, выходят в In
                                              progress и поднимаются как у run;
                                              с ID поднимаются названные строки.
                                              Зовут close, shipctl merge и тик
                                              devkitctl watch. Код 1: строка
                                              осталась стоять

Держать дерево доски свежим:
  catchup [--hook]                            догнать боковое дерево (detached HEAD,
                                              чистое) до origin/main и напечатать,
                                              сколько коммитов приехало; дерево на
                                              ветке, не чистое и не позади отказывают
                                              с причиной; list и show предупреждают
                                              об отставании сами; --hook это режим
                                              SessionStart-хука, молчащий вне боковых
                                              деревьев

Ревью задачи (раздел «Ревью» в docs/tasks/<ID>.md):
  review audit <ID> --base REF [--request FILE]  создать отчёт покрытия правил
  review audit <ID> --refresh [--base REF] [--json]  сохранить прежний отчёт и сверить свидетельства
  review audit <ID> --refresh --json --previous-head SHA --previous-base SHA  повторить запрос квитанции
  review audit-template <RULE> [--check NAME] [--object NAME] [--result STATUS] [--kind NAME]  вывести заготовки evidence
  review audit-check <ID>                    проверить полноту и актуальность;
                                              обязателен перед clean и approve-mr
  review audit-check <ID> --coverage FILE [--request FILE]  сверить объекты и ссылки на итог
                                              при любом вердикте
  review audit-record <ID> --rule STYLE-001 --object NAME --input FILE [--request FILE] [--summary FILE]  сохранить доказательства цели
  review audit-record <ID> --batch --input FILE [--request FILE] [--summary FILE]  проверить и записать доказательства нескольких целей
  review verdict <ID> --checks FILE (--model MODEL --effort LEVEL | --packet) [--since REV] [--request FILE]  подготовить пакет и получить вердикт Codex
  review audit-progress <ID> [--request FILE] [--summary FILE] [--json]  показать ход STYLE-001
  review audit-repair <ID> --targets [--request FILE] [--summary FILE]  восстановить targets без сброса доказательств
  review resume <ID>                          сверить следующую работу ревью под замком конвейера
  review level <ID> <0-3> "причина"           записать уровень тщательности
                                              ревью первой строкой раздела:
                                              «Уровень 2 до a1b2c3d: причина»,
                                              где sha это HEAD дерева ревью;
                                              повторный вызов строку
                                              переписывает, причина обязательна
                                              и на уровне 0 (осознанный пропуск)
  review add <ID> ["суть замечания"] [--class постановка|правила|реализация]
                                              дописать замечание, файл задачи
                                              создаётся сам; класс причины
                                              встаёт маркером в голову строки
                                              и считается review stats; без
                                              текста команда читает
                                              stdin: текст с обратными кавычками
                                              передаётся heredoc с одинарными
                                              кавычками (<<'EOF'), а не аргументом
  review clean <ID> ["пояснение"] [--new-round]
                                              записать вердикт ревью без
                                              замечаний: строка «Вердикт: без
                                              замечаний до <sha>.» с пояснением
                                              за ней, по ней «ревью прошло
                                              чисто» отличимо от «ревью не
                                              гонялось»; открытое замечание в
                                              разделе отбивает запись; повтор
                                              на том же коде остаётся дублем,
                                              а когда сравнить с прежним
                                              вердиктом нечем, нужен --new-round
  review resolve <ID> <N> fixed|rejected [--reason "..."]
                                              зафиксировать исход замечания N
  review show <ID>                            замечания с номерами и исходами
  review stats [--since 2026-09-01] [--goal DK-565]
                                              свод по живым задачам и архиву:
                                              исходы, уровни и доля возвратов
                                              по постановке за окно и по цели

Ревью чужого MR (журнал в docs/tasks/<ID>.review.md, скилл review, раздел
«Ревью чужой задачи»):
  review draft <ID> ["суть"] [--file <путь>] [--line <N>] [--label issue|suggestion|итог]
                                              дописать замечание черновиком:
                                              файл, строка, метка, текст
                                              реплики и состояние; без текста
                                              читает stdin; метка «итог» это
                                              комментарий уровня без файла
  review approve <ID> <N>                     одобрить замечание к публикации
                                              (в режиме confirm это слово
                                              человека)
  review drop <ID> <N>                        снять замечание, в MR оно не
                                              поедет
  review publish <ID>                         унести одобренные замечания в MR
                                              командами трекера с паузой между
                                              ними и вписать id тредов; ключ
                                              publish = confirm | auto из
                                              .devkit/review.conf решает,
                                              одобряются ли черновики сами
  review poll <ID> [--json]                   опросить треды и MR: реплика
                                              автора, резолв треда и новый
                                              коммит снимают парковку «автор:»
                                              и ставят пометку, слитый или
                                              закрытый MR закрывает строку;
                                              шаг poll и порог silence из
                                              .devkit/review.conf, зовёт
                                              команду сторожок devkitctl watch
  review approve-mr <ID> [--yes]              поставить апрув в чужом MR:
                                              открытое блокирующее замечание
                                              отбивает апрув при любом publish,
                                              а при publish = confirm нужен
                                              --yes как слово человека

В репозитории без доски (MR чужого трекера, ветка без трекера) level, clean и
show работают по git-заметке на HEAD (ref review): ID тут любой ярлык правки,
он едет строкой «Ярлык: ...» под следом. Заметку читает ворот пуша
shipctl push --check-only, коммитить её не надо, флаги -m и --push тут
отказывают.

У list, show, progress, dep list и draft list есть флаг --json: машинный вывод для дашборда и
прочей автоматики, печатный вывод не меняется; list --json отдаёт Backlog
целиком, без обрезки.
У изменяющих команд флаги -m "docs(tasks): ..." и --push: закоммитить ровно
тронутые файлы доски (и запушить), чужой индекс не задевается.
Флаг стоит где угодно: и до позиционных аргументов, и после них, и между ними
(«review add XR-1 -m "коммит" "текст"» это то же самое, что «review add XR-1
"текст" -m "коммит"»); текст, начинающийся с дефиса, передаётся после «--».
Лишний позиционный аргумент не выбрасывается молча, а отбивается ошибкой.
Статусы принимаются в любом регистре, «In progress» = in-progress.
Сумма R, хвост поправок и бакет P считаются сами, руками их не передать.
Хвост это бонус за дешевизну («S+2», «M+1») и подтягивание ранга по инварианту
зависимости («от DK-473»), разбор в README, раздел «Поправки к рангу».
Колонка «Цена» это грубая оценка затрат агента на исполнение (шкала в
RANKING.md), в пять слагаемых не входит; «-» значит «не оценено».
Общий флаг -C <dir>: откуда искать корень репозитория (по умолчанию текущая
директория), ставится и перед командой, и после неё.
`

var cliCommitFlags *flag.FlagSet

// commitFlags вешает на изменяющую команду флаги -m/--push.
func commitFlags(fs *flag.FlagSet, c *CommitOpts) {
	cliCommitFlags = fs
	fs.StringVar(&c.Msg, "m", "", "закоммитить тронутые файлы с этим сообщением")
	fs.BoolVar(&c.Push, "push", false, "после коммита сделать git push, ветке без upstream поставить его (только с -m)")
}

// addFlags и setFlags объявляют флаги подкоманд отдельно от разбора, чтобы
// тест мог сверить шапку usageText с тем же набором, что видит команда.
func addFlags(fs *flag.FlagSet, p *AddParams) {
	fs.StringVar(&p.ID, "id", "", "ID задачи, по умолчанию следующий свободный")
	fs.StringVar(&p.BodyFile, "body-file", "", "готовая постановка по TASKFORM.md, - читает stdin")
	fs.BoolVar(&p.DeferUIClassification, "defer-ui-classification", false, "отложить отсутствующую классификацию UI при ручном создании")
	fs.StringVar(&p.Title, "title", "", "заголовок строки")
	fs.StringVar(&p.Type, "type", "task", "тип: bug / task / LLD")
	fs.StringVar(&p.Rank, "rank", "", "разбивка ранга «а+б+в+г+д»")
	fs.StringVar(&p.Cost, "cost", "", "цена исполнения S / M / L / XL, по умолчанию «-»")
	fs.StringVar(&p.Link, "link", "", "ссылка на файл цели: уходит в болванку файла задачи, ячейку занимает сам файл")
	fs.StringVar(&p.Status, "status", "backlog", "секция доски")
	fs.StringVar(&p.Accept, "accept", "", "вид приёмки: agent / mixed / user (обязателен)")
	fs.StringVar(&p.Barrier, "barrier", "", "ключ барьера из шести, обязателен для mixed и user")
	fs.BoolVar(&p.Debt, "debt", false, "метка технического долга: строку берёт скилл board-debt при сдаче соседней задачи")
	commitFlags(fs, &p.Commit)
}

// askFlags объявляет флаги писателя признака отдельно от разбора: вход у
// команды два, задача и черновик, а набор ключей у них один. Команда это
// внутренний писатель признака, а не инструмент агента (DK-715):
// ключа --wait тут больше нет, признак всегда без срока.
func askFlags(fs *flag.FlagSet, p *AskParams) {
	fs.StringVar(&p.Question, "question", "", "текст вопроса; без него пачка вопросов JSON читается со stdin")
	fs.StringVar(&p.Session, "session", "", "ID сессии, чьи реплики считать своими; по умолчанию из окружения хода и реестра чатов")
}

func setFlags(fs *flag.FlagSet, p *SetParams) {
	fs.StringVar(&p.Title, "title", "", "новый заголовок строки")
	fs.StringVar(&p.Type, "type", "", "новый тип: bug / task / LLD")
	fs.StringVar(&p.Rank, "rank", "", "новая разбивка ранга «а+б+в+г+д»")
	fs.StringVar(&p.Cost, "cost", "", "новая цена исполнения S / M / L / XL («-» = не оценено)")
	fs.StringVar(&p.Link, "link", "", "новая ячейка ссылки")
	fs.StringVar(&p.Accept, "accept", "", "новый вид приёмки: agent / mixed / user")
	fs.StringVar(&p.Due, "due", "", "новый срок строки YYYY-MM-DD, «-» снимает срок")
	fs.StringVar(&p.Control, "control", "", "взять задачу на контроль: проверка за N дней до срока, «-» снимает контроль")
	fs.StringVar(&p.Assign, "assign", "", "назначить участника команды на строку, «-» снимает назначение")
	commitFlags(fs, &p.Commit)
}

// Справка обещает общий флаг, значит -C обязан работать и перед подкомандой,
// а не только внутри её FlagSet. Вырезаем его до выбора команды.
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

// needArgs проверяет число позиционных аргументов: и нехватку, и лишнее.
// Сам разбор уехал в общий каркас (frame.ParseArgs), а fail у каждой утилиты
// свой и в общий модуль не въехал (LLD DK-237), поэтому тонкая обёртка вокруг
// frame.NeedArgs живёт тут: точки вызова остаются лаконичными, а выход через
// os.Exit держит локальный fail.
func needArgs(pos []string, min, max int, usage string) {
	if err := frame.NeedArgs(pos, min, max, usage); err != nil {
		fail(err)
	}
}

// helpRequested ищет -h/--help среди аргументов до разбора: подкоманды с
// позиционными аргументами до своего FlagSet не доходят, и «show --help»
// принимал флаг за ID с ответом «--help нет на доске».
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

func root(dir string) string {
	r, err := findRoot(dir)
	if err != nil {
		fail(err)
	}
	if err := cliTakeDraftLock(r); err != nil {
		fail(err)
	}
	return r
}

func prepareDraftWriteRoot(dir string) string {
	project := root(dir)
	if cliPublishesBoard() {
		if err := syncSharedBoard(project); err != nil {
			fail(err)
		}
	}
	return project
}

func main() {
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
	cliTxEnabled = cliNeedsDraftLock(args)
	cliReadOnly = args[0] == "show" || args[0] == "elapsed" || (args[0] == "ui" && len(args) > 1 && (args[1] == "check" || args[1] == "deliver"))
	cliReviewFiles = args[0] == "review"
	logStart, logCmd = gdir, args[0]
	if args[0] == "draft" && len(args) > 1 && draftSubs[args[1]] {
		logCmd += " " + args[1]
	}
	if (args[0] == "review" || args[0] == "dep") && len(args) > 1 {
		logCmd += " " + args[1]
	}
	var msg string
	var err error
	var exitCode int
	switch args[0] {
	case "init":
		fs := flag.NewFlagSet("init", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p InitParams
		fs.StringVar(&p.Prefix, "prefix", "", "префикс ID задач, заглавными (XR)")
		fs.StringVar(&p.Name, "name", "", "название проекта в шапке, по умолчанию имя директории")
		fs.BoolVar(&p.Here, "here", false,
			"завести доску в названной директории, не поднимаясь к вершине репозитория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "init --prefix XR [--name \"...\"] [--here]")
		msg, err = cmdInit(*dir, p)
	case "add":
		fs := flag.NewFlagSet("add", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p AddParams
		addFlags(fs, &p)
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "add --title \"...\" --type bug|task|LLD --rank \"а+б+в+г+д\" --accept agent|mixed|user")
		msg, err = cmdAdd(root(*dir), p)
	case "draft":
		// Подкоманда узнаётся точным совпадением первого позиционного
		// аргумента; так defer не превращается в текст нового черновика.
		sub := ""
		if len(args) > 1 && draftSubs[args[1]] {
			sub = args[1]
		}
		switch sub {
		case "list":
			fs := flag.NewFlagSet("draft list", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			jsonOut := fs.Bool("json", false, "машинный вывод JSON")
			history := fs.Bool("history", false, "история разбора")
			safe := fs.Bool("safe", false, "скрыть заголовки защищённых записей")
			needArgs(frame.ParseArgs(fs, args[2:]), 0, 0, "draft list [--json] [--history]")
			if *jsonOut {
				msg, err = cmdDraftListJSONSafe(root(*dir), *history, *safe)
				break
			}
			if *history {
				if *safe {
					err = fmt.Errorf("для безопасного списка истории используйте --json --history --safe")
					break
				}
				msg, err = cmdDraftHistory(root(*dir))
				break
			}
			msg, err = cmdDraftListSafe(root(*dir), *safe)
		case "types":
			fs := flag.NewFlagSet("draft types", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			dump := fs.String("dump", "", "выгрузить определение")
			jsonOut := fs.Bool("json", false, "машинный вывод JSON")
			needArgs(frame.ParseArgs(fs, args[2:]), 0, 0, "draft types [--json | --dump <тип>]")
			if *dump != "" && *jsonOut {
				fail(fmt.Errorf("--dump и --json несовместимы"))
			}
			msg, err = cmdDraftTypes(root(*dir), *dump, *jsonOut)
		case "meta":
			fs := flag.NewFlagSet("draft meta", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			kind := fs.String("type", "", "тип черновика")
			source := fs.String("source", "", "источник")
			lock := fs.String("lock", "", "locked или unlocked")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "draft meta <ID> [--type <тип>] [--source <источник>] [--lock locked|unlocked]")
			msg, err = cmdDraftMeta(root(*dir), pos[0], *kind, *source, *lock, c)
		case "prepared":
			if len(args) > 2 && args[2] == "ask" {
				fs := flag.NewFlagSet("draft prepared ask", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				var also []string
				fs.Var((*strList)(&also), "also", "ещё один показанный источник")
				pos := frame.ParseArgs(fs, args[3:])
				needArgs(pos, 1, 1, "draft prepared ask <ID> [--also <ID> ...]")
				tree := root(*dir)
				msg, err = cmdPreparedChatAsk(tree, pos[0], also, liveDeps(tree), os.Getenv)
			} else if len(args) > 2 && args[2] == "check-ask" {
				fs := flag.NewFlagSet("draft prepared check-ask", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				pos := frame.ParseArgs(fs, args[3:])
				needArgs(pos, 1, 1, "draft prepared check-ask <ID>")
				msg, err = cmdPreparedChatCheck(root(*dir), pos[0])
			} else if len(args) > 2 && args[2] == "answer" {
				fs := flag.NewFlagSet("draft prepared answer", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				replay := fs.Bool("repeat-only", false, "только восстановить сохранённые результаты")
				var c CommitOpts
				fs.StringVar(&c.originalDraftPath, "original-draft", "", "путь к файлу исходного текста до замены типографских знаков при повторной публикации")
				commitFlags(fs, &c)
				pos := frame.ParseArgs(fs, args[3:])
				needArgs(pos, 1, 1, "draft prepared answer <ID> [--repeat-only] < JSON")
				var data []byte
				data, err = io.ReadAll(io.LimitReader(os.Stdin, 1024*1024+1))
				if err == nil && len(data) > 1024*1024 {
					err = fmt.Errorf("ответ слишком велик")
				}
				if err == nil {
					if *replay && (c.originalDraftPath != "" || c.Msg != "" || c.Push) {
						err = fmt.Errorf("--repeat-only несовместим с -m, --push и --original-draft")
					} else if *replay {
						msg, err = cmdPreparedChatReplay(root(*dir), pos[0], data)
					} else {
						msg, err = cmdPreparedChatAnswer(prepareDraftWriteRoot(*dir), pos[0], data, c)
					}
				}
			} else if len(args) > 2 && args[2] == "confirm" {
				fs := flag.NewFlagSet("draft prepared confirm", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				var c CommitOpts
				commitFlags(fs, &c)
				needArgs(frame.ParseArgs(fs, args[3:]), 0, 0, "draft prepared confirm < JSON")
				var data []byte
				data, err = io.ReadAll(io.LimitReader(os.Stdin, 1024*1024+1))
				if err == nil && len(data) > 1024*1024 {
					err = fmt.Errorf("подтверждение слишком велико")
				}
				if err == nil {
					msg, err = cmdDraftPreparedConfirm(prepareDraftWriteRoot(*dir), data, c)
				}
			} else if len(args) > 2 && args[2] == "reject" {
				fs := flag.NewFlagSet("draft prepared reject", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				base := fs.String("base", "", "снимок исходника")
				reason := fs.String("reason", "", "причина отказа")
				pos := frame.ParseArgs(fs, args[3:])
				needArgs(pos, 2, 2, "draft prepared reject <ID> <задача> --base <снимок> --reason <причина>")
				msg, err = cmdDraftPreparedReject(prepareDraftWriteRoot(*dir), pos[0], pos[1], *base, *reason)
			} else if len(args) > 2 && args[2] == "save" {
				fs := flag.NewFlagSet("draft prepared save", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				base := fs.String("base", "", "снимок исходника")
				pos := frame.ParseArgs(fs, args[3:])
				needArgs(pos, 1, 1, "draft prepared save <ID> --base <снимок>")
				var data []byte
				data, err = io.ReadAll(os.Stdin)
				if err == nil {
					msg, err = cmdDraftPreparedSave(prepareDraftWriteRoot(*dir), pos[0], *base, data)
				}
			} else if len(args) > 2 && args[2] == "migrate" {
				fs := flag.NewFlagSet("draft prepared migrate", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				needArgs(frame.ParseArgs(fs, args[3:]), 0, 0, "draft prepared migrate")
				msg, err = cmdDraftPreparedMigrate(prepareDraftWriteRoot(*dir))
			} else if len(args) > 2 && args[2] == "adopt" {
				fs := flag.NewFlagSet("draft prepared adopt", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				pos := frame.ParseArgs(fs, args[3:])
				msg, err = cmdDraftPreparedAdopt(prepareDraftWriteRoot(*dir), pos)
			} else {
				fs := flag.NewFlagSet("draft prepared", flag.ExitOnError)
				dir := fs.String("C", gdir, "стартовая директория")
				pos := frame.ParseArgs(fs, args[2:])
				needArgs(pos, 1, 1, "draft prepared <ID>")
				msg, err = cmdDraftPrepared(root(*dir), pos[0])
			}
		case "idea":
			fs := flag.NewFlagSet("draft idea", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 2, 2, "draft idea <ID> \"текст мысли\"")
			msg, err = cmdDraftIdea(root(*dir), pos[0], pos[1], c)
		case "defer":
			fs := flag.NewFlagSet("draft defer", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			clear := fs.Bool("clear", false, "снять пометку об отложенном")
			until := fs.String("until", "", "дата возврата в очередь разбора YYYY-MM-DD")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 2, "draft defer <ID> \"причина\" [--until YYYY-MM-DD] либо draft defer <ID> --clear")
			reason := ""
			if len(pos) > 1 {
				reason = pos[1]
			}
			msg, err = cmdDraftDefer(root(*dir), pos[0], reason, *until, *clear, c)
		case "prio":
			fs := flag.NewFlagSet("draft prio", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			clear := fs.Bool("clear", false, "снять метку уровня разбора")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 2, "draft prio <ID> high|mid|low либо draft prio <ID> --clear")
			level := ""
			if len(pos) > 1 {
				level = pos[1]
			}
			msg, err = cmdDraftPrio(root(*dir), pos[0], level, *clear, c)
		case "attach":
			fs := flag.NewFlagSet("draft attach", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 2, 2, "draft attach <ID> <TASK-ID>")
			msg, err = cmdDraftAttach(root(*dir), pos[0], pos[1], c)
		case "ask":
			fs := flag.NewFlagSet("draft ask", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var p AskParams
			askFlags(fs, &p)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "draft ask <ID> [--question \"...\"] [--session SID]")
			p.ID, p.Draft, p.Stdin = pos[0], true, os.Stdin
			msg, err = cmdAsk(root(*dir), p)
		case "drop":
			fs := flag.NewFlagSet("draft drop", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			reason := fs.String("reason", "", "чем черновик протух, одна строка")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "draft drop <ID> --reason \"...\"")
			msg, err = cmdDraftDrop(root(*dir), pos[0], *reason, c)
		default:
			fs := flag.NewFlagSet("draft", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			prio := fs.String("prio", "", "уровень разбора high|mid|low")
			kind := fs.String("type", "", "тип черновика")
			source := fs.String("source", "", "источник")
			lock := fs.String("lock", "", "locked или unlocked")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[1:])
			// Страж стоит до счёта аргументов: у «draft add "текст"» лишний
			// аргумент есть, но сказать про него надо не «лишний», а что
			// подкоманды add у draft нет.
			if len(pos) > 0 {
				if gerr := draftTextGuard(pos[0]); gerr != nil {
					fail(gerr)
				}
			}
			needArgs(pos, 0, 1, "draft [--prio high|mid|low] [\"текст\"]")
			text, viaStdin := "", false
			if len(pos) == 1 {
				text = pos[0]
			}
			if text == "" {
				text, err = readStdin()
				if err != nil {
					fail(err)
				}
				viaStdin = true
			}
			msg, err = cmdDraftWithMeta(root(*dir), text, *prio, viaStdin, *kind, *source, *lock, c)
		}
	case "move":
		fs := flag.NewFlagSet("move", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		reason := fs.String("reason", "", "причина блокировки (для blocked)")
		dry := fs.Bool("dry-run", false, "прогнать ворота перевода и ничего не менять")
		var c CommitOpts
		commitFlags(fs, &c)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 2, 2, "move <ID> <статус> [--reason ...] [--dry-run]")
		if *dry {
			msg, err = moveDry(root(*dir), *dir, pos[0], pos[1])
		} else {
			msg, err = moveTask(root(*dir), pos[0], pos[1], *reason, c, moveContext{start: *dir})
		}
	case "ask":
		fs := flag.NewFlagSet("ask", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p AskParams
		askFlags(fs, &p)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "ask <ID> [--question \"...\"] [--session SID]")
		p.ID, p.Stdin = pos[0], os.Stdin
		msg, err = cmdAsk(root(*dir), p)
	case "ui":
		msg, exitCode, err = runUICommand(gdir, args[1:])
	case "decide":
		fs := flag.NewFlagSet("decide", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p DecideParams
		fs.BoolVar(&p.UI.Present, "ui-present", false, "предъявить снимок проектирования UI")
		fs.StringVar(&p.UI.Remote, "ui-remote", "", "проверить публикацию выбранного коммита в удалённом репозитории")
		fs.StringVar(&p.UI.Answer, "ui-answer", "", "идентификатор предъявленного снимка UI")
		fs.StringVar(&p.UI.Verdict, "ui-verdict", "", "решение человека approve или reject")
		fs.StringVar(&p.UI.Source, "source", "", "ссылка на сообщение или другой источник ответа человека")
		fs.BoolVar(&p.UI.JSON, "json", false, "машинный вывод снимка UI")
		fs.StringVar(&p.SelectionReply, "selection-reply", "", "ключ сообщения с машинным выбором")
		fs.BoolVar(&p.SelectionRepeatOnly, "selection-repeat-only", false, "только точный повтор принятого вложения")
		fs.StringVar(&p.Selection, "selection", "", "машинный выбор вариантов JSON, отдельно от слов человека")
		fs.BoolVar(&p.Scenarios, "scenarios", false, "создать явный список сценариев с устойчивыми ID")
		fs.StringVar(&p.Snapshot, "snapshot", "", "ключ снимка показанного списка сценариев")
		fs.StringVar(&p.Given, "given", "", "ID прямо заданного человеком состава при создании")
		fs.StringVar(&p.Said, "said", "", "дословный ответ человека или ссылка на решение для --given")
		fs.StringVar(&p.Ask, "ask", "", "завести развилку с этим именем")
		fs.StringVar(&p.Who, "who", "", "кто решает: человек (по умолчанию) либо исполнитель")
		fs.StringVar(&p.Hint, "hint", "", "рекомендация: ответ по умолчанию с доводом, без неё --ask отказывает")
		fs.StringVar(&p.Tie, "tie", "", "довод равенства двух вариантов вместо рекомендации, вместе с двумя --option")
		fs.Var((*strList)(&p.Opts), "option", "вариант ответа кроме рекомендованного, ключ повторяется")
		fs.BoolVar(&p.Chat, "chat", false, "напечатать вопрос человеку в форме захода: блок для реплики или указание диалога")
		fs.StringVar(&p.Answer, "answer", "", "ответ человека на блок вопроса: «имя 1, имя 2» либо «по рекомендации»")
		fs.StringVar(&p.By, "by", "", "автор решения: человек, агент либо исполнитель")
		fs.BoolVar(&p.Leave, "leave", false, "оставить развилку исполнителю")
		fs.BoolVar(&p.Open, "open", false, "печатать только открытые развилки")
		commitFlags(fs, &p.Commit)
		pos := frame.ParseArgs(fs, args[1:])
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "answer":
				p.AnswerSet = true
			case "ui-remote":
				if p.UI.Remote == "" {
					fail(fmt.Errorf("укажите имя удалённого репозитория в --ui-remote"))
				}
				p.UI.Requested = true
			case "ui-present", "ui-answer", "ui-verdict", "source", "json":
				p.UI.Requested = true
			}
		})
		switch {
		case p.UI.active():
			p.UI.Start = *dir
			var unrelated string
			fs.Visit(func(f *flag.Flag) {
				switch f.Name {
				case "C", "by", "m", "push", "ui-present", "ui-remote", "ui-answer", "ui-verdict", "source", "json":
				default:
					unrelated = f.Name
				}
			})
			if unrelated != "" {
				fail(fmt.Errorf("параметр --%s неприменим к решению по снимку UI", unrelated))
			}
			if p.UI.Present {
				needArgs(pos, 1, 1, "decide <ID> --ui-present [--ui-remote <имя>] [--json]")
			} else {
				needArgs(pos, 2, 2, "decide <ID> --ui-answer <снимок> --ui-verdict approve|reject --source <сообщение> --by человек «дословный ответ»")
				p.Text = pos[1]
			}
			p.ID = pos[0]
		case p.Selection != "":
			needArgs(pos, 1, 1, "decide <ID> --selection JSON")
			p.ID = pos[0]
		case p.Chat:
			needArgs(pos, 1, 2, "decide <ID> [«имя»] --chat")
			p.ID = pos[0]
			if len(pos) == 2 {
				p.Name = pos[1]
			}
		case p.AnswerSet:
			needArgs(pos, 1, 2, "decide <ID> [«имя»] --answer \"имя 1, имя 2\"")
			p.ID = pos[0]
			if len(pos) == 2 {
				p.Name = pos[1]
			}
		case p.Ask != "":
			needArgs(pos, 2, 2, "decide <ID> --ask «имя» [--who ...] --hint \"...\"|--tie \"...\" [--option \"...\"] \"вопрос\"")
			p.ID, p.Text = pos[0], pos[1]
		case len(p.Opts) > 0:
			needArgs(pos, 2, 2, "decide <ID> «имя» --option \"вариант\"")
			p.ID, p.Name = pos[0], pos[1]
		case p.Leave || p.By != "":
			needArgs(pos, 2, 3, "decide <ID> «имя» --by человек|агент|исполнитель \"ответ\" либо decide <ID> «имя» --leave [\"причина\"]")
			p.ID, p.Name = pos[0], pos[1]
			if len(pos) == 3 {
				p.Text = pos[2]
			}
		default:
			needArgs(pos, 1, 2, "decide <ID> [«имя»] [--open]")
			p.ID = pos[0]
			if len(pos) == 2 {
				p.Name = pos[1]
			}
		}
		if p.UI.active() {
			msg, err = cmdDecide(uiLockedBoardRoot(*dir), p)
		} else {
			msg, err = cmdDecide(root(*dir), p)
		}
	case "fail":
		fs := flag.NewFlagSet("fail", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p FailParams
		fs.StringVar(&p.Reason, "reason", "", "чем сломан прод, одна строка")
		fs.StringVar(&p.Class, "class", "", returnClassFlagHelp())
		fs.BoolVar(&p.Clear, "clear", false, "снять признак провала: прод починен")
		commitFlags(fs, &p.Commit)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "fail <ID> --reason \"...\" [--class ...] либо fail <ID> --clear")
		p.ID = pos[0]
		msg, err = cmdFail(root(*dir), p)
	case "debt":
		fs := flag.NewFlagSet("debt", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p DebtParams
		fs.BoolVar(&p.Off, "off", false, "снять метку долга")
		commitFlags(fs, &p.Commit)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "debt <ID> [--off] [-m ... --push]")
		msg, err = cmdDebt(root(*dir), pos[0], p)
	case "debt-done":
		fs := flag.NewFlagSet("debt-done", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p DebtDoneParams
		commitFlags(fs, &p.Commit)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 2, 2, `debt-done <ID> "пересечений нет" [-m ... --push]`)
		p.Note = pos[1]
		msg, err = cmdDebtDone(root(*dir), pos[0], p)
	case "arm":
		fs := flag.NewFlagSet("arm", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		off := fs.Bool("off", false, "снять взвод: строка снова ждёт руки человека")
		at := fs.String("at", "", "часовое условие: 02:00 либо 2026-09-12 02:00, строка стартует не раньше этого времени")
		var c CommitOpts
		commitFlags(fs, &c)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "arm <ID> [--at <время>] [--off] [-m ... --push]")
		msg, err = armTask(root(*dir), *dir, pos[0], *at, *off, c)
	case "plan":
		fs := flag.NewFlagSet("plan", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		off := fs.Bool("off", false, "снять шаблон: план строки собирается по её типу")
		var p PlanParams
		commitFlags(fs, &p.Commit)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 2, "plan <ID> [<имя>] [--off] [-m ... --push]")
		p.Off = *off
		if len(pos) > 1 {
			p.Name = pos[1]
		}
		msg, err = cmdPlan(root(*dir), pos[0], p)
	case "chain":
		fs := flag.NewFlagSet("chain", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		after := fs.String("after", "", "рёбра первому уровню: ID через запятую или пробел")
		dry := fs.Bool("dry-run", false, "напечатать план уровнями и ничего не менять")
		var c CommitOpts
		commitFlags(fs, &c)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, -1, `chain [--after ID,...] "уровень 1" ["уровень 2" ...] [--dry-run]`)
		p := ChainParams{DryRun: *dry, Commit: c}
		if *after != "" {
			p.After = splitChainIDs(*after)
		}
		for _, lvl := range pos {
			p.Levels = append(p.Levels, splitChainIDs(lvl))
		}
		msg, err = cmdChain(root(*dir), p)
	case "set":
		fs := flag.NewFlagSet("set", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p SetParams
		setFlags(fs, &p)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "set <ID> [--title ...] [--type ...] [--rank ...] [--cost ...] [--link ...] [--accept ...] [--due YYYY-MM-DD] [--control N] [--assign имя]")
		p.ID = pos[0]
		msg, err = cmdSet(root(*dir), p)
	case "rehearse":
		fs := flag.NewFlagSet("rehearse", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p RehearseParams
		fs.Var((*stepList)(&p.Steps), "step", "шаг обкатки; ключ повторяется, тогда раздел «Сценарий проверки» не читается")
		fs.DurationVar(&p.Timeout, "timeout", stepLimit, "предел на один шаг")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "rehearse <ID> [--step \"команда\"] [--timeout 10m]")
		msg, err = cmdRehearse(root(*dir), pos[0], p)
	case "guard":
		fs := flag.NewFlagSet("guard", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "guard <ID>")
		err = draftmeta.GuardRecord(root(*dir), pos[0])
		if err == nil {
			msg = "материал доступен для запуска"
		}
	case "file":
		if len(args) > 1 && args[1] == "tail" {
			fs := flag.NewFlagSet("file tail", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "file tail <ID>")
			var data []byte
			data, err = io.ReadAll(os.Stdin)
			if err == nil {
				msg, err = cmdFileTail(root(*dir), pos[0], string(data))
			}
		} else if len(args) > 1 && args[1] == "put" {
			fs := flag.NewFlagSet("file put", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "file put <ID>")
			var data []byte
			data, err = io.ReadAll(os.Stdin)
			if err == nil {
				msg, err = cmdFilePut(root(*dir), pos[0], string(data), c)
			}
		} else {
			fs := flag.NewFlagSet("file", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[1:])
			needArgs(pos, 1, 1, "file <ID>")
			msg, err = cmdFile(root(*dir), pos[0], c)
		}
	case "list":
		fs := flag.NewFlagSet("list", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		jsonOut := fs.Bool("json", false, "машинный вывод JSON, Backlog целиком")
		debtOnly := fs.Bool("debt", false, "только строки с меткой технического долга, Backlog целиком")
		safe := fs.Bool("safe", false, "скрыть защищённые названия")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 0, 1, "list [backlog|in-progress|check|blocked] [--debt] [--json]")
		sect := ""
		if len(pos) == 1 {
			sect = pos[0]
		}
		if *safe {
			msg, err = cmdSafeBoardList(root(*dir), sect, *debtOnly, *jsonOut)
		} else if *jsonOut {
			msg, err = cmdListJSON(root(*dir), sect, *debtOnly)
		} else {
			msg, err = cmdList(root(*dir), sect, *debtOnly)
		}
	case "show":
		fs := flag.NewFlagSet("show", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		jsonOut := fs.Bool("json", false, "машинный вывод JSON")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "show <ID> [--json]")
		if *jsonOut {
			msg, err = cmdShowJSON(root(*dir), pos[0])
		} else {
			msg, err = cmdShow(root(*dir), pos[0])
		}
	case "progress":
		fs := flag.NewFlagSet("progress", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		jsonOut := fs.Bool("json", false, "машинный вывод JSON")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "progress <ID> [--json]")
		if *jsonOut {
			msg, err = cmdProgressJSON(root(*dir), pos[0])
		} else {
			msg, err = cmdProgress(root(*dir), pos[0])
		}
	case "elapsed":
		fs := flag.NewFlagSet("elapsed", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "elapsed <ID>")
		msg, err = cmdElapsed(root(*dir), pos[0])
	case "spend":
		fs := flag.NewFlagSet("spend", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		from := fs.String("from", "", "начало среза, ГГГГ-ММ-ДД")
		to := fs.String("to", "", "конец среза, ГГГГ-ММ-ДД")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 0, 1, "spend <ID> | spend --from 2026-09-01 --to 2026-09-20")
		if len(pos) == 1 {
			if *from != "" || *to != "" {
				fail(fmt.Errorf("spend берёт либо ID задачи, либо срок --from/--to, но не оба сразу"))
			}
			msg, err = cmdSpend(root(*dir), pos[0])
			break
		}
		p, perr := parseSpendPeriod(*from, *to)
		if perr != nil {
			fail(perr)
		}
		msg, err = cmdSpendPeriod(root(*dir), p)
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		harness := fs.String("harness", "", "профиль харнеса (по умолчанию DEVKIT_HARNESS либо claude-code)")
		model := fs.String("model", "", "ярус моделью")
		order := fs.String("order", "", "заказ первого прохода и реплика живому окну")
		again := fs.String("again", "", "заказ следующих проходов")
		hidden := fs.Bool("hidden", false, "поднято без человека")
		reply := fs.Bool("reply", false, "заказ по лежащей в чате задачи реплике человека")
		continueStopped := fs.Bool("continue-stopped", false, "явно продолжить остановленную пользователем задачу")
		recoveryAttempt := fs.String("recovery-attempt", "", "машинная метка попытки восстановления")
		previousRun := fs.String("recovery-run", "", "ID исходного запуска восстановления")
		diagnosticRun := fs.String("diagnostic-run", "", "ID терминального запуска из инцидента Codex")
		handoff := fs.String("handoff", "", "ID работы, которую продолжает конвейер")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, `run <ID> [--harness имя] [--model ярус] [--order "..."|--reply] [--again "..."] [--hidden] [--continue-stopped]`)
		out, code, rerr := cmdRun(root(*dir), pos[0], runOpts{harness: *harness, model: *model,
			order: *order, again: *again, hidden: *hidden, reply: *reply,
			continueStopped: *continueStopped, recoveryAttempt: *recoveryAttempt, previousRun: *previousRun, diagnosticRun: *diagnosticRun, handoff: *handoff})
		if rerr != nil {
			logRun(code)
			fmt.Fprintln(os.Stderr, "ошибка:", rerr)
			os.Exit(code)
		}
		// При CodeBusy причина идёт в stderr. Тик откладывает подъём
		// и обрабатывает этот случай по коду выхода.
		if code == taskhead.CodeBusy {
			fmt.Fprint(os.Stderr, out)
		} else {
			fmt.Print(out)
		}
		logRun(code)
		os.Exit(code)
	case "sync-before-write":
		fs := flag.NewFlagSet("sync-before-write", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "sync-before-write")
		var project string
		project, err = findRoot(*dir)
		if err == nil {
			err = syncSharedBoard(project)
		}
	case "wake":
		fs := flag.NewFlagSet("wake", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		push := fs.Bool("push", false, "запушить коммиты доски")
		noCommit := fs.Bool("no-commit", false, "не коммитить перевод строк")
		quiet := fs.Bool("quiet", false, "молчать, когда будить некого")
		pos := frame.ParseArgs(fs, args[1:])
		out, failed, werr := cmdWake(root(*dir), pos, wakeOpts{start: *dir, commit: !*noCommit, push: *push, quiet: *quiet})
		if werr != nil {
			fail(werr)
		}
		if out != "" {
			fmt.Println(out)
		}
		// Строка, оставшаяся стоять, это код 1: тик по нему не считает её
		// разбуженной и повторит следующим заходом.
		if failed {
			logRun(1)
			os.Exit(1)
		}
		logRun(0)
		return
	case "review":
		if len(args) < 2 {
			fail(fmt.Errorf("жду: review audit|audit-check|audit-progress|audit-record|audit-repair|audit-template|verdict|level|add|clean|resolve|show|stats|draft|approve|drop|publish|poll|approve-mr ..."))
		}
		if err := guardReviewAssignment(os.Getenv("DEVKIT_REVIEW_ASSIGNMENT"), args[1]); err != nil {
			fail(err)
		}
		switch args[1] {
		case "resume":
			needArgs(args[2:], 1, 1, "review resume <ID>")
			msg, err = cmdReviewResume(root(gdir), gdir, args[2])
		case "audit-template":
			fs := flag.NewFlagSet("review audit-template", flag.ExitOnError)
			check := fs.String("check", "", "одна подпроверка")
			object := fs.String("object", "", "ключ объекта аудита")
			result := fs.String("result", "checked", "статус записи")
			kind := fs.String("kind", "", "вариант структуры доказательств")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review audit-template <RULE> [--check NAME] [--object NAME] [--result STATUS] [--kind NAME]")
			msg, err = cmdReviewAuditTemplate(gdir, pos[0], *check, *object, *result, *kind)
		case "audit-record":
			fs := flag.NewFlagSet("review audit-record", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			rule := fs.String("rule", "", "правило проверки")
			object := fs.String("object", "", "ключ цели аудита")
			batch := fs.Bool("batch", false, "проверить и записать массив доказательств нескольких целей STYLE-001")
			input := fs.String("input", "", "JSON с заполненными доказательствами")
			request := fs.String("request", "", "файл исходной постановки")
			summary := fs.String("summary", "", "путь итогового Markdown")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review audit-record <ID> (--rule STYLE-001 --object NAME | --batch) --input FILE [--request FILE] [--summary FILE]")
			r := noteRoot(*dir)
			if r == "" {
				r = root(*dir)
			}
			if *batch {
				if *rule != "" || *object != "" {
					fail(fmt.Errorf("--batch задаёт правило STYLE-001 и читает цели из --input"))
				}
				msg, err = cmdReviewAuditRecordBatch(r, *dir, pos[0], *input, *request, *summary)
				if err != nil && msg != "" {
					fmt.Println(msg)
				}
			} else {
				msg, err = cmdReviewAuditRecord(r, *dir, pos[0], *rule, *object, *input, *request, *summary)
			}
		case "verdict":
			fs := flag.NewFlagSet("review verdict", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			request := fs.String("request", "", "файл постановки для ревью вне доски")
			since := fs.String("since", "", "коммит предыдущего ревью для проверки дельты")
			checks := fs.String("checks", "", "файл с результатами тестов")
			model := fs.String("model", "", "модель Codex из agentctl pick")
			effort := fs.String("effort", "", "усилие Codex из agentctl pick")
			packet := fs.Bool("packet", false, "вывести пакет без запуска Codex")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review verdict <ID> --checks FILE (--model MODEL --effort LEVEL | --packet) [--since REV] [--request FILE]")
			r := noteRoot(*dir)
			if r == "" {
				r = root(*dir)
			}
			msg, err = cmdReviewVerdict(r, *dir, pos[0], *request, *since, *checks, *model, *effort, *packet)
		case "audit-progress":
			fs := flag.NewFlagSet("review audit-progress", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			request := fs.String("request", "", "файл постановки для ревью вне доски")
			summary := fs.String("summary", "", "исключить новый Markdown итога из снимка кода")
			asJSON := fs.Bool("json", false, "вывести состояние очереди в JSON")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review audit-progress <ID> [--request FILE] [--summary FILE] [--json]")
			r := noteRoot(*dir)
			if r == "" {
				r = root(*dir)
			}
			msg, err = cmdReviewAuditProgress(r, *dir, pos[0], *request, *summary, *asJSON)
		case "audit-repair":
			fs := flag.NewFlagSet("review audit-repair", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			request := fs.String("request", "", "файл постановки для ревью вне доски")
			summary := fs.String("summary", "", "исключить новый Markdown итога из снимка кода")
			targets := fs.Bool("targets", false, "восстановить только targets")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review audit-repair <ID> --targets [--request FILE] [--summary FILE]")
			r := noteRoot(*dir)
			if r == "" {
				r = root(*dir)
			}
			msg, err = cmdReviewAuditRepair(r, *dir, pos[0], *request, *summary, *targets)
		case "audit", "audit-check":
			fs := flag.NewFlagSet("review "+args[1], flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			base := fs.String("base", "", "база всей проверяемой правки")
			refresh := fs.Bool("refresh", false, "сохранить старый отчёт и обновить свидетельства для нового снимка")
			asJSON := fs.Bool("json", false, "выдать результат переноса в JSON")
			previousHead := fs.String("previous-head", "", "HEAD прежнего аудита для повтора обновления")
			previousBase := fs.String("previous-base", "", "база прежнего аудита для повтора обновления")
			coverage := fs.String("coverage", "", "сверить покрытие и ссылки на файл итогового отчёта при любом вердикте")
			request := fs.String("request", "", "файл постановки для ревью вне доски")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review audit <ID> --base <REF> [--request FILE] | review audit <ID> --refresh [--base REF] [--json [--previous-head SHA --previous-base SHA]] | review audit-check <ID> [--request FILE]")
			r := noteRoot(*dir)
			if r == "" {
				r = root(*dir)
			}
			from := reviewaudit.AuditRevision{HeadSHA: *previousHead, BaseSHA: *previousBase}
			if (*previousHead != "" || *previousBase != "") && (!*asJSON || *previousHead == "" || *previousBase == "") {
				fail(fmt.Errorf("--previous-head и --previous-base применяются вместе с review audit --refresh --json"))
			}
			if *asJSON {
				if !*refresh || args[1] != "audit" || *coverage != "" {
					fail(fmt.Errorf("--json применяется с review audit --refresh"))
				}
				msg, err = cmdReviewAuditRefreshJSON(r, *dir, pos[0], *base, *request, from)
				break
			}
			msg, err = cmdReviewAudit(r, *dir, pos[0], *base, *coverage, *request, *refresh, args[1] == "audit-check")
		case "add":
			fs := flag.NewFlagSet("review add", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			class := fs.String("class", "", returnClassFlagHelp())
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			// Без позиционного текста замечание читается со stdin (DK-452):
			// bash разворачивает обратные кавычки внутри двойных кавычек,
			// а heredoc с кавычками у маркера передаёт такой текст дословно.
			needArgs(pos, 1, 2, "review add <ID> [\"суть замечания\"] [--class ...] (без текста читается stdin)")
			note := ""
			if len(pos) == 2 {
				note = pos[1]
			} else {
				note, err = readStdinAs("жду текст замечания: аргументом (review add <ID> \"суть\") либо на stdin через heredoc с одинарными кавычками")
				if err != nil {
					fail(err)
				}
			}
			msg, err = cmdReviewAdd(root(*dir), pos[0], note, *class, c)
		case "clean":
			fs := flag.NewFlagSet("review clean", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			newRound := fs.Bool("new-round", false, "заявить новый круг, когда сравнить с прежним вердиктом нечем")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 2, "review clean <ID> [\"пояснение\"] [--new-round]")
			note := ""
			if len(pos) == 2 {
				note = pos[1]
			}
			if nroot := noteRoot(*dir); nroot != "" {
				msg, err = cmdNoteClean(nroot, pos[0], note, c)
			} else {
				msg, err = cmdReviewCleanFrom(root(*dir), *dir, pos[0], note, *newRound, c)
			}
		case "level":
			fs := flag.NewFlagSet("review level", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 3, 3, "review level <ID> <0-3> \"причина\"")
			lvl, aerr := strconv.Atoi(pos[1])
			if aerr != nil {
				fail(fmt.Errorf("уровень %q не число, жду 0-3", pos[1]))
			}
			if nroot := noteRoot(*dir); nroot != "" {
				msg, err = cmdNoteLevel(nroot, pos[0], lvl, pos[2], c)
			} else {
				msg, err = cmdReviewLevel(root(*dir), *dir, pos[0], lvl, pos[2], c)
			}
		case "resolve":
			fs := flag.NewFlagSet("review resolve", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			reason := fs.String("reason", "", "причина отклонения (для rejected)")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 3, 3, "review resolve <ID> <N> fixed|rejected [--reason \"...\"]")
			num, aerr := strconv.Atoi(pos[1])
			if aerr != nil {
				fail(fmt.Errorf("номер замечания %q не число", pos[1]))
			}
			msg, err = cmdReviewResolve(root(*dir), pos[0], num, pos[2], *reason, c)
		case "show":
			fs := flag.NewFlagSet("review show", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review show <ID>")
			if nroot := noteRoot(*dir); nroot != "" {
				msg, err = cmdNoteShow(nroot, pos[0])
			} else {
				msg, err = cmdReviewShow(root(*dir), pos[0])
			}
		case "draft":
			fs := flag.NewFlagSet("review draft", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var p reviewDraftParams
			fs.StringVar(&p.File, "file", "", "файл, к которому идёт замечание")
			fs.IntVar(&p.Line, "line", 0, "строка файла")
			fs.StringVar(&p.Label, "label", "", "метка: issue, suggestion или итог")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 2, "review draft <ID> [\"суть\"] (без текста читается stdin)")
			text := ""
			if len(pos) == 2 {
				text = pos[1]
			} else {
				text, err = readStdinAs("жду текст замечания: аргументом (review draft <ID> \"суть\") либо на stdin через heredoc с одинарными кавычками")
				if err != nil {
					fail(err)
				}
			}
			msg, err = cmdReviewDraft(root(*dir), pos[0], text, p, c)
		case "approve", "drop":
			fs := flag.NewFlagSet("review "+args[1], flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 2, 2, "review "+args[1]+" <ID> <N>")
			num, aerr := strconv.Atoi(pos[1])
			if aerr != nil {
				fail(fmt.Errorf("номер замечания %q не число", pos[1]))
			}
			if args[1] == "approve" {
				msg, err = cmdReviewApprove(root(*dir), pos[0], num, c)
			} else {
				msg, err = cmdReviewDrop(root(*dir), pos[0], num, c)
			}
		case "publish":
			fs := flag.NewFlagSet("review publish", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review publish <ID>")
			msg, err = cmdReviewPublish(root(*dir), pos[0], c)
		case "poll":
			fs := flag.NewFlagSet("review poll", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			asJSON := fs.Bool("json", false, "машинный вердикт для сторожка")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review poll <ID> [--json]")
			msg, err = cmdReviewPoll(root(*dir), pos[0], time.Now(), "", *asJSON, c)
		case "approve-mr":
			fs := flag.NewFlagSet("review approve-mr", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			yes := fs.Bool("yes", false, "слово человека при publish = confirm")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 1, 1, "review approve-mr <ID> [--yes]")
			msg, err = cmdReviewApproveMRFrom(root(*dir), *dir, pos[0], *yes, c)
		case "stats":
			fs := flag.NewFlagSet("review stats", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var cut StatsCut
			fs.StringVar(&cut.Since, "since", "", "окно возвратов с даты, 2026-09-01")
			fs.StringVar(&cut.Goal, "goal", "", "срез по цели, ID строки-цели")
			needArgs(frame.ParseArgs(fs, args[2:]), 0, 0, "review stats [--since 2026-09-01] [--goal DK-565]")
			msg, err = cmdReviewStats(root(*dir), cut)
		default:
			fail(fmt.Errorf("неизвестная подкоманда review %q, жду level / add / clean / resolve / show / stats / draft / approve / drop / publish / poll / approve-mr", args[1]))
		}
	case "reopen":
		fs := flag.NewFlagSet("reopen", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		reason := fs.String("reason", "", "причина возврата")
		jsonOut := fs.Bool("json", false, "машинная сводка возвратов")
		var p ReopenParams
		fs.StringVar(&p.Rank, "rank", "", "разбивка ранга старой строки")
		fs.StringVar(&p.Size, "size", "", "цена старой строки")
		fs.StringVar(&p.Accept, "accept", "", "вид приёмки старой строки")
		commitFlags(fs, &p.Commit)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "reopen <ID> --reason ... | reopen stats [--json]")
		if pos[0] == "stats" {
			msg, err = cmdReopenStats(root(*dir), *jsonOut)
		} else {
			p.ID, p.Reason = pos[0], *reason
			msg, err = cmdReopen(root(*dir), p)
		}
	case "close":
		fs := flag.NewFlagSet("close", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p CloseParams
		fs.StringVar(&p.Commits, "commit", "", "хеши коммитов через запятую")
		fs.StringVar(&p.Date, "date", "", "дата закрытия, по умолчанию сегодня")
		fs.StringVar(&p.Link, "link", "", "ячейка ссылки в архиве, по умолчанию собирается сама")
		fs.BoolVar(&p.MixedCheck, "mixed-check", false, "закрыть смешанную задачу только из Check с актуальным smoke")
		commitFlags(fs, &p.Commit)
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "close <ID> [--commit ...] [--date ...]")
		p.ID = pos[0]
		msg, err = cmdClose(root(*dir), p)
	case "dep":
		if len(args) < 2 {
			fail(fmt.Errorf("жду: dep add|rm|list ..."))
		}
		switch args[1] {
		case "add", "rm":
			fs := flag.NewFlagSet("dep "+args[1], flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			var c CommitOpts
			commitFlags(fs, &c)
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 2, 2, fmt.Sprintf("dep %s <ID> <DEP-ID>", args[1]))
			p := DepParams{ID: pos[0], DepID: pos[1], Commit: c}
			if args[1] == "add" {
				msg, err = cmdDepAdd(root(*dir), p)
			} else {
				msg, err = cmdDepRm(root(*dir), p)
			}
		case "list":
			fs := flag.NewFlagSet("dep list", flag.ExitOnError)
			dir := fs.String("C", gdir, "стартовая директория")
			jsonOut := fs.Bool("json", false, "машинный вывод JSON")
			pos := frame.ParseArgs(fs, args[2:])
			needArgs(pos, 0, 1, "dep list [ID] [--json]")
			id := ""
			if len(pos) == 1 {
				id = pos[0]
			}
			if *jsonOut {
				msg, err = cmdDepListJSON(root(*dir), id)
			} else {
				msg, err = cmdDepList(root(*dir), id)
			}
		default:
			fail(fmt.Errorf("неизвестная подкоманда dep %q, жду add / rm / list", args[1]))
		}
	case "sort":
		fs := flag.NewFlagSet("sort", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var c CommitOpts
		commitFlags(fs, &c)
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "sort")
		msg, err = cmdSort(root(*dir), c)
	case "lint":
		fs := flag.NewFlagSet("lint", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "lint")
		var finds []string
		finds, err = cmdLint(root(*dir))
		if err == nil {
			if len(finds) == 0 {
				msg = "доска и архив в порядке"
			} else {
				for _, f := range finds {
					fmt.Println(f)
				}
				fmt.Fprintf(os.Stderr, "находок: %d\n", len(finds))
				logRun(1)
				os.Exit(1)
			}
		}
	case "batch":
		fs := flag.NewFlagSet("batch", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		limit := fs.Int("limit", batchDefaultLimit, "сколько задач берём в пачку")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "batch [--limit N]")
		msg, err = cmdBatch(root(*dir), *limit)
	case "slot":
		fs := flag.NewFlagSet("slot", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		limit := fs.Int("limit", batchDefaultLimit, "потолок пачки из agentctl budget")
		resource := fs.String("resource", "slot", "дефицитный ресурс: slot или quota")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "slot [--limit N] [--resource slot|quota]")
		msg, err = selectSlot(root(*dir), *dir, *limit, *resource)
	case "closable":
		fs := flag.NewFlagSet("closable", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "closable")
		msg, err = cmdClosable(root(*dir))
	case "abandoned":
		fs := flag.NewFlagSet("abandoned", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "abandoned")
		msg, err = cmdAbandoned(root(*dir))
	case "kinds":
		fs := flag.NewFlagSet("kinds", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "kinds")
		msg, err = cmdKinds(root(*dir))
	case "team":
		// Подкоманда срезается по сырой строке, флаги разбирает своя ветка:
		// общий разбор не знает --kind и --role, а переносить их наверх
		// значило бы раздуть шапку команды ради одной подкоманды.
		if len(args) < 2 {
			err = fmt.Errorf("team add <имя> | team rm <имя> | team list | team show <имя>")
			break
		}
		switch args[1] {
		case "add":
			af := flag.NewFlagSet("team add", flag.ExitOnError)
			var p TeamParams
			af.StringVar(&p.Kind, "kind", "", "вид участника: human или agent")
			af.StringVar(&p.Name, "name", "", "имя для печати, любое")
			af.StringVar(&p.Model, "model", "", "модель агентского участника, по её меткам считается профиль")
			af.StringVar(&p.Tier, "tier", "", "ярус агентского участника: mini / base / pro / max")
			af.Var((*strList)(&p.Roles), "role", "роль из exec/review/check/inspect; ключ повторяется")
			af.StringVar(&p.Channel, "channel", "", "канал человека для напоминаний, например telegram:@ivan")
			pos := frame.ParseArgs(af, args[2:])
			needArgs(pos, 1, 1, "team add <имя> --kind human|agent [--role exec] [--tier ...] [--model ...] [--channel ...]")
			msg, err = cmdTeamAdd(stage.Home(), pos[0], p)
		case "rm":
			rf := flag.NewFlagSet("team rm", flag.ExitOnError)
			pos := frame.ParseArgs(rf, args[2:])
			needArgs(pos, 1, 1, "team rm <имя>")
			msg, err = cmdTeamRm(stage.Home(), pos[0])
		case "list":
			lf := flag.NewFlagSet("team list", flag.ExitOnError)
			needArgs(frame.ParseArgs(lf, args[2:]), 0, 0, "team list")
			msg, err = cmdTeamList(stage.Home())
		case "show":
			sf := flag.NewFlagSet("team show", flag.ExitOnError)
			dir := sf.String("C", gdir, "стартовая директория")
			pos := frame.ParseArgs(sf, args[2:])
			needArgs(pos, 1, 1, "team show <имя>")
			msg, err = cmdTeamShow(root(*dir), stage.Home(), pos[0])
		default:
			err = fmt.Errorf("team не знает %q, жду add, rm, list или show", args[1])
		}
	case "remind":
		fs := flag.NewFlagSet("remind", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		var p RemindParams
		fs.StringVar(&p.To, "to", "", "участник команды, кому напомнить; по умолчанию назначенный строкой")
		fs.StringVar(&p.Note, "note", "", "свой текст напоминания; без него текст собирается из состояния строки")
		pos := frame.ParseArgs(fs, args[1:])
		needArgs(pos, 1, 1, "remind <ID> [--to имя] [--note \"...\"]")
		msg, err = cmdRemind(root(*dir), pos[0], p)
	case "pilot":
		fs := flag.NewFlagSet("pilot", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		since := fs.String("since", "", "дата начала пилота, срез окна, вид 2026-09-01")
		runs := fs.String("runs", "", "каталог записей runs вместо ~/.devkit/runs, для стендов")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "pilot --since 2026-09-01 [--runs DIR]")
		msg, err = cmdPilot(root(*dir), *since, *runs)
	case "stops":
		fs := flag.NewFlagSet("stops", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		since := fs.String("since", "", "срез окна с этой даты, вид 2026-09-01, без ключа вся история")
		runs := fs.String("runs", "", "каталог записей runs вместо ~/.devkit/runs, для стендов")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "stops [--since 2026-09-01] [--runs DIR]")
		msg, err = cmdStops(root(*dir), *since, *runs)
	case "id":
		fs := flag.NewFlagSet("id", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "id")
		msg, err = cmdID(root(*dir))
	case "catchup":
		fs := flag.NewFlagSet("catchup", flag.ExitOnError)
		dir := fs.String("C", gdir, "стартовая директория")
		hook := fs.Bool("hook", false, "режим SessionStart-хука: молчать, когда догонять нечего или дерево не боковое")
		needArgs(frame.ParseArgs(fs, args[1:]), 0, 0, "catchup [--hook]")
		msg, err = cmdCatchup(root(*dir), *hook)
	case "help":
		fmt.Print(usageText)
		return
	default:
		fmt.Fprintf(os.Stderr, "неизвестная команда %q\n\n%s", args[0], usageText)
		logRun(2)
		os.Exit(2)
	}
	tail, finishErr := cliFinishDraftLock(err == nil)
	if finishErr != nil {
		if err != nil {
			err = fmt.Errorf("%v; %w", err, finishErr)
		} else {
			err = finishErr
		}
	}
	msg += tail
	touchWork(args, err)
	if err != nil {
		fail(err)
	}
	logRun(exitCode)
	fmt.Println(msg)
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}
