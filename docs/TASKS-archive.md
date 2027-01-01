# devkit: сделано

Append-only журнал закрытых задач, растёт свободно. Файлы закрытых задач лежат
в tasks/archive/<год закрытия>/, ссылка в строке ведёт туда.

| ID | Задача | Тип | P | Закрыто | Ссылка | R | Цена | Приёмка |
|--------|--------|-----|---|---------|--------|---|------|---------|
| DK-005 | shipctl start: worktree на задачу, чтобы параллельные сессии не толкались в одном дереве | task | P2 | 2026-07-28 | [tasks/archive/2026/DK-005.md](tasks/archive/2026/DK-005.md), `0ba8a78`, `90ba4ae`, `244e295`, `ef435e9` |
| DK-006 | agentctl: выбор модели под задачу по метаданным доски для делегирования субагенту | task | P3 | 2026-07-28 | [tasks/archive/2026/DK-006.md](tasks/archive/2026/DK-006.md), `30649e4`, `2c87608`, `8f49310` |
| DK-007 | agentctl: pick --record фиксирует модель исполнения в файле задачи | task | P3 | 2026-07-29 | [tasks/archive/2026/DK-007.md](tasks/archive/2026/DK-007.md), `dda115c`, `45eeb16`, `38b17eb` |
| DK-008 | shipctl start: worktree ветвится до коммита перевода, taskctl file в нём конфликтует с main при ребейзе | bug | P3 | 2026-07-29 | [tasks/archive/2026/DK-008.md](tasks/archive/2026/DK-008.md), `a45ed6f` |
| DK-001 | taskctl: машинно-читаемые зависимости blocks/blocked-by и lint инварианта зависимости | task | P3 | 2026-07-29 | [tasks/archive/2026/DK-001.md](tasks/archive/2026/DK-001.md), `94a6a88`, `16535eb`, `679e536`, `11bdd96` |
| DK-003 | regcheck: проверка инлайновых тестов, когда правка и тест в одном файле | task | P3 | 2026-07-29 | [tasks/archive/2026/DK-003.md](tasks/archive/2026/DK-003.md) |
| DK-002 | devkitctl: сводка по журналу запусков .devkit/log (частота команд, доля ошибок) | task | P3 | 2026-07-29 | [tasks/archive/2026/DK-002.md](tasks/archive/2026/DK-002.md), `e6bf0db`, `a774fa4` |
| DK-004 | devkitctl doctor и shipctl merge: предупреждение про autonomous = true при пустом deploy | task | P3 | 2026-07-29 | [tasks/archive/2026/DK-004.md](tasks/archive/2026/DK-004.md), `681d6a5`, `2b58b7d`, `ace06d1`, `edbd4ee` |
| DK-010 | LLD: квотный корректор вердикта pick при недоступном остатке лимитов подписки | LLD | P3 | 2026-07-30 | [tasks/archive/2026/DK-010.md](tasks/archive/2026/DK-010.md), `6a477ce`, `920c84e`, `e3b52d9`, `80814ac`, `2439e0c`, `eda0598` |
| DK-009 | agentctl: fable-ярус маппинга (LLD по цене, сложный код) и доменный override модели | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-009.md](tasks/archive/2026/DK-009.md), `63ae6b6`, `d7cd632`, `95ae063`, `e5de270` |
| DK-013 | agentctl: opus по умолчанию, sonnet без размышлений, haiku только атомарное | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-013.md](tasks/archive/2026/DK-013.md), `0839d84`, `81454f5`, `f394dab` |
| DK-011 | agentctl: effort в вердикте pick и применение через определения субагентов | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-011.md](tasks/archive/2026/DK-011.md), `8779e88`, `4efe090`, `073a9ce`, `7c9e604`, `7471172`, `790c2b0` |
| DK-014 | agentctl: effort в вердикте pick отвязать от модели, считать по неопределённости | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-014.md](tasks/archive/2026/DK-014.md), `be4f083`, `7ccc876`, `752a1f8`, `e11119d`, `96f4194`, `410660a` |
| DK-015 | agentctl: сдвиг лестницы моделей в pick (M к opus, sonnet не ниже high) | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-015.md](tasks/archive/2026/DK-015.md), `82a3d40`, `2f0b51b`, `297de3a` |
| DK-012 | agentctl: квотный корректор вердикта pick по снимку /usage | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-012.md](tasks/archive/2026/DK-012.md), `aed6910`, `4415d3e`, `f184092` |
| DK-016 | agentctl: уборка после DK-015 (pick без вызовов, пробелы тестов, README) | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-016.md](tasks/archive/2026/DK-016.md), `c7b316a`, `ace2a8b` |
| DK-017 | agentctl: совет отложить до сброса для любого сдвига вниз с цены M и выше | task | P3 | 2026-07-30 | [tasks/archive/2026/DK-017.md](tasks/archive/2026/DK-017.md), `3a17a32`, `2b54873`, `625c1fc`, `2cde743` |
| DK-022 | agentctl: панель /usage сменила бакет opus на fable, парсер и лестница трат | task | P2 | 2026-07-30 | [tasks/archive/2026/DK-022.md](tasks/archive/2026/DK-022.md), `1f4de4b`, `270cbc7`, `001c3ce`, `65f7810`, `3b4000c`, `e5a5b99` |
| DK-020 | devkitctl doctor закрывает машинный контур, а не только проектный | task | P3 | 2026-07-31 | [tasks/archive/2026/DK-020.md](tasks/archive/2026/DK-020.md), `48f9ffc`, `5c41d36`, `4a75e10`, `3878952`, `03cfb5b`, `7b45cff`, `47e1d80` |
| DK-023 | выбор модели ревьювера тоже через pick, а не на глаз | task | P3 | 2026-07-31 | [tasks/archive/2026/DK-023.md](tasks/archive/2026/DK-023.md), `9fb6f55`, `8d65628`, `fa177bb`, `0bae361`, `edbadc6`, `27f70cf`, `52400cb` |
| DK-030 | обоснования из правил в README утилит, в правилах императив | task | P3 | 2026-07-31 | [tasks/archive/2026/DK-030.md](tasks/archive/2026/DK-030.md), `fb7366a`, `990628a`, `78ca896` |
| DK-019 | agentctl: снимок квоты обновляется сам, отсутствие снимка не молчит | task | P3 | 2026-07-31 | [tasks/archive/2026/DK-019.md](tasks/archive/2026/DK-019.md), `6c949ce`, `c12cc35`, `9e4b8d9`, `806f25a`, `9e02705` |
| DK-026 | doctor всегда красный на самом devkit: ссылки в архиве задач ведут мимо | bug | P3 | 2026-08-01 | [tasks/archive/2026/DK-026.md](tasks/archive/2026/DK-026.md), `b7cf586`, `279a37d`, `c6d3154`, `7322161`, `44ffb02`, `2c055e1`, `d54d77a`, `1233c43`, `41a8bd2` |
| DK-034 | уведомления, когда сессия ждёт действия или субагент закончил работу | task | P3 | 2026-08-01 | [tasks/archive/2026/DK-034.md](tasks/archive/2026/DK-034.md) |
| DK-047 | клик по уведомлению переключает в окно сессии: отправитель terminal-notifier на macOS | task | P3 | 2026-08-01 | [tasks/archive/2026/DK-047.md](tasks/archive/2026/DK-047.md), `afc0397`, `b5c7441`, `e9594c2`, `9b4e355`, `1b06137` |
| DK-033 | LLD: devkit как универсальный кит для любых ИИ-агентов | LLD | P3 | 2026-08-01 | [tasks/archive/2026/DK-033.md](tasks/archive/2026/DK-033.md), `b1b0538`, `ca0d42c`, `c78d918`, `18dd9e1` |
| DK-055 | Ревью бага идёт по пути от симптома к правке: звено вне диффа обосновывается вслух, сценарий проверки начинается с воспроизведения бага | task | P2 | 2026-08-01 | [tasks/archive/2026/DK-055.md](tasks/archive/2026/DK-055.md), `b7d085e`, `136eb94`, `2d5d724`, `ae5be88` |
| DK-058 | devkitctl doctor --fix не перекладывает разошедшееся определение агента, только называет cp: правка промптов не доезжает на машину сама | bug | P2 | 2026-08-01 | [tasks/archive/2026/DK-058.md](tasks/archive/2026/DK-058.md), `0fd9d0f` |
| DK-059 | клик по уведомлению подменяет активное окно VS Code деревом задачи | bug | P1 | 2026-08-01 | [tasks/archive/2026/DK-059.md](tasks/archive/2026/DK-059.md), `f6b3038`, `92983cc` |
| DK-036 | профиль харнеса и слои конфигурации: claude-code.toml описывает сегодняшнее поведение | task | P3 | 2026-08-01 | [tasks/archive/2026/DK-036.md](tasks/archive/2026/DK-036.md), `4228775`, `bc7d086`, `8687e43`, `0c655e4`, `c121427` |
| DK-048 | LLD: диспетчер пачки задач, параллельное исполнение независимых задач бэклога | LLD | P3 | 2026-08-01 | [tasks/archive/2026/DK-048.md](tasks/archive/2026/DK-048.md), `2047c4e`, `32f066a`, `0c6c008` |
| DK-037 | ярусы mini/base/pro/max в agentctl, третья строка вердикта tier | task | P3 | 2026-08-01 | [tasks/archive/2026/DK-037.md](tasks/archive/2026/DK-037.md), `4e52b0a`, `edb4a80`, `c26a92b`, `301a373` |
| DK-038 | снимок остатка по харнесам: директория quota/, бакеты ярусами, сменный съёмщик | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-038.md](tasks/archive/2026/DK-038.md), `bab801c`, `cefc245`, `9368262`, `5578b4f`, `d205861`, `a978e96` |
| DK-060 | CI-шаг проверки символов всегда красный: он ловит чужой вывод панели в agentctl/testdata | bug | P2 | 2026-08-02 | [tasks/archive/2026/DK-060.md](tasks/archive/2026/DK-060.md), `ca754bc` |
| DK-061 | клик по уведомлению открывает лишнее окно worktree вместо окна сессии | bug | P2 | 2026-08-01 | [tasks/archive/2026/DK-061.md](tasks/archive/2026/DK-061.md), `9d5f21c`, `2e81b3f`, `20fea02` |
| DK-039 | генерация файлов правил: AGENTS.md источник, тонкий CLAUDE.md, вклейка с маркерами | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-039.md](tasks/archive/2026/DK-039.md), `2348855`, `969ddd0`, `e761d82`, `095d28d`, `efc6778`, `a90f96b`, `3e4ee90`, `11da9e7` |
| DK-062 | уведомления по важности: громкий повод против фонового, событие Stop | task | P2 | 2026-08-02 | [tasks/archive/2026/DK-062.md](tasks/archive/2026/DK-062.md), `b45b082`, `7b5baa2`, `a1cc8b8`, `4211c2f`, `0ed5d9c`, `59f2af0` |
| DK-063 | громкие уведомления из taskctl и shipctl: Check, блокер, провал выката | task | P2 | 2026-08-02 | [tasks/archive/2026/DK-063.md](tasks/archive/2026/DK-063.md), `f6260c6`, `285db59`, `2e4815a`, `563c153`, `a1341e0`, `e192296`, `32a6806`, `44d15ce`, `b8a585b`, `24442a0` |
| DK-064 | конец хода зовёт по фокусу окна, а не по длительности | bug | P2 | 2026-08-02 | [tasks/archive/2026/DK-064.md](tasks/archive/2026/DK-064.md), `d5163fa`, `da0f914`, `54e319c`, `f63ebf3` |
| DK-065 | Факт выката хранится строкой задачи, а не выводится поиском ID в сабджекте | task | P2 | 2026-08-02 | [tasks/archive/2026/DK-065.md](tasks/archive/2026/DK-065.md), `2abe87f`, `0b40648`, `b48cf39`, `862c35a`, `213e669` |
| DK-050 | taskctl batch: отбор кандидатов пачки | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-050.md](tasks/archive/2026/DK-050.md) |
| DK-066 | Два исхода проверки: провал выката и приёмка с замечаниями, непроверенный выкат виден после возврата в работу | task | P2 | 2026-08-02 | [tasks/archive/2026/DK-066.md](tasks/archive/2026/DK-066.md), `2687f6a`, `7b14f71`, `2c63074`, `8c50d27`, `f7f8b9b`, `9b710f3`, `6340051`, `a5e3d01`, `9b098f2` |
| DK-051 | agentctl budget: размер пачки из остатка лимитов | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-051.md](tasks/archive/2026/DK-051.md), `f3b2ed9`, `1206bde`, `c3dbadf`, `bf2d51f` |
| DK-052 | taskctl: рубеж доски из worktree и идемпотентный file | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-052.md](tasks/archive/2026/DK-052.md) |
| DK-053 | shipctl: замок конвейера, тесты из конфига, бескодовая задача поезда | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-053.md](tasks/archive/2026/DK-053.md), `fd8fbb5`, `a28072f`, `3c1f620`, `4df298c`, `74407f0`, `9a6347b`, `baf5880` |
| DK-054 | скилл board-batch, раскладка скиллов и ключ test в devkitctl | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-054.md](tasks/archive/2026/DK-054.md), `cb0e0e6`, `0a5d36d`, `e3e3b67`, `49f61aa`, `ab08c3e` |
| DK-073 | taskctl draft и скилл board-groom: черновик задачи мимо доски, оформление отдельным шагом | task | P3 | 2026-08-02 | [tasks/archive/2026/DK-073.md](tasks/archive/2026/DK-073.md), `ca93d9f`, `9116c77`, `055963e`, `fbb4186`, `c900741`, `aa12aac`, `6e7a806`, `d8122ba` |
| DK-075 | doctor --fix дописывает недостающие ключи в готовый deploy.local, а не только в болванку new | task | P2 | 2026-08-02 | [tasks/archive/2026/DK-075.md](tasks/archive/2026/DK-075.md), `0319a35`, `aa29e7c`, `9b71773`, `8a97a1b`, `54b5678`, `6928c06`, `df394a1`, `6032e61`, `715de25`, `f7787d0`, `edf8064`, `995fc04`, `cabab72`, `f305ed5`, `8f79fcb` |
| DK-072 | devkitctl/test.sh без бита x, локальный прогон как в доке падает | bug | P3 | 2026-08-03 | [tasks/archive/2026/DK-072.md](tasks/archive/2026/DK-072.md), `96bfa53`, `633984e`, `91756b6`, `dbaba62`, `fce6d1b`, `28d56b9`, `0bce14f`, `7e55e7d` |
| DK-056 | Неопределённость в RANKING.md растёт от пересекаемых границ: правка через процессы и языки (сервер плюс клиент, JNI, UI) это минимум 3 | task | P3 | 2026-08-03 | [tasks/archive/2026/DK-056.md](tasks/archive/2026/DK-056.md), `31bdcee`, `09c0f59`, `78a5d65`, `42d2204` |
| DK-018 | agentctl: строка --record всегда несёт состояние квоты, а не только сдвиг | task | P3 | 2026-08-03 | [tasks/archive/2026/DK-018.md](tasks/archive/2026/DK-018.md), `81f30e5`, `77f216a`, `2678e1c`, `4f81ac9` |
| DK-041 | хуки: разбор входа по имени протокола, следы ходовых ассистентов в check-commit | task | P3 | 2026-08-03 | [tasks/archive/2026/DK-041.md](tasks/archive/2026/DK-041.md), `eeb510b`, `8f9b244`, `4464ee4`, `117c74c`, `3b891b9`, `21012d7` |
| DK-070 | mergedShas читает файл задачи построчно и не знает про ограждённые блоки: процитированный раздел «Выкат» становится настоящей записью | bug | P3 | 2026-08-03 | [tasks/archive/2026/DK-070.md](tasks/archive/2026/DK-070.md), `62981fd`, `71e8cac`, `6e3de24`, `76d4150`, `38c639f`, `b7a937f`, `b8d8e72`, `3b2271b`, `aefcf6d`, `337e4c7`, `c21cb82`, `e8d02f9` |
| DK-069 | Уведомитель шумит из песочницы: живой баннер на taskctl move во временном репозитории | bug | P2 | 2026-08-03 | [tasks/archive/2026/DK-069.md](tasks/archive/2026/DK-069.md), `591d1d1`, `09bde0d`, `f6abf28`, `6c6a4a3`, `90a6504`, `dedb608`, `6c45d6b` |
| DK-074 | Корпоративный контур: конвейер devkit поверх внешнего трекера без следов ИИ | LLD | P2 | 2026-08-03 | [tasks/archive/2026/DK-074.md](tasks/archive/2026/DK-074.md), `8263bca`, `65cc22f`, `1bd0ecd`, `b6a0b3d`, `0e42d07`, `db10288`, `000bb2d` |
| DK-079 | Автономный цикл разработки: цель, лимит трат и самоперезапуск | LLD | P2 | 2026-08-03 | [tasks/archive/2026/DK-079.md](tasks/archive/2026/DK-079.md), `e3b2e60`, `ae1d98a`, `23ffa47`, `4a1a02b`, `a7a2fd8`, `d4a579c`, `8c67796`, `e4325c5`, `6e757a7` |
| DK-094 | скилл goal-loop, вход постановки: разделы файла цели, строка XL на доске, бюджет диалогом | task | P2 | 2026-08-03 | [tasks/archive/2026/DK-094.md](tasks/archive/2026/DK-094.md), `bb2f3ab`, `a948df0`, `b92be40`, `72ba2ec`, `1d4a62b` |
| DK-093 | agentctl: гейт бюджета цели (spend) и потолок яруса в pick (--goal) | task | P2 | 2026-08-03 | [tasks/archive/2026/DK-093.md](tasks/archive/2026/DK-093.md), `56bbe02`, `f6d6629`, `b0c7278`, `6c61f88` |
| DK-097 | скилл live-core: порог, канал через порядок devkit, границы | task | P3 | 2026-08-03 | [tasks/archive/2026/DK-097.md](tasks/archive/2026/DK-097.md), `3a684e9`, `d20d8b5`, `7e90c04`, `803859f`, `b559b2f`, `ddf9657`, `e124da5` |
| DK-068 | Развести Blocked и зависимость [после ...]: внешнее обстоятельство против своей же задачи | task | P3 | 2026-08-03 | [tasks/archive/2026/DK-068.md](tasks/archive/2026/DK-068.md), `e908d94`, `0507484`, `fc5a13e`, `046892e`, `e9cd6c7`, `1a8ef87`, `d1329e7`, `a099336`, `62035d2`, `ce9403c`, `655f7cd`, `71747ee` |
| DK-067 | taskctl list: чего ждёт задача в Check и сколько строка лежит без движения | task | P3 | 2026-08-04 | [tasks/archive/2026/DK-067.md](tasks/archive/2026/DK-067.md), `7bf2236`, `6dcfde8`, `eee65d6`, `ed8cba8`, `39c7013`, `e30d52e`, `e5720a8`, `6f95cf5`, `77c25e1`, `b00b245` |
| DK-095 | скилл goal-loop, виток: чтение состояния, нарезка, конвейер задачи, журнал, маркеры | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-095.md](tasks/archive/2026/DK-095.md), `0460c36`, `62ea849`, `653e102` |
| DK-096 | оболочка goal-run: tmux-цикл витков, замок, защита от воронки, уведомления | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-096.md](tasks/archive/2026/DK-096.md), `27f1f59`, `530738a`, `ba35c59`, `6eb8846` |
| DK-100 | Дерево контекста: тонкий резидентный корень, правила скиллами и хуками | LLD | P2 | 2026-08-04 | [tasks/archive/2026/DK-100.md](tasks/archive/2026/DK-100.md) |
| DK-103 | Ось скиллов в профиле харнеса, глубина правил в генераторе | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-103.md](tasks/archive/2026/DK-103.md) |
| DK-102 | obeycheck: стенд послушания, сценарии, две раскладки, прогон на временном HOME | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-102.md](tasks/archive/2026/DK-102.md) |
| DK-110 | devkitctl weigh: живой замер резидента headless-прогоном и сверка с расчётом doctor | task | P3 | 2026-08-04 | [tasks/archive/2026/DK-110.md](tasks/archive/2026/DK-110.md) |
| DK-104 | RULES.core.md и RULES.board.core.md: разрез ядра под стенд | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-104.md](tasks/archive/2026/DK-104.md) |
| DK-107 | Тонкая глобальная точка правил в doctor/setup | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-107.md](tasks/archive/2026/DK-107.md) |
| DK-113 | Права headless-витков цели: allowlist машинного контура через doctor и предполётная проверка goal-run | task | P1 | 2026-08-04 | [tasks/archive/2026/DK-113.md](tasks/archive/2026/DK-113.md) |
| DK-106 | Хуки вместо прозы: разбор в текстах находок, тесты в pre-commit, pre-push на запрет пуша | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-106.md](tasks/archive/2026/DK-106.md) |
| DK-105 | Правила скиллами: board-task, board-ship, test-standard | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-105.md](tasks/archive/2026/DK-105.md) |
| DK-029 | бюджет на резидентную часть правил, порог в devkitctl doctor | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-029.md](tasks/archive/2026/DK-029.md) |
| DK-118 | Тело скилла goal-loop вдвое выше порога DK-029: резать надвое или пересматривать порог | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-118.md](tasks/archive/2026/DK-118.md) |
| DK-108 | devkitctl stats --context: куда ушёл объём сессии и перезаписи префикса | task | P3 | 2026-08-04 | [tasks/archive/2026/DK-108.md](tasks/archive/2026/DK-108.md) |
| DK-109 | Цель: тонкий резидент по DK-100, минус 65% контекста правил | task | P2 | 2026-08-04 | [tasks/archive/2026/DK-109.md](tasks/archive/2026/DK-109.md) |
| DK-081 | Редирект корня в боковую директорию и признак корп-контура | task | P3 | 2026-08-04 | [tasks/archive/2026/DK-081.md](tasks/archive/2026/DK-081.md) |
| DK-082 | trackctl: адаптер трекера, конфиг контура, маппинг статусов | task | P3 | 2026-08-05 | [tasks/archive/2026/DK-082.md](tasks/archive/2026/DK-082.md) |
| DK-086 | Хуки корп-контура: обёртка чужих хуков и рубеж следов devkit | task | P3 | 2026-08-05 | [tasks/archive/2026/DK-086.md](tasks/archive/2026/DK-086.md) |
| DK-121 | Уведомление конца хода: в баннере видно задачу и завершённый шаг | task | P2 | 2026-08-05 | [tasks/archive/2026/DK-121.md](tasks/archive/2026/DK-121.md), `c9ac2d5`, `a7dc1a9` |
| DK-084 | trackctl submit: ворклоги по фактам, эстимейт, pull-синхронизация | task | P3 | 2026-08-05 | [tasks/archive/2026/DK-084.md](tasks/archive/2026/DK-084.md) |
| DK-085 | devkitctl: подключение корп-проекта и диагностика следов | task | P3 | 2026-08-05 | [tasks/archive/2026/DK-085.md](tasks/archive/2026/DK-085.md) |
| DK-087 | shipctl: ветка по ключу тикета, отказ слияния в корп-контуре | task | P3 | 2026-08-05 | [tasks/archive/2026/DK-087.md](tasks/archive/2026/DK-087.md) |
| DK-083 | Адаптер jira: REST-операции и образцы ответов API | task | P3 | 2026-08-05 | [tasks/archive/2026/DK-083.md](tasks/archive/2026/DK-083.md) |
| DK-124 | Рубеж следов бьёт по ключу тикета: коммит по конвенции компании не проходит | bug | P1 | 2026-08-05 | [tasks/archive/2026/DK-124.md](tasks/archive/2026/DK-124.md) |
| DK-111 | Цель: корп-контур по DK-074, конвейер поверх внешнего трекера | task | P3 | 2026-08-05 | [tasks/archive/2026/DK-111.md](tasks/archive/2026/DK-111.md) |
| DK-125 | Инструкция подключения проекта: два сценария, обычный и корп, без раскладки на пользователя | task | P2 | 2026-08-05 | [tasks/archive/2026/DK-125.md](tasks/archive/2026/DK-125.md) |
| DK-129 | LLD: организация груминга черновиков, критерий готовности и режимы захода | LLD | P2 | 2026-08-05 | [tasks/archive/2026/DK-129.md](tasks/archive/2026/DK-129.md), `23d7609`, `bd36f38`, `c4eb101`, `da849cc`, `67aca37` |
| DK-132 | taskctl: исходы разбора черновика, команды defer, attach и drop | task | P2 | 2026-08-05 | [tasks/archive/2026/DK-132.md](tasks/archive/2026/DK-132.md), `865f505`, `e2d9db7`, `5128c1d`, `b81f802`, `5825ef3`, `3efc9d5`, `b6b8fdd` |
| DK-130 | board-groom: исследование черновика до оформления, режимы захода и тест скилла | task | P2 | 2026-08-05 | [tasks/archive/2026/DK-130.md](tasks/archive/2026/DK-130.md), `baf71e4`, `5ba26dd`, `f266d5b` |
| DK-131 | Разбор накопителя черновиков devkit доработанным board-groom | task | P2 | 2026-08-05 | [tasks/archive/2026/DK-131.md](tasks/archive/2026/DK-131.md) |
| DK-139 | LLD: раскладка каталогов devkit и правило выбора языка инструмента | LLD | P2 | 2026-08-05 | [tasks/archive/2026/DK-139.md](tasks/archive/2026/DK-139.md) |
| DK-128 | Цель: груминг черновиков доски с критерием готовности и разбором пачкой | task | P2 | 2026-08-05 | [tasks/archive/2026/DK-128.md](tasks/archive/2026/DK-128.md) |
| DK-140 | переезд файлов devkit по новой раскладке с починкой путей на машинах | task | P2 | 2026-08-05 | [tasks/archive/2026/DK-140.md](tasks/archive/2026/DK-140.md) |
| DK-141 | раннер тестов devkitctl на python вместо devkitctl/test.sh | task | P3 | 2026-08-06 | [tasks/archive/2026/DK-141.md](tasks/archive/2026/DK-141.md) |
| DK-142 | раннер тестов хуков на python вместо hooks/test.sh | task | P3 | 2026-08-06 | [tasks/archive/2026/DK-142.md](tasks/archive/2026/DK-142.md) |
| DK-143 | остаток sh по правилу выбора языка: раннеры скиллов и мелочь | task | P3 | 2026-08-06 | [tasks/archive/2026/DK-143.md](tasks/archive/2026/DK-143.md) |
| DK-144 | devkitctl doctor ловит файл не по правилу раскладки | task | P3 | 2026-08-06 | [tasks/archive/2026/DK-144.md](tasks/archive/2026/DK-144.md) |
| DK-135 | Цель: раскладка devkit по местам и правило выбора языка инструмента | task | P2 | 2026-08-06 | [tasks/archive/2026/DK-135.md](tasks/archive/2026/DK-135.md) |
| DK-149 | LLD: чем доставляются готовые бинари devkit и откуда бинарь знает свою версию | LLD | P2 | 2026-08-06 | [tasks/archive/2026/DK-149.md](tasks/archive/2026/DK-149.md) |
| DK-150 | Бинари называют свой коммит, а собирает их релизная автоматика на macos и linux | task | P2 | 2026-08-06 | [tasks/archive/2026/DK-150.md](tasks/archive/2026/DK-150.md) |
| DK-151 | Установка и обновление devkit на чистой машине без сборки из исходников | task | P2 | 2026-08-06 | [tasks/archive/2026/DK-151.md](tasks/archive/2026/DK-151.md) |
| DK-152 | doctor сверяет версии всех устанавливаемых бинарей, а не mtime четырёх | task | P2 | 2026-08-06 | [tasks/archive/2026/DK-152.md](tasks/archive/2026/DK-152.md) |
| DK-155 | update не обновляется, пока в origin двигается служебный тег deployed | bug | P1 | 2026-08-06 | [tasks/archive/2026/DK-155.md](tasks/archive/2026/DK-155.md) |
| DK-157 | Лог установки говорит по-человечески, а окружение доезжает без ручных brew | task | P2 | 2026-08-06 | [tasks/archive/2026/DK-157.md](tasks/archive/2026/DK-157.md) |
| DK-160 | doctor из каталога проектов ползёт по чужим репозиториям и печатает сотни ложных находок | bug | P2 | 2026-08-07 | [tasks/archive/2026/DK-160.md](tasks/archive/2026/DK-160.md) |
| DK-163 | doctor на машине потребителя требует обвязку разработчика devkit | bug | P2 | 2026-08-07 | [tasks/archive/2026/DK-163.md](tasks/archive/2026/DK-163.md) |
| DK-127 | Генератор правил переписывает CLAUDE.md чужого чекаута абсолютными путями временного devkit | bug | P1 | 2026-08-07 | [tasks/archive/2026/DK-127.md](tasks/archive/2026/DK-127.md), `d91face`, `e00247d`, `f43f245`, `b9e6a7d`, `141672d`, `58d4ada`, `15ff887` |
| DK-164 | второе обновление на машине потребителя отказывает: отставший origin/main выдаёт тег за неотправленную работу | bug | P1 | 2026-08-07 | [tasks/archive/2026/DK-164.md](tasks/archive/2026/DK-164.md) |
| DK-138 | Цель: devkit ставится на чистую машину без сборки из исходников | task | P2 | 2026-08-07 | [tasks/archive/2026/DK-138.md](tasks/archive/2026/DK-138.md) |
| DK-154 | shipctl: вставший deploy проваливается по пределу, ожидание фона через Monitor | task | P2 | 2026-08-07 | [tasks/archive/2026/DK-154.md](tasks/archive/2026/DK-154.md) |
| DK-153 | Сторожок цикла цели: простой дольше порога зовёт громко | task | P1 | 2026-08-07 | [tasks/archive/2026/DK-153.md](tasks/archive/2026/DK-153.md) |
| DK-169 | goal-run: стоп без вердикта перезапускает виток, попытки ограничены, продолжение одной командой | task | P2 | 2026-08-07 | [tasks/archive/2026/DK-169.md](tasks/archive/2026/DK-169.md) |
| DK-156 | Цель: автономный цикл не стоит молча и переживает обрывы | task | P1 | 2026-08-07 | [tasks/archive/2026/DK-156.md](tasks/archive/2026/DK-156.md) |
| DK-174 | Скилл командной работы над одним проектом: захват задачи и разбор столкновений | task | P2 | 2026-08-07 | [tasks/archive/2026/DK-174.md](tasks/archive/2026/DK-174.md) |
| DK-175 | Запускатор vscode с конфигом z.ai: своё окно на второй подписке и dry-run окружения | task | P2 | 2026-08-08 | [tasks/archive/2026/DK-175.md](tasks/archive/2026/DK-175.md) |
| DK-090 | Вторая подписка ступенью лестницы: ярус разворачивается в чужой харнес | LLD | P2 | 2026-08-08 | [tasks/archive/2026/DK-090.md](tasks/archive/2026/DK-090.md) |
| DK-177 | Назначение яруса в машинном слое: строка via и запись про подписку | task | P2 | 2026-08-08 | [tasks/archive/2026/DK-177.md](tasks/archive/2026/DK-177.md) |
| DK-179 | Раскладка машинного контура по профилям включённых харнесов | task | P2 | 2026-08-08 | [tasks/archive/2026/DK-179.md](tasks/archive/2026/DK-179.md) |
| DK-040 | agentctl run: делегирование native/cli/none с ограничителем вложенности | task | P2 | 2026-08-08 | [tasks/archive/2026/DK-040.md](tasks/archive/2026/DK-040.md) |
| DK-173 | Проза агентов в задачах и доке тяжело читается человеком | LLD | P2 | 2026-08-08 | [tasks/archive/2026/DK-173.md](tasks/archive/2026/DK-173.md), `505aefe`, `00f5e8e`, `3d6ee13`, `33ac83b` |
| DK-178 | agentctl run отдаёт работу харнесу назначения: каталог и окружение подпроцесса | task | P2 | 2026-08-08 | [tasks/archive/2026/DK-178.md](tasks/archive/2026/DK-178.md) |
| DK-180 | Профиль glm-code и живой прогон конвейера на второй подписке | task | P2 | 2026-08-08 | [tasks/archive/2026/DK-180.md](tasks/archive/2026/DK-180.md) |
| DK-189 | Секция харнеса без ярусов глушит предложение маппинга из профиля | bug | P2 | 2026-08-08 | [tasks/archive/2026/DK-189.md](tasks/archive/2026/DK-189.md), `833d2c4`, `b159859`, `081bdd6`, `d47f9bf` |
| DK-190 | doctor: вес резидента и импорты правил подключённого проекта | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-190.md](tasks/archive/2026/DK-190.md), `e403b10`, `0d8ab51`, `f76f9b1`, `6dbcf5a`, `8eab34b` |
| DK-192 | Слияние из окна запускатора убивает окно: копия на окно вместо копии на задачу | bug | P2 | 2026-08-09 | [tasks/archive/2026/DK-192.md](tasks/archive/2026/DK-192.md), `a079a04`, `fffedf8`, `0f5e3c2`, `76a211b`, `8b88c11`, `37025fe` |
| DK-171 | Цель: подписка z.ai в конвейере: гетерогенная лестница, запускатор vscode, скилл командной работы | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-171.md](tasks/archive/2026/DK-171.md) |
| DK-193 | LLD: доставка правил devkit в сессии подключённых проектов | LLD | P2 | 2026-08-09 | [tasks/archive/2026/DK-193.md](tasks/archive/2026/DK-193.md), `b2249d3`, `a2cb6aa`, `bd67ff2`, `ca3bff3`, `46aebad`, `87dceaf` |
| DK-204 | Доставка правил через .devkit: ссылки и тонкий файл в devkitctl | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-204.md](tasks/archive/2026/DK-204.md) |
| DK-205 | Доставка правил через .devkit: ссылки в дереве задачи от shipctl start | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-205.md](tasks/archive/2026/DK-205.md) |
| DK-191 | taskctl/shipctl: команда перехода печатает следующий шаг конвейера | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-191.md](tasks/archive/2026/DK-191.md) |
| DK-117 | Первый виток цели идёт в чате, а ход фоновых витков виден до их завершения | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-117.md](tasks/archive/2026/DK-117.md) |
| DK-212 | Ворота перехода в Check: сценарий в файле задачи и слитая ветка | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-212.md](tasks/archive/2026/DK-212.md) |
| DK-213 | Хук check-commit: ID задачи в коммите на main проекта с доской | task | P2 | 2026-08-09 | [tasks/archive/2026/DK-213.md](tasks/archive/2026/DK-213.md) |
| DK-089 | Выбор модели опирается на недельный лимит, расход которого описан в профиле неверно | bug | P2 | 2026-08-09 | [tasks/archive/2026/DK-089.md](tasks/archive/2026/DK-089.md) |
| DK-214 | Копия окна второй подписки едет за main сама | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-214.md](tasks/archive/2026/DK-214.md) |
| DK-215 | LLD дашборда: границы сервер-клиент, API, аутентификация, раскладка кода | LLD | P2 | 2026-08-10 | [tasks/archive/2026/DK-215.md](tasks/archive/2026/DK-215.md) |
| DK-216 | Экраны дашборда в Claude Design: телефон и ноутбук | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-216.md](tasks/archive/2026/DK-216.md) |
| DK-226 | secretctl: имена агенту, значение в подпроцесс через два бэкенда | task | P1 | 2026-08-10 | [tasks/archive/2026/DK-226.md](tasks/archive/2026/DK-226.md), `0ee4a9e`, `58b0ea0`, `c6d595e` |
| DK-217 | Каркас дашборда: сервер с аутентификацией и доска проектов на чтение | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-217.md](tasks/archive/2026/DK-217.md) |
| DK-165 | Исполнитель возвращает работу незакоммиченной, ожидая фоновый прогон | bug | P2 | 2026-08-10 | [tasks/archive/2026/DK-165.md](tasks/archive/2026/DK-165.md) |
| DK-218 | Запуск и стоп задачи и цели с дашборда | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-218.md](tasks/archive/2026/DK-218.md) |
| DK-119 | Коммит доски, собранный руками, отбивает pre-push | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-119.md](tasks/archive/2026/DK-119.md) |
| DK-219 | Живой статус агента в дашборде: журнал витка, транскрипт, tmux | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-219.md](tasks/archive/2026/DK-219.md) |
| DK-220 | Переписка с агентом через состояние цели | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-220.md](tasks/archive/2026/DK-220.md) |
| DK-229 | settings.json: allow без литеральных токенов, копии прочь, находка doctor | task | P1 | 2026-08-10 | [tasks/archive/2026/DK-229.md](tasks/archive/2026/DK-229.md), `1712cbf`, `6451734`, `c0882cc`, `671f858` |
| DK-221 | Правка задачи и цели с дашборда, зависимости в обе стороны | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-221.md](tasks/archive/2026/DK-221.md) |
| DK-126 | hook_events падает traceback на структурно необычном hooks-JSON | bug | P2 | 2026-08-10 | [tasks/archive/2026/DK-126.md](tasks/archive/2026/DK-126.md), `982e67d`, `ff82475`, `1b0b3b5` |
| DK-228 | Рубеж чтения секретов: permissions.deny и PreToolUse-хук на Bash | task | P1 | 2026-08-10 | [tasks/archive/2026/DK-228.md](tasks/archive/2026/DK-228.md), `6a73980`, `be786fc`, `1ac22b3`, `4d586a4` |
| DK-222 | Лента уведомлений дашборда и smoke агентской части DoD | task | P2 | 2026-08-10 | [tasks/archive/2026/DK-222.md](tasks/archive/2026/DK-222.md) |
| DK-099 | taskctl: разбор аргументов подкоманд молча теряет данные (позиционный после флага, имя несуществующей подкоманды) | bug | P2 | 2026-08-10 | [tasks/archive/2026/DK-099.md](tasks/archive/2026/DK-099.md), `9b44437`, `7b4e34c`, `474e653` |
| DK-223 | Заход извне и проверка дашборда с телефона | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-223.md](tasks/archive/2026/DK-223.md) |
| DK-244 | Экран задачи дашборда: единая кнопка сохранения, валидация слагаемых по типу, спокойное живое обновление | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-244.md](tasks/archive/2026/DK-244.md) |
| DK-242 | Экраны дашборда открываются секунды: профилировать и убрать ожидание из стартовой и карточки задачи | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-242.md](tasks/archive/2026/DK-242.md) |
| DK-243 | Доска дашборда: действия со строки, ранг тултипом, дата статуса вместо возраста, кнопка на главную | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-243.md](tasks/archive/2026/DK-243.md) |
| DK-245 | Заведение задачи и черновика с дашборда | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-245.md](tasks/archive/2026/DK-245.md) |
| DK-246 | Лента уведомлений входом с колокольчика, а не пунктом меню | task | P3 | 2026-08-11 | [tasks/archive/2026/DK-246.md](tasks/archive/2026/DK-246.md) |
| DK-134 | taskctl: -m съедает следующий флаг как сообщение, пуш молча пропадает | bug | P2 | 2026-08-11 | [tasks/archive/2026/DK-134.md](tasks/archive/2026/DK-134.md) |
| DK-227 | Значения секретов переезжают из access.local.md в secretctl | task | P1 | 2026-08-11 | [tasks/archive/2026/DK-227.md](tasks/archive/2026/DK-227.md) |
| DK-230 | check-sensitive: скоуп шире доски и паттерн корп-доменов, obeycheck | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-230.md](tasks/archive/2026/DK-230.md) |
| DK-231 | Транскрипты ~/.claude/projects очищены от утёкших тел токенов | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-231.md](tasks/archive/2026/DK-231.md) |
| DK-247 | Запуск конвейера из-под launchd не находит claude: ~/.local/bin мимо PATH агента | bug | P2 | 2026-08-11 | [tasks/archive/2026/DK-247.md](tasks/archive/2026/DK-247.md) |
| DK-232 | Корп-домен вычищен из дерева и истории, force-push пользователя | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-232.md](tasks/archive/2026/DK-232.md) |
| DK-207 | Цель: исключить попадание секретов в контекст модели | task | P1 | 2026-08-11 | [tasks/archive/2026/DK-207.md](tasks/archive/2026/DK-207.md) |
| DK-252 | Транскрипт активной задачи мешает чужие сессии: выбор по mtime вместо привязки к задаче | bug | P2 | 2026-08-11 | [tasks/archive/2026/DK-252.md](tasks/archive/2026/DK-252.md) |
| DK-253 | Остаток подписок на главной: снимки квоты подключаемыми модулями без хардкода харнесов | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-253.md](tasks/archive/2026/DK-253.md) |
| DK-240 | Первый прогон devkitctl corp одной командой: опрос контура и префикс из имени клона | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-240.md](tasks/archive/2026/DK-240.md) |
| DK-254 | Чат с агентом: открытие хвостом, якорь при обновлении, markdown и ссылки, время клиента, честные имена | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-254.md](tasks/archive/2026/DK-254.md) |
| DK-263 | Интерактивные сессии агентов видны в работах: живость по mtime транскрипта, включая окна боковых деревьев | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-263.md](tasks/archive/2026/DK-263.md) |
| DK-255 | Экран агента: журнал цели из файла при чате-цикле, заголовок вместо имени сессии, формулировки | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-255.md](tasks/archive/2026/DK-255.md) |
| DK-237 | LLD: общий модуль каркаса go-утилит: 35 функций в копиях, 12 уже разошлись | LLD | P2 | 2026-08-11 | [tasks/archive/2026/DK-237.md](tasks/archive/2026/DK-237.md) |
| DK-248 | Редизайн экранов дашборда в Claude Design: форма задачи, шапка с логотипом, лента, индикаторы, состав цели, заведение | task | P2 | 2026-08-11 | [tasks/archive/2026/DK-248.md](tasks/archive/2026/DK-248.md) |
| DK-271 | Замок ship.lock попал под git: rm пустого файла грязнит дерево и рвёт flock | bug | P2 | 2026-08-11 | [tasks/archive/2026/DK-271.md](tasks/archive/2026/DK-271.md) |
| DK-249 | Реализация редизайна: форма и тексты экранов, логотип-переход, лента с колокольчиком, кружки статуса, флеш-уведомления | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-249.md](tasks/archive/2026/DK-249.md) |
| DK-272 | board-groom: сверка предмета после ответов и критик готового решения | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-272.md](tasks/archive/2026/DK-272.md) |
| DK-264 | cmdout: утилита-обёртка на общем go-модуле, полный вывод в файл, агенту выжимку | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-264.md](tasks/archive/2026/DK-264.md), `8f330d2`, `fb15c63`, `2b1840b`, `3849fe6`, `9274731` |
| DK-273 | shipctl merge: коммит доски за время тестов роняет fast-forward | bug | P2 | 2026-08-12 | [tasks/archive/2026/DK-273.md](tasks/archive/2026/DK-273.md), `cd0293e` |
| DK-250 | Действия задачи по статусу: выполнить, продолжить, закрыть со своими промптами конвейеру | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-250.md](tasks/archive/2026/DK-250.md) |
| DK-274 | shipctl merge --train проходит при занятой очереди выката | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-274.md](tasks/archive/2026/DK-274.md), `c2b9191`, `de34c6a`, `5648978`, `89e55b6` |
| DK-080 | taskctl add --id: флаг -m падает, когда черновик не закоммичен (pathspec на удалённый файл) | bug | P3 | 2026-08-12 | [tasks/archive/2026/DK-080.md](tasks/archive/2026/DK-080.md), `6f18703`, `82a3704`, `dea4eb4`, `f0c2aed`, `8de5331` |
| DK-251 | Состав цели сабтасками, единая форма задача-черновик и раздел черновиков с оформлением | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-251.md](tasks/archive/2026/DK-251.md) |
| DK-266 | shipctl на cmdout: 13 вызовов tail() в ops.go переезжают на обёртку | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-266.md](tasks/archive/2026/DK-266.md), `2b042a4` |
| DK-256 | Экран «Агенты»: живые агенты всех проектов списком, переходы в статус и чат | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-256.md](tasks/archive/2026/DK-256.md) |
| DK-265 | regcheck: хвосты обоих прогонов и пути к полным логам | bug | P2 | 2026-08-12 | [tasks/archive/2026/DK-265.md](tasks/archive/2026/DK-265.md), `4af1650a` |
| DK-267 | cmdout: чистка старых выводов, гитигнор, находка doctor | task | P3 | 2026-08-12 | [tasks/archive/2026/DK-267.md](tasks/archive/2026/DK-267.md) |
| DK-268 | правило про длинные прогоны в долгоживящей доке | task | P3 | 2026-08-12 | [tasks/archive/2026/DK-268.md](tasks/archive/2026/DK-268.md) |
| DK-184 | Скилл proofread для вычитки прозы с парами, словарём и сторожевым корпусом | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-184.md](tasks/archive/2026/DK-184.md) |
| DK-196 | Конец хода сессии из песочницы звонит баннером: хук-путь notify без фильтра временных корней | bug | P2 | 2026-08-12 | [tasks/archive/2026/DK-196.md](tasks/archive/2026/DK-196.md) |
| DK-115 | Находка диагностики про чужой go.work рядом с go-проектом | task | P2 | 2026-08-12 | [tasks/archive/2026/DK-115.md](tasks/archive/2026/DK-115.md) |
| DK-279 | dashboard: производная tmux-сессия становится мусорной работой на экране | bug | P2 | 2026-08-13 | [tasks/archive/2026/DK-279.md](tasks/archive/2026/DK-279.md) |
| DK-282 | dashboard: флеш-уведомление нечем закрыть | task | P2 | 2026-08-13 | [tasks/archive/2026/DK-282.md](tasks/archive/2026/DK-282.md) |
| DK-283 | Тестовый стенд дашборда пишет уведомления в живой журнал машины | bug | P2 | 2026-08-13 | [tasks/archive/2026/DK-283.md](tasks/archive/2026/DK-283.md) |
| DK-277 | shipctl merge считает открытым замечанием любую строку раздела «Ревью» с маркером списка | bug | P2 | 2026-08-13 | [tasks/archive/2026/DK-277.md](tasks/archive/2026/DK-277.md) |
| DK-281 | dashboard: сообщение агенту идёт без статуса отправки и дублируется повтором | bug | P2 | 2026-08-13 | [tasks/archive/2026/DK-281.md](tasks/archive/2026/DK-281.md) |
| DK-284 | dashboard: экран задачи на телефоне, шапка, ранг и описание | task | P2 | 2026-08-13 | [tasks/archive/2026/DK-284.md](tasks/archive/2026/DK-284.md) |
| DK-278 | гитигнор-записи .devkit/cmdout/ и ship.lock не раскладываются автоматикой, doctor их отсутствие пропускает | task | P3 | 2026-08-13 | [tasks/archive/2026/DK-278.md](tasks/archive/2026/DK-278.md) |
| DK-137 | Цель: обёртка, отдающая агенту выжимку вместо всего вывода команды | task | P2 | 2026-08-13 | [tasks/archive/2026/DK-137.md](tasks/archive/2026/DK-137.md) |
| DK-287 | dashboard: сообщение в чате уходит само, без кнопки «Повторить» | bug | P2 | 2026-08-13 | [tasks/archive/2026/DK-287.md](tasks/archive/2026/DK-287.md) |
| DK-280 | dashboard: разговор законченной работы не открыть ни с задачи, ни с чата | task | P2 | 2026-08-13 | [tasks/archive/2026/DK-280.md](tasks/archive/2026/DK-280.md) |
| DK-296 | dashboard: чат открывается у обычной задачи и зовёт её целью | bug | P2 | 2026-08-13 | [tasks/archive/2026/DK-296.md](tasks/archive/2026/DK-296.md) |
| DK-292 | LLD: критерии вида приёмки задачи и место, где он назначается | LLD | P2 | 2026-08-13 | [tasks/archive/2026/DK-292.md](tasks/archive/2026/DK-292.md), `ec4839b1`, `dd981904`, `39a62af9`, `53b4769e`, `bf61a2ab`, `14d7db05` |
| DK-236 | shipctl, agentctl и trackctl молча теряют флаг за позиционным: pick отдаёт вердикт не той роли | bug | P2 | 2026-08-13 | [tasks/archive/2026/DK-236.md](tasks/archive/2026/DK-236.md), `7a8828c0`, `a3f1f27e`, `76942107`, `374a45c3`, `09ef8203`, `947f453e`, `53bd7bda`, `c3ce0cef`, `0a3ed22c` |
| DK-092 | shipctl: ворота готовности правки как предусловие merge | task | P2 | 2026-08-13 | [tasks/archive/2026/DK-092.md](tasks/archive/2026/DK-092.md), `561da82f`, `a1e4d754`, `a4781997`, `db7251a8`, `96a90716`, `6169eb97` |
| DK-112 | Цель: дашборд управления агентской разработкой с любого устройства | task | P2 | 2026-08-13 | [tasks/archive/2026/DK-112.md](tasks/archive/2026/DK-112.md) |
| DK-298 | taskctl: вид приёмки суффиксом строки доски, флаги add и set, ворота move check | task | P2 | 2026-08-13 | [tasks/archive/2026/DK-298.md](tasks/archive/2026/DK-298.md) |
| DK-306 | LLD: очередь слияния при занятом выкате | LLD | P2 | 2026-08-13 | [tasks/archive/2026/DK-306.md](tasks/archive/2026/DK-306.md) |
| DK-302 | shipctl и taskctl batch читают вид: один совет после выката и отбор пачки полем | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-302.md](tasks/archive/2026/DK-302.md), `9466f830`, `7e61cfd1`, `d9103266`, `e718b953` |
| DK-299 | Критерии вида приёмки в ACCEPTANCE.md и вопрос про вид в груминге, нарезке цели, работе и ревью | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-299.md](tasks/archive/2026/DK-299.md), `6184d850`, `fc680ff2`, `002e3530`, `6d8e3a9e` |
| DK-300 | Рубеж против фиктивного агентского сценария: вопрос ревью и ворота close | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-300.md](tasks/archive/2026/DK-300.md), `885f3819`, `f64335ff`, `7fb30252` |
| DK-314 | Headless-конвейер дашборда теряет исполнителей: фоновый субагент гибнет через 10 минут | bug | P1 | 2026-08-14 | [tasks/archive/2026/DK-314.md](tasks/archive/2026/DK-314.md) |
| DK-309 | Ручки дашборда отказывают молча: в журнале нет ни отказа, ни попытки | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-309.md](tasks/archive/2026/DK-309.md) |
| DK-270 | dashboard: ручка message шьёт путь цели жёстко, журнал идёт по ссылке строки | bug | P3 | 2026-08-14 | [tasks/archive/2026/DK-270.md](tasks/archive/2026/DK-270.md) |
| DK-323 | Событие уведомителя несёт задачу и проект полем, а не догадкой ленты | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-323.md](tasks/archive/2026/DK-323.md) |
| DK-316 | dashboard: перерисовка дёргает экран, позиция скролла и чат прыгают [приёмка: mixed] | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-316.md](tasks/archive/2026/DK-316.md) |
| DK-319 | dashboard: сообщение агенту ждёт витка, который никто не поднимет | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-319.md](tasks/archive/2026/DK-319.md) |
| DK-328 | LLD: макеты дашборда, перетаскивание с пересчётом ранга, поиск, выбор подписки, экран груминга [приёмка: user] | LLD | P2 | 2026-08-14 | [tasks/archive/2026/DK-328.md](tasks/archive/2026/DK-328.md) |
| DK-146 | Повторный Read неизменённого файла отвечает подсказкой, а не содержимым | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-146.md](tasks/archive/2026/DK-146.md) |
| DK-147 | Read длинного файла целиком отвечает подсказкой читать куском | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-147.md](tasks/archive/2026/DK-147.md) |
| DK-148 | Регулярный замер расхода контекста по журналам сессий | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-148.md](tasks/archive/2026/DK-148.md) |
| DK-290 | dashboard: лента задачи склеивает разговоры разных сессий | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-290.md](tasks/archive/2026/DK-290.md) |
| DK-285 | dashboard: доска на телефоне, заголовок строки и полоса действий | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-285.md](tasks/archive/2026/DK-285.md) |
| DK-317 | dashboard: строка задачи не знает про идущую работу, ни признака, ни стопа | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-317.md](tasks/archive/2026/DK-317.md) |
| DK-289 | dashboard: кнопка «Закрыть» поднимает сессию агента и молчит про это | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-289.md](tasks/archive/2026/DK-289.md) |
| DK-305 | dashboard: экран агента на телефоне, вкладка разговора и подпись живого потока | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-305.md](tasks/archive/2026/DK-305.md) |
| DK-326 | dashboard: выбор подписки при запуске работы | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-326.md](tasks/archive/2026/DK-326.md) |
| DK-325 | dashboard: поиск задач по доске и архиву | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-325.md](tasks/archive/2026/DK-325.md) |
| DK-321 | dashboard: груминг черновика зовётся грумингом, исход виден, черновик удаляется | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-321.md](tasks/archive/2026/DK-321.md) |
| DK-294 | dashboard: разговор живой сессии без узнанной задачи не открыть | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-294.md](tasks/archive/2026/DK-294.md) |
| DK-310 | shipctl: merge при занятой очереди сливается в поезд вместо отказа | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-310.md](tasks/archive/2026/DK-310.md) |
| DK-324 | dashboard: движение задачи в бэклоге перетаскиванием с пересчётом ранга [приёмка: mixed] | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-324.md](tasks/archive/2026/DK-324.md) |
| DK-286 | dashboard: непонятно, что сделают кнопки запуска и оформления | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-286.md](tasks/archive/2026/DK-286.md) |
| DK-071 | doctor проверяет полноту доки: компонент без описания в карте архитектуры это находка | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-071.md](tasks/archive/2026/DK-071.md), `970caab8`, `c048e62b`, `1db6c0ee`, `aa2f59bf`, `db0dcd2c`, `fef9b73a`, `3c44f49a`, `86558a1b`, `fd372ecf`, `55df00a5` |
| DK-336 | dashboard: составная кнопка запуска не по макету подписок | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-336.md](tasks/archive/2026/DK-336.md) |
| DK-208 | Пробная нарезка цели до старта цикла и сверка оценки с бюджетом | task | P2 | 2026-08-14 | [tasks/archive/2026/DK-208.md](tasks/archive/2026/DK-208.md) |
| DK-337 | dashboard: кнопки действий не сверены с макетами экранов 11 и 12 целиком | bug | P2 | 2026-08-14 | [tasks/archive/2026/DK-337.md](tasks/archive/2026/DK-337.md) |
| DK-136 | LLD: двусторонний чат с идущей сессией агента | LLD | P2 | 2026-08-15 | [tasks/archive/2026/DK-136.md](tasks/archive/2026/DK-136.md) |
| DK-340 | hookio: ось события инструмента и второй канал ответа протокола | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-340.md](tasks/archive/2026/DK-340.md) |
| DK-341 | hooks/inbox.py: почтальон доставляет реплики идущему витку на событии инструмента | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-341.md](tasks/archive/2026/DK-341.md) |
| DK-349 | dashboard: одиночная кнопка запуска без стрелки теряет скругление справа | bug | P2 | 2026-08-15 | [tasks/archive/2026/DK-349.md](tasks/archive/2026/DK-349.md) |
| DK-194 | LLD: карта проекта уровня модулей из кода в контекст сессий | LLD | P2 | 2026-08-15 | [tasks/archive/2026/DK-194.md](tasks/archive/2026/DK-194.md) |
| DK-342 | dashboard: состояние «доставлено агенту» в очереди исходящих и честная плашка чата | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-342.md](tasks/archive/2026/DK-342.md) |
| DK-358 | dashboard: завершённый груминг висит живой работой до 12 минут | bug | P2 | 2026-08-15 | [tasks/archive/2026/DK-358.md](tasks/archive/2026/DK-358.md) |
| DK-343 | goal-loop: живая реплика в витке и зов оболочки через python3 | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-343.md](tasks/archive/2026/DK-343.md) |
| DK-120 | Строка вердикта ревью от pick --record остаётся незакоммиченной и валит merge | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-120.md](tasks/archive/2026/DK-120.md) |
| DK-346 | devkitctl: параллельный раннер питоновой сюиты, классы отдельными процессами | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-346.md](tasks/archive/2026/DK-346.md) |
| DK-344 | goal-run.py --ask: вопрос человеку с ожиданием ответа и отметкой в ящике | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-344.md](tasks/archive/2026/DK-344.md) |
| DK-362 | dashboard: headless-запуск с доски не наблюдаем, чата нет в сессиях | bug | P2 | 2026-08-15 | [tasks/archive/2026/DK-362.md](tasks/archive/2026/DK-362.md) |
| DK-303 | Открытые строки доски получают вид приёмки по критериям | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-303.md](tasks/archive/2026/DK-303.md) |
| DK-327 | Цель: пользовательские сценарии дашборда проходят с экрана целиком, без терминала и F5 | task | P1 | 2026-08-15 | [tasks/archive/2026/DK-327.md](tasks/archive/2026/DK-327.md) |
| DK-301 | Дашборд заводит задачу с видом приёмки, флаг add становится обязательным | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-301.md](tasks/archive/2026/DK-301.md) |
| DK-338 | Конвейер отмечает этап работы: живое состояние за gitignore и история пакетом | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-338.md](tasks/archive/2026/DK-338.md) |
| DK-347 | deploy.local: компоненты команды test идут параллельно с потолком воркеров | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-347.md](tasks/archive/2026/DK-347.md) |
| DK-304 | taskctl kinds: сводка по видам приёмки, расхождениям назначения и пересмотрам | task | P3 | 2026-08-15 | [tasks/archive/2026/DK-304.md](tasks/archive/2026/DK-304.md) |
| DK-308 | Цель: вид приёмки задачи назначается критериями и виден с доски | task | P2 | 2026-08-15 | [tasks/archive/2026/DK-308.md](tasks/archive/2026/DK-308.md) |
| DK-354 | LLD: черновик на дашборде правится и грумится одним процессом [приёмка: user] | LLD | P2 | 2026-08-15 | [tasks/archive/2026/DK-354.md](tasks/archive/2026/DK-354.md) |
| DK-158 | devkitctl selfcheck: живость связки после установки проверяется одной командой | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-158.md](tasks/archive/2026/DK-158.md) |
| DK-348 | devkitctl: разгрузка тяжёлых юнитов devkitctl_test, update_test, rules_test | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-348.md](tasks/archive/2026/DK-348.md) |
| DK-375 | devkitctl map: генератор карты проекта и индекса решений, сторож свежести, импорт в тонкий файл | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-375.md](tasks/archive/2026/DK-375.md) |
| DK-376 | POC-замер карты на xr-proxy: пара типовых задач с картой и без, цифры расхода | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-376.md](tasks/archive/2026/DK-376.md) |
| DK-297 | Цель: сессия начинает с готовой карты проекта, а не собирает её грепами | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-297.md](tasks/archive/2026/DK-297.md) |
| DK-166 | Цель: полный прогон тестов укладывается в две минуты | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-166.md](tasks/archive/2026/DK-166.md) |
| DK-383 | Приоритет груминга накопителя: три уровня и сортировка draft list | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-383.md](tasks/archive/2026/DK-383.md), `ccd791f1`, `cd842928`, `a7cf7a43`, `c987c97e`, `6c3a751b`, `3b9bdac2`, `84869cc1`, `73e84123`, `d0f55e41` |
| DK-206 | Цель: чтение файлов перестаёт съедать контекст впустую | task | P2 | 2026-08-16 | [tasks/archive/2026/DK-206.md](tasks/archive/2026/DK-206.md) |
| DK-329 | taskctl add с --link и не агентской приёмкой затирает текст черновика | bug | P2 | 2026-08-16 | [tasks/archive/2026/DK-329.md](tasks/archive/2026/DK-329.md), `9838fe8f`, `cf2a16b2`, `2650d2f0`, `c6edd78b` |
| DK-133 | LLD: единые ворота заведения строки доски при любом входе [приёмка: user] | LLD | P2 | 2026-08-17 | [tasks/archive/2026/DK-133.md](tasks/archive/2026/DK-133.md) |
| DK-389 | Строка доски получает файл задачи с DoD при заведении: абзац в п. 5 правил доски | task | P3 | 2026-08-17 | [tasks/archive/2026/DK-389.md](tasks/archive/2026/DK-389.md) |
| DK-390 | board-groom держит полное описание трёх ворот, прочие входы ссылаются туда | task | P3 | 2026-08-17 | [tasks/archive/2026/DK-390.md](tasks/archive/2026/DK-390.md) |
| DK-392 | goal-loop и goal-cut: ворота заменяются связью с целью, ссылка на цель уходит в файл задачи нарезки | task | P3 | 2026-08-17 | [tasks/archive/2026/DK-392.md](tasks/archive/2026/DK-392.md) |
| DK-393 | goal-start: ворота постановки заменяются DoD цели и бюджетом | task | P3 | 2026-08-17 | [tasks/archive/2026/DK-393.md](tasks/archive/2026/DK-393.md) |
| DK-394 | taskctl add заводит файл задачи с пустым DoD, изменяющие команды без файла отказывают | task | P3 | 2026-08-17 | [tasks/archive/2026/DK-394.md](tasks/archive/2026/DK-394.md) |
| DK-391 | board-task: что идёт строкой сразу и что в черновик, файл задачи при заведении, а не при взятии в работу | task | P3 | 2026-08-17 | [tasks/archive/2026/DK-391.md](tasks/archive/2026/DK-391.md) |
| DK-388 | Цель: единые ворота заведения строки доски при любом входе | task | P2 | 2026-08-17 | [tasks/archive/2026/DK-388.md](tasks/archive/2026/DK-388.md) |
| DK-400 | LLD: парковка вопроса, рубеж, планировщик слота, полка фона и потолки [приёмка: user] | LLD | P1 | 2026-08-17 | [tasks/archive/2026/DK-400.md](tasks/archive/2026/DK-400.md) |
| DK-401 | Рубеж задачи машинным состоянием, переживающим смену статуса | task | P2 | 2026-08-17 | [tasks/archive/2026/DK-401.md](tasks/archive/2026/DK-401.md) |
| DK-406 | Двухступенчатый Check: агентский прогон после выката освобождает очередь | task | P1 | 2026-08-17 | [tasks/archive/2026/DK-406.md](tasks/archive/2026/DK-406.md) |
| DK-407 | Карта переходов работы плоскими строками со сторожем полноты | task | P2 | 2026-08-17 | [tasks/archive/2026/DK-407.md](tasks/archive/2026/DK-407.md) |
| DK-345 | почта любой живой сессии, а не только витка цели | task | P1 | 2026-08-17 | [tasks/archive/2026/DK-345.md](tasks/archive/2026/DK-345.md) |
| DK-288 | shipctl записывает коммит в задачу по упоминанию её ID в чужом subject, merge встаёт | bug | P1 | 2026-08-17 | [tasks/archive/2026/DK-288.md](tasks/archive/2026/DK-288.md) |
| DK-419 | одноразовая строка сценария DK-402 | task | P3 | 2026-08-17 | [tasks/archive/2026/DK-419.md](tasks/archive/2026/DK-419.md) |
| DK-402 | Парковка задачи по вопросу и пробуждение тиком watch | task | P1 | 2026-08-17 | [tasks/archive/2026/DK-402.md](tasks/archive/2026/DK-402.md) |
| DK-403 | Отвязка wait-human от стопа цикла цели | task | P1 | 2026-08-17 | [tasks/archive/2026/DK-403.md](tasks/archive/2026/DK-403.md) |
| DK-404 | Планировщик слота: ворота, счёт внутри полосы, разбор отказа | task | P2 | 2026-08-17 | [tasks/archive/2026/DK-404.md](tasks/archive/2026/DK-404.md) |
| DK-420 | Дока запускатора окна второй подписки: порядок первого запуска с нуля | task | P2 | 2026-08-17 | [tasks/archive/2026/DK-420.md](tasks/archive/2026/DK-420.md) |
| DK-405 | Полка фона и потолки незакрытых деревьев и висящих вопросов | task | P2 | 2026-08-17 | [tasks/archive/2026/DK-405.md](tasks/archive/2026/DK-405.md) |
| DK-421 | Правила доки фичи: вход для читателя, впервые её видящего, и проверка чужим контекстом | task | P2 | 2026-08-17 | [tasks/archive/2026/DK-421.md](tasks/archive/2026/DK-421.md) |
| DK-429 | Калибровка ранга по следу выборов: якоря devkit, бонус за цену, наследование по цели, пересчёт доски [приёмка: user] | task | P2 | 2026-08-18 | [tasks/archive/2026/DK-429.md](tasks/archive/2026/DK-429.md) |
| DK-443 | Рабочее состояние целей в .devkit не гитигнорнуто и висит в статусе | bug | P2 | 2026-08-18 | [tasks/archive/2026/DK-443.md](tasks/archive/2026/DK-443.md), `837be8c3` |
| DK-330 | Подсказка taskctl add и set не называет --accept и --barrier | bug | P2 | 2026-08-18 | [tasks/archive/2026/DK-330.md](tasks/archive/2026/DK-330.md) |
| DK-440 | Словарь канала с почты на разговор: .devkit/chat, hooks/chat-in.py, имена в коде и слова доки | task | P3 | 2026-08-18 | [tasks/archive/2026/DK-440.md](tasks/archive/2026/DK-440.md), `20586879` |
| DK-413 | trackctl: адаптер Jira ходит только в API v3, на v2 не работает | task | P2 | 2026-08-18 | [tasks/archive/2026/DK-413.md](tasks/archive/2026/DK-413.md) |
| DK-444 | Форма файла задачи и черновика: страница формы, болванка и сторож первой строки [приёмка: mixed] | task | P1 | 2026-08-18 | [tasks/archive/2026/DK-444.md](tasks/archive/2026/DK-444.md), `714eb6d5`, `e2d1089a`, `b879b89a`, `a22858b8`, `447a45ae`, `c705b2b4`, `8c626d9d`, `f07b3f55`, `d63b7c40`, `171f2259`, `8cceda2b`, `ecb01dc3`, `0a0911e1`, `1cfccf9e`, `7e5409cf`, `3f82c335`, `d2455bd1`, `a03161a6`, `682bec9c`, `1d4056c6`, `70cf51bc`, `2e43e260`, `4978610e`, `b5d3de16`, `422fd4c8`, `49b187ce`, `9443c0e8`, `44042a3a`, `d9157725` |
| DK-430 | LLD: реестр чатов задачи, адрес реплики, инструмент ожидания и панель чата [приёмка: user] | LLD | P1 | 2026-08-18 | [tasks/archive/2026/DK-430.md](tasks/archive/2026/DK-430.md) |
| DK-395 | Цель: вопрос человеку паркует задачу, а не конвейер | task | P1 | 2026-08-18 | [tasks/archive/2026/DK-395.md](tasks/archive/2026/DK-395.md) |
| DK-431 | Реестр чатов задачи: журнал сессий, хук старта, подпись источника | task | P1 | 2026-08-18 | [tasks/archive/2026/DK-431.md](tasks/archive/2026/DK-431.md) |
| DK-371 | Лента чата выносится в куски с параметрами, цель остаётся на них | task | P2 | 2026-08-18 | [tasks/archive/2026/DK-371.md](tasks/archive/2026/DK-371.md) |
| DK-414 | trackctl: команда правки тикета, оценка, исполнитель, статус, комментарий и поля | task | P2 | 2026-08-18 | [tasks/archive/2026/DK-414.md](tasks/archive/2026/DK-414.md), `06014517`, `5e74f897`, `adbfb78d`, `cf97eb02` |
| DK-451 | Цикл цели в чате встаёт отчётом витка: скилл не называет границу хода | bug | P1 | 2026-08-19 | [tasks/archive/2026/DK-451.md](tasks/archive/2026/DK-451.md) |
| DK-114 | Препятствие в devkit доезжает до live-core с яруса исполнителей | task | P1 | 2026-08-19 | [tasks/archive/2026/DK-114.md](tasks/archive/2026/DK-114.md) |
| DK-438 | Разговор с задачей: правило адресности, выбор дерева, ручка реплики и фильтр адресата у сторожка | task | P1 | 2026-08-19 | [tasks/archive/2026/DK-438.md](tasks/archive/2026/DK-438.md) |
| DK-432 | Инструмент ожидания у задачи: вопрос задаётся из захода, а не последней репликой | task | P2 | 2026-08-19 | [tasks/archive/2026/DK-432.md](tasks/archive/2026/DK-432.md) |
| DK-433 | Задача, ждущая человека, видна в API, в ленте и уведомлением | task | P2 | 2026-08-19 | [tasks/archive/2026/DK-433.md](tasks/archive/2026/DK-433.md) |
| DK-043 | профиль Codex: детект, вклейка правил, headless-делегирование | task | P3 | 2026-08-20 | [tasks/archive/2026/DK-043.md](tasks/archive/2026/DK-043.md) |
| DK-044 | профиль OpenCode: детект, instructions, определения агентов | task | P3 | 2026-08-20 | [tasks/archive/2026/DK-044.md](tasks/archive/2026/DK-044.md) |
| DK-045 | профиль Gemini CLI: детект, контекстный файл, headless-делегирование | task | P3 | 2026-08-20 | [tasks/archive/2026/DK-045.md](tasks/archive/2026/DK-045.md) |
| DK-046 | профиль Cursor: детект, правила в .cursor/rules либо AGENTS.md | task | P3 | 2026-08-20 | [tasks/archive/2026/DK-046.md](tasks/archive/2026/DK-046.md) |
| DK-460 | LLD: в корп-контуре ветка доходит до пуша только через ревью [приёмка: user] | LLD | P1 | 2026-08-22 | [tasks/archive/2026/DK-460.md](tasks/archive/2026/DK-460.md) |
| DK-470 | LLD открывается со строки задачи в show и дашборде [режим: poc] [приёмка: user] | task | P1 | 2026-08-23 | [tasks/archive/2026/DK-470.md](tasks/archive/2026/DK-470.md) |
| DK-269 | Отставание бокового дерева от main не видно и чинится руками | task | P1 | 2026-08-23 | [tasks/archive/2026/DK-269.md](tasks/archive/2026/DK-269.md) |
| DK-448 | Скилл prompt-test: проверка промптов стендом obeycheck и подсказка ворот при промптах в диффе | task | P1 | 2026-08-24 | [tasks/archive/2026/DK-448.md](tasks/archive/2026/DK-448.md) |
| DK-434 | Непрерывная лента чата: подгрузка вверх без кнопки «раньше», позиция держится [приёмка: mixed] | task | P2 | 2026-08-24 | [tasks/archive/2026/DK-434.md](tasks/archive/2026/DK-434.md) |
| DK-435 | Панель чата справа: «Живой статус» сливается с «Чатом», tmux уходит, узкий экран тем же адресом [приёмка: mixed] | task | P1 | 2026-08-24 | [tasks/archive/2026/DK-435.md](tasks/archive/2026/DK-435.md) |
| DK-436 | Вкладка чатов задачи и новый чат с дашборда поверх живой сессии [приёмка: mixed] | task | P1 | 2026-08-24 | [tasks/archive/2026/DK-436.md](tasks/archive/2026/DK-436.md) |
| DK-367 | go test ./... из toplevel не раскрывается в модули tools, merge --test и regcheck падают | bug | P2 | 2026-08-24 | [tasks/archive/2026/DK-367.md](tasks/archive/2026/DK-367.md) |
| DK-172 | Живая сессия переживает обрыв связи: возобновление без ручного ввода | task | P1 | 2026-08-24 | [tasks/archive/2026/DK-172.md](tasks/archive/2026/DK-172.md) |
| DK-181 | Съёмщик остатка второй подписки: quota --harness | task | P2 | 2026-08-24 | [tasks/archive/2026/DK-181.md](tasks/archive/2026/DK-181.md) |
| DK-357 | shipctl: TestCodeOpensWindow красный из сессии второй подписки, тест наследует CLAUDE_CONFIG_DIR | bug | P2 | 2026-08-24 | [tasks/archive/2026/DK-357.md](tasks/archive/2026/DK-357.md), `2225d859` |
| DK-506 | taskctl elapsed: минуты открытого этапа «разработка» против лимита жизненного цикла | task | P2 | 2026-08-24 | [tasks/archive/2026/DK-506.md](tasks/archive/2026/DK-506.md) |
| DK-459 | LLD: режим POC для работы с высокой неопределённостью результата [приёмка: user] | LLD | P1 | 2026-08-24 | [tasks/archive/2026/DK-459.md](tasks/archive/2026/DK-459.md) |
| DK-512 | dashboard: память обхода корней не держит цепочку экрана, main красный | bug | P1 | 2026-08-24 | [tasks/archive/2026/DK-512.md](tasks/archive/2026/DK-512.md), `ff7a4ae7` |
| DK-503 | LLD: лимит жизненного цикла агента и передача хвоста работы [приёмка: user] | LLD | P2 | 2026-08-25 | [tasks/archive/2026/DK-503.md](tasks/archive/2026/DK-503.md) |
| DK-176 | taskctl add и set молча кладут в строку битую ссылку на путь от корня репозитория | bug | P2 | 2026-08-25 | [tasks/archive/2026/DK-176.md](tasks/archive/2026/DK-176.md), `a3cd642c`, `a66102eb`, `f0710f3d` |
| DK-331 | Раскладка скиллов везёт один SKILL.md, вычитка на машине без пар и словаря | bug | P2 | 2026-08-25 | [tasks/archive/2026/DK-331.md](tasks/archive/2026/DK-331.md) |
| DK-481 | dashboard: живой демон не видит токен после secret --rotate | bug | P2 | 2026-08-25 | [tasks/archive/2026/DK-481.md](tasks/archive/2026/DK-481.md) |
| DK-311 | shipctl ship --drain: идемпотентный разлив поезда, не падает на пустом и занятом | task | P2 | 2026-08-25 | [tasks/archive/2026/DK-311.md](tasks/archive/2026/DK-311.md) |
| DK-463 | doctor --fix в дереве задачи заводит болванку deploy.local и сам её находит | bug | P2 | 2026-08-25 | [tasks/archive/2026/DK-463.md](tasks/archive/2026/DK-463.md) |
| DK-514 | taskctl review: замечание с цитатой слова «исправлено» закрывается само | bug | P2 | 2026-08-25 | [tasks/archive/2026/DK-514.md](tasks/archive/2026/DK-514.md), `51c506b1`, `cde635bd`, `6c095574` |
| DK-520 | Метка уровня разбора обязательна при записи черновика | task | P2 | 2026-08-25 | [tasks/archive/2026/DK-520.md](tasks/archive/2026/DK-520.md) |
| DK-521 | Сторож прозы check-prose.py: метрики замера, пороги конфигом, хук записи | task | P2 | 2026-08-25 | [tasks/archive/2026/DK-521.md](tasks/archive/2026/DK-521.md) |
| DK-526 | Мера прозы: десять новых текстов проходят пороги check-prose.py | task | P2 | 2026-08-25 | [tasks/archive/2026/DK-526.md](tasks/archive/2026/DK-526.md) |
| DK-533 | Сторож прозы: хвост не ловит защищённую форму, пороги без RULES v1 | task | P2 | 2026-08-25 | [tasks/archive/2026/DK-533.md](tasks/archive/2026/DK-533.md) |
| DK-313 | devkitctl watch зовёт ship --drain на тике, board-batch и нештат в RULES.board.md | task | P2 | 2026-08-26 | [tasks/archive/2026/DK-313.md](tasks/archive/2026/DK-313.md) |
| DK-522 | Корпус эталонов прозы: фрагменты из журналов и трекеров, словарь, жанры [приёмка: mixed] | task | P2 | 2026-08-27 | [tasks/archive/2026/DK-522.md](tasks/archive/2026/DK-522.md) |
| DK-525 | Мимикрия в правилах шлёт к корпусу эталонов, а не к текстам проекта | task | P2 | 2026-08-27 | [tasks/archive/2026/DK-525.md](tasks/archive/2026/DK-525.md) |
| DK-523 | Скилл prose подмешивает эталоны в момент письма, зовут четыре точки | task | P2 | 2026-08-27 | [tasks/archive/2026/DK-523.md](tasks/archive/2026/DK-523.md) |
| DK-545 | Парсер obeycheck принимает за секцию заголовок внутри блока кода | bug | P1 | 2026-08-27 | [tasks/archive/2026/DK-545.md](tasks/archive/2026/DK-545.md) |
| DK-546 | Стенд кладёт скиллы в дом прогона, сценарии про них перестают молчать | bug | P1 | 2026-08-27 | [tasks/archive/2026/DK-546.md](tasks/archive/2026/DK-546.md) |
| DK-547 | Проверки сценариев стенда краснеют от переноса строк, а не от поведения агента | bug | P1 | 2026-08-27 | [tasks/archive/2026/DK-547.md](tasks/archive/2026/DK-547.md) |
| DK-524 | proofread перекалиброван по замеру: пять пунктов остатка, старые убраны | task | P2 | 2026-08-27 | [tasks/archive/2026/DK-524.md](tasks/archive/2026/DK-524.md) |
| DK-530 | Стенд obeycheck авторизуется сам и ловит негодную затравку до раскладки | bug | P2 | 2026-08-27 | [tasks/archive/2026/DK-530.md](tasks/archive/2026/DK-530.md) |
| DK-548 | Вычитка зовётся не всегда: правило про proofread не срабатывает в живой сессии | task | P1 | 2026-08-27 | [tasks/archive/2026/DK-548.md](tasks/archive/2026/DK-548.md) |
| DK-550 | Сторож прозы считает машинные записи файла задачи наравне с прозой | bug | P2 | 2026-08-28 | [tasks/archive/2026/DK-550.md](tasks/archive/2026/DK-550.md) |
| DK-446 | Цель: долгоживущие тексты пишутся живой прозой с первого раза | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-446.md](tasks/archive/2026/DK-446.md) |
| DK-372 | Лента черновика: LLD DK-354 сводится с чат-контуром, склейка под тестом | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-372.md](tasks/archive/2026/DK-372.md) |
| DK-540 | LLD DK-430 сводится с чат-контуром POC: носитель цели и словарь канала | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-540.md](tasks/archive/2026/DK-540.md) |
| DK-373 | Живой вопрос грумера: вход разговора, draft ask, ручка реплики, блок пачки, скилл | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-373.md](tasks/archive/2026/DK-373.md) |
| DK-374 | Реплика в работающий заход: подхват получает адрес черновика | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-374.md](tasks/archive/2026/DK-374.md) |
| DK-353 | dashboard: черновики свежими вниз, выбора сортировки нет | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-353.md](tasks/archive/2026/DK-353.md) |
| DK-370 | Форма записи: кнопки «Сохранить» и «Сохранить и грумить», промежуточный экран уходит | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-370.md](tasks/archive/2026/DK-370.md) |
| DK-411 | dashboard: экран задачи и колонка проектов пересобираются на каждый фокус окна | bug | P2 | 2026-08-28 | [tasks/archive/2026/DK-411.md](tasks/archive/2026/DK-411.md) |
| DK-539 | Отметка работы по факту правки не доезжает: --touch нет в шаблонах раскладки | bug | P2 | 2026-08-28 | [tasks/archive/2026/DK-539.md](tasks/archive/2026/DK-539.md) |
| DK-549 | Поднятая дашбордом сессия берёт утилиты кита из каталога экземпляра | bug | P1 | 2026-08-28 | [tasks/archive/2026/DK-549.md](tasks/archive/2026/DK-549.md) |
| DK-486 | Интерактивный вопрос клиента виден в чате дашборда и отвечается оттуда [приёмка: mixed] | task | P1 | 2026-08-28 | [tasks/archive/2026/DK-486.md](tasks/archive/2026/DK-486.md) |
| DK-369 | Правка текста черновика: ручка PUT с замком разбора и редактор экрана записи | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-369.md](tasks/archive/2026/DK-369.md) |
| DK-168 | Связь из груминга обязательна: вход без маркера «после» это находка doctor | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-168.md](tasks/archive/2026/DK-168.md) |
| DK-519 | Сессия не узнаёт о завершении фонового субагента | bug | P1 | 2026-08-28 | [tasks/archive/2026/DK-519.md](tasks/archive/2026/DK-519.md) |
| DK-312 | taskctl close зовёт ship --drain после закрытия задачи | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-312.md](tasks/archive/2026/DK-312.md) |
| DK-516 | Тик watch закрывает вид agent из Check, status называет ждущих человека | task | P2 | 2026-08-28 | [tasks/archive/2026/DK-516.md](tasks/archive/2026/DK-516.md) |
| DK-574 | Снимок квоты не встаёт, а отказ не говорит, что делать | bug | P2 | 2026-08-29 | [tasks/archive/2026/DK-574.md](tasks/archive/2026/DK-574.md) |
| DK-366 | Вычитка пропускает блатную лексику: класс типологии, пары и корпус | task | P2 | 2026-08-29 | [tasks/archive/2026/DK-366.md](tasks/archive/2026/DK-366.md) |
| DK-584 | Снимок квоты встаёт без разбивки по моделям и молчит об этом | bug | P2 | 2026-08-29 | [tasks/archive/2026/DK-584.md](tasks/archive/2026/DK-584.md) |
| DK-606 | LLD: приёмы прозы по типу страницы, разметка и счёт переживают правку скиллом prose [приёмка: user] | LLD | P2 | 2026-08-30 | [tasks/archive/2026/DK-606.md](tasks/archive/2026/DK-606.md), `fca4db66`, `5ae964e4`, `ec892c39`, `f8369ffb` |
| DK-466 | Дашборд: истёкший логин чата виден состоянием и чинится перезапуском [приёмка: mixed] | task | P1 | 2026-08-30 | [tasks/archive/2026/DK-466.md](tasks/archive/2026/DK-466.md) |
| DK-577 | Вход в клиент проходит с телефона: ссылка в чате, код отдельным полем [приёмка: mixed] | task | P2 | 2026-08-30 | [tasks/archive/2026/DK-577.md](tasks/archive/2026/DK-577.md) |
| DK-581 | Дашборд: ходы работы второй подписки видны в раздавшем разговоре [приёмка: mixed] | task | P1 | 2026-08-30 | [tasks/archive/2026/DK-581.md](tasks/archive/2026/DK-581.md) |
| DK-583 | Корп-контур одним окном: ссылка .devkit в клоне, боковая директория на контур [приёмка: mixed] | task | P2 | 2026-08-30 | [tasks/archive/2026/DK-583.md](tasks/archive/2026/DK-583.md) |
| DK-605 | Снимок квоты читает кеш клиента, а не разбирает панель | task | P2 | 2026-08-30 | [tasks/archive/2026/DK-605.md](tasks/archive/2026/DK-605.md) |
| DK-397 | Цель: полноценная работа с любыми задачами на дашборде [приёмка: mixed] | task | P1 | 2026-08-31 | [tasks/archive/2026/DK-397.md](tasks/archive/2026/DK-397.md) |
| DK-582 | Хуки на машине зовутся из дерева ветки, а не из main | bug | P1 | 2026-08-31 | [tasks/archive/2026/DK-582.md](tasks/archive/2026/DK-582.md) |
| DK-428 | taskctl: поправки к рангу (бонус за цену, наследование по цели и по «после») считаются из строки | task | P2 | 2026-08-31 | [tasks/archive/2026/DK-428.md](tasks/archive/2026/DK-428.md) |
| DK-637 | shipctl: ветка, вобравшая main слиянием, сливается без ребейза | bug | P1 | 2026-08-31 | [tasks/archive/2026/DK-637.md](tasks/archive/2026/DK-637.md) |
| DK-617 | prose: приёмы страницы по режиму чтения, раздел про правку готового текста и перенос из другого формата | task | P2 | 2026-08-31 | [tasks/archive/2026/DK-617.md](tasks/archive/2026/DK-617.md) |
| DK-452 | Текст замечания ревью уезжает в bash и исполняется подстановкой | bug | P1 | 2026-08-31 | [tasks/archive/2026/DK-452.md](tasks/archive/2026/DK-452.md) |
| DK-599 | Слияние не доставляет правку до бинарей в PATH | task | P1 | 2026-08-31 | [tasks/archive/2026/DK-599.md](tasks/archive/2026/DK-599.md) |
| DK-469 | Слово исхода ищется по всему тексту замечания: «без замечаний» внутри сути даёт чистый вердикт | bug | P1 | 2026-08-31 | [tasks/archive/2026/DK-469.md](tasks/archive/2026/DK-469.md) |
| DK-480 | Чат дашборда доносит реплику до сессии вводом человека, а не соседом | task | P1 | 2026-08-31 | [tasks/archive/2026/DK-480.md](tasks/archive/2026/DK-480.md) |
| DK-666 | Ярус mini второй подписки зовёт glm-5.3-flash вместо ушедшей glm-4.7 | task | P2 | 2026-08-31 | [tasks/archive/2026/DK-666.md](tasks/archive/2026/DK-666.md) |
| DK-633 | Снимок квоты обеих подписок обновляется сам, а не застывает на часы [приёмка: mixed] | bug | P1 | 2026-08-31 | [tasks/archive/2026/DK-633.md](tasks/archive/2026/DK-633.md) |
| DK-649 | Полный прогон тестов dashboard виснет на TestChatStopDropEndsLiveSession | bug | P0 | 2026-08-31 | [tasks/archive/2026/DK-649.md](tasks/archive/2026/DK-649.md) |
| DK-652 | Вопрос агента в чате задачи: виджет с вариантами вместо подсказки [приёмка: mixed] | bug | P1 | 2026-08-31 | [tasks/archive/2026/DK-652.md](tasks/archive/2026/DK-652.md), `a113c76c`, `d2c768b9`, `b4138006`, `ed320a59`, `05c8f890`, `eac18473` |
| DK-644 | Журнал цели несёт время витка, итог называет, где время ушло | task | P1 | 2026-08-31 | [tasks/archive/2026/DK-644.md](tasks/archive/2026/DK-644.md) |
| DK-641 | Слияние гоняет тесты в свежем дереве и чистом окружении | task | P1 | 2026-08-31 | [tasks/archive/2026/DK-641.md](tasks/archive/2026/DK-641.md) |
| DK-642 | Сценарий проверки прогоняет не автор правки, прогонявший записан машинно | task | P1 | 2026-08-31 | [tasks/archive/2026/DK-642.md](tasks/archive/2026/DK-642.md) |
| DK-677 | Тесты notify в hooks падают в чистом окружении прогона merge | bug | P0 | 2026-09-01 | [tasks/archive/2026/DK-677.md](tasks/archive/2026/DK-677.md) |
| DK-643 | Сценарий без выката обкатывается в чистом окружении до перевода в Check | task | P1 | 2026-09-01 | [tasks/archive/2026/DK-643.md](tasks/archive/2026/DK-643.md) |
| DK-678 | Рубеж синхронности: headless-сессии отказано в фоновом ходе | task | P1 | 2026-09-01 | [tasks/archive/2026/DK-678.md](tasks/archive/2026/DK-678.md) |
| DK-682 | Сводка tally слепа к архиву и читает чужие ID из прозы раздела | bug | P2 | 2026-09-01 | [tasks/archive/2026/DK-682.md](tasks/archive/2026/DK-682.md) |
| DK-307 | Цикл цели раздаёт исполнителей на вторую подписку из живого окна | task | P2 | 2026-09-01 | [tasks/archive/2026/DK-307.md](tasks/archive/2026/DK-307.md) |
| DK-161 | Цель: цикл цели ловит дефекты до выката, а человека спрашивает до старта | task | P1 | 2026-09-01 | [tasks/archive/2026/DK-161.md](tasks/archive/2026/DK-161.md) |
| DK-679 | Ступень уезжает в обе стороны: claude-code достижим командой снаружи | task | P2 | 2026-09-01 | [tasks/archive/2026/DK-679.md](tasks/archive/2026/DK-679.md) |
| DK-667 | Ворот тестов shipctl не знает раскладку Cargo и Gradle: интеграционный тест в tests/ и юнит в src/test невидимы, и слияние Rust-задачи с честными тестами отбивается с предложением пометить правку как бестестовую | bug | P1 | 2026-09-01 | [tasks/archive/2026/DK-667.md](tasks/archive/2026/DK-667.md) |
| DK-661 | Полоса base забирает задачи ценой M, а просадку ловят счётчики | task | P2 | 2026-09-01 | [tasks/archive/2026/DK-661.md](tasks/archive/2026/DK-661.md), `d572696b`, `bc7bbeff`, `5c727692`, `d21cb8d8`, `18cf67b8`, `460482fb` |
| DK-471 | Чистый вердикт ревью записывается командой taskctl review | task | P1 | 2026-09-01 | [tasks/archive/2026/DK-471.md](tasks/archive/2026/DK-471.md) |
| DK-658 | Разбор в RULES.md называет, чему в комментарии не место | task | P2 | 2026-09-01 | [tasks/archive/2026/DK-658.md](tasks/archive/2026/DK-658.md) |
| DK-655 | Тексты в корп-гит, трекер и вики без специфики devkit | task | P2 | 2026-09-01 | [tasks/archive/2026/DK-655.md](tasks/archive/2026/DK-655.md) |
| DK-693 | Лента: реплика стоп-хука ложится портянкой текста | bug | P2 | 2026-09-01 | [tasks/archive/2026/DK-693.md](tasks/archive/2026/DK-693.md) |
| DK-656 | Список чатов: текущий сверху, порядок замер, уборка переключает панель [приёмка: mixed] | task | P2 | 2026-09-01 | [tasks/archive/2026/DK-656.md](tasks/archive/2026/DK-656.md) |
| DK-702 | Чат: единая шапка свёрнутых блоков ленты и слова групп списка [приёмка: mixed] | task | P2 | 2026-09-01 | [tasks/archive/2026/DK-702.md](tasks/archive/2026/DK-702.md) |
| DK-691 | Конвейер задачи умирает на ожидании и прибивает фоновую работу | bug | P1 | 2026-09-02 | [tasks/archive/2026/DK-691.md](tasks/archive/2026/DK-691.md) |
| DK-697 | git push доски виснет на osxkeychain, коммиты копятся локально | bug | P1 | 2026-09-02 | [tasks/archive/2026/DK-697.md](tasks/archive/2026/DK-697.md) |
| DK-608 | Сторож повторного чтения отбивает субагенту первое чтение файла | bug | P1 | 2026-09-02 | [tasks/archive/2026/DK-608.md](tasks/archive/2026/DK-608.md) |
| DK-602 | Мелочь в main без пуша запирает пуш доски всем сессиям | task | P1 | 2026-09-02 | [tasks/archive/2026/DK-602.md](tasks/archive/2026/DK-602.md) |
| DK-684 | Чистый прогон обкатки и слияния не видит утилит devkit и тулчейнов | bug | P1 | 2026-09-02 | [tasks/archive/2026/DK-684.md](tasks/archive/2026/DK-684.md) |
| DK-527 | Планы параллельных субагентов пачки пишутся в один файл и трутся | bug | P2 | 2026-09-02 | [tasks/archive/2026/DK-527.md](tasks/archive/2026/DK-527.md) |
| DK-704 | Род первого лица агента задаёт настройка пользователя | task | P2 | 2026-09-02 | [tasks/archive/2026/DK-704.md](tasks/archive/2026/DK-704.md) |
| DK-711 | Кольцо хода работ в разговоре замирает до обновления страницы | bug | P1 | 2026-09-02 | [tasks/archive/2026/DK-711.md](tasks/archive/2026/DK-711.md) |
| DK-720 | Слияние и отметка выката не спотыкаются о чужое незакоммиченное | task | P1 | 2026-09-02 | [tasks/archive/2026/DK-720.md](tasks/archive/2026/DK-720.md) |
| DK-718 | Выкат без человека сам поднимает прогон сценария и доводит до Done | task | P1 | 2026-09-02 | [tasks/archive/2026/DK-718.md](tasks/archive/2026/DK-718.md) |
| DK-673 | Панель подаёт реплику в чужую tmux-сессию, а уборка её снимает | bug | P1 | 2026-09-02 | [tasks/archive/2026/DK-673.md](tasks/archive/2026/DK-673.md) |
| DK-728 | Молчаливая смерть поднятой сессии видна в ленте разговора | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-728.md](tasks/archive/2026/DK-728.md) |
| DK-726 | Поиск чата достаёт разговор из архива и из-за окна списка | task | P1 | 2026-09-03 | [tasks/archive/2026/DK-726.md](tasks/archive/2026/DK-726.md) |
| DK-733 | Тесты группировки чатов падают от времени суток, а не от кода | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-733.md](tasks/archive/2026/DK-733.md) |
| DK-660 | Уборка чата груминга снимает чужую tmux-сессию, а осиротевший чат молчит | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-660.md](tasks/archive/2026/DK-660.md) |
| DK-727 | Кончившийся разговор без задачи принимает реплику и оживает резюмом | task | P1 | 2026-09-03 | [tasks/archive/2026/DK-727.md](tasks/archive/2026/DK-727.md) |
| DK-664 | Сторожок цели идёт с голым PATH launchd, и разлив очереди падает | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-664.md](tasks/archive/2026/DK-664.md) |
| DK-635 | Потолок стенных секунд в тестах parallel валит слияние под нагрузкой | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-635.md](tasks/archive/2026/DK-635.md) |
| DK-747 | Круг самопроверки не знает ворота уровня ревью и валит прогон на main | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-747.md](tasks/archive/2026/DK-747.md) |
| DK-739 | Автоматический прогон сценария встаёт на разрешениях и паркует задачу | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-739.md](tasks/archive/2026/DK-739.md) |
| DK-740 | Цикл цели останавливается молча, когда диспетчер кончает ход текстом | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-740.md](tasks/archive/2026/DK-740.md) |
| DK-756 | LLD: ревью чужой задачи в корп-контуре [приёмка: user] | LLD | P2 | 2026-09-03 | [tasks/archive/2026/DK-756.md](tasks/archive/2026/DK-756.md) |
| DK-757 | trackctl review заводит строку ревью чужого тикета без касания тикета | task | P2 | 2026-09-03 | [tasks/archive/2026/DK-757.md](tasks/archive/2026/DK-757.md) |
| DK-751 | Модель из вердикта pick доезжает до субагента сессии glm-code | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-751.md](tasks/archive/2026/DK-751.md) |
| DK-750 | Выбор яруса в чате панели доезжает до сессии второй подписки | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-750.md](tasks/archive/2026/DK-750.md) |
| DK-760 | review level поверх записанного замечания клеит строку уровня к нему | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-760.md](tasks/archive/2026/DK-760.md) |
| DK-724 | Конвейер задачи идёт одной живой сессией вместо череды проходов | task | P1 | 2026-09-03 | [tasks/archive/2026/DK-724.md](tasks/archive/2026/DK-724.md) |
| DK-771 | Реплика на запертом вопросе при нечитаемом курсоре едет в очередь клиента, а не падает 502 | task | P2 | 2026-09-03 | [tasks/archive/2026/DK-771.md](tasks/archive/2026/DK-771.md) |
| DK-765 | Живая голова конвейера встаёт на вопросе разрешения и молчит | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-765.md](tasks/archive/2026/DK-765.md) |
| DK-758 | Замечания чужого ревью копятся файлом и публикуются в MR по ключу publish [приёмка: mixed] | task | P2 | 2026-09-03 | [tasks/archive/2026/DK-758.md](tasks/archive/2026/DK-758.md) |
| DK-781 | Разлив поезда проверяет состав до выката и доводит перевод повтором | bug | P1 | 2026-09-03 | [tasks/archive/2026/DK-781.md](tasks/archive/2026/DK-781.md) |
| DK-770 | Хук режет связку cd с командой до классификатора, стоп на человека снят | bug | P0 | 2026-09-03 | [tasks/archive/2026/DK-770.md](tasks/archive/2026/DK-770.md) |
| DK-763 | Отказ рубежа пуша не печатает агенту обход через DEVKIT_PUSH_OK | bug | P1 | 2026-09-04 | [tasks/archive/2026/DK-763.md](tasks/archive/2026/DK-763.md) |
| DK-731 | Ревью оставляет ходы и минуты, review stats сводит их по уровням против бюджета | task | P2 | 2026-09-04 | [tasks/archive/2026/DK-731.md](tasks/archive/2026/DK-731.md) |
| DK-772 | Строка с ! из чата отдаёт sudo и ssh пароль через askpass дашборда [приёмка: mixed] | task | P1 | 2026-09-04 | [tasks/archive/2026/DK-772.md](tasks/archive/2026/DK-772.md) |
| DK-759 | Тик опрашивает треды MR, будит второй круг и закрывает строку по судьбе MR [приёмка: mixed] | task | P2 | 2026-09-04 | [tasks/archive/2026/DK-759.md](tasks/archive/2026/DK-759.md) |
| DK-785 | У скилла review есть вход для новичка: первый запуск и все ключи конфига | task | P2 | 2026-09-04 | [tasks/archive/2026/DK-785.md](tasks/archive/2026/DK-785.md) |
| DK-784 | Шапка вопроса со сроком слепляет заголовок и остаток времени | bug | P3 | 2026-09-04 | [tasks/archive/2026/DK-784.md](tasks/archive/2026/DK-784.md) |
| DK-786 | Замыкающая задача фичи несёт в DoD вход для новичка, ревью его спрашивает | task | P2 | 2026-09-04 | [tasks/archive/2026/DK-786.md](tasks/archive/2026/DK-786.md) |
| DK-715 | Вопрос агента через AskUserQuestion живёт в панели до ответа [приёмка: mixed] | task | P1 | 2026-09-04 | [tasks/archive/2026/DK-715.md](tasks/archive/2026/DK-715.md) |
| DK-797 | Ревью чужого MR: замечания для человека, маршрут по строке, итог не в MR | bug | P1 | 2026-09-05 | [tasks/archive/2026/DK-797.md](tasks/archive/2026/DK-797.md) |
| DK-695 | Вопрос ждущей сессии доезжает до панели текстом и вариантами [приёмка: mixed] | bug | P1 | 2026-09-05 | [tasks/archive/2026/DK-695.md](tasks/archive/2026/DK-695.md) |
| DK-801 | Возврат задачи несёт класс причины, сводка печатает долю по постановке | task | P1 | 2026-09-05 | [tasks/archive/2026/DK-801.md](tasks/archive/2026/DK-801.md) |
| DK-803 | Сторожок печатает на стыке фаз остаток окна и действие | task | P1 | 2026-09-05 | [tasks/archive/2026/DK-803.md](tasks/archive/2026/DK-803.md) |
| DK-753 | Строка уровня ревью в корп-контуре несёт sha боковой доски, а не кода | bug | P2 | 2026-09-06 | [tasks/archive/2026/DK-753.md](tasks/archive/2026/DK-753.md) |
| DK-552 | LLD: постановка идёт раундами вопросов, развилки хранятся машинно [приёмка: user] | LLD | P1 | 2026-09-06 | [tasks/archive/2026/DK-552.md](tasks/archive/2026/DK-552.md) |
| DK-805 | LLD: правка правил и скиллов измеряется прогоном стенда [приёмка: user] | LLD | P1 | 2026-09-06 | [tasks/archive/2026/DK-805.md](tasks/archive/2026/DK-805.md) |
| DK-818 | Тесты taskctl пишут записи этапов в боевой ~/.devkit/runs | bug | P2 | 2026-09-06 | [tasks/archive/2026/DK-818.md](tasks/archive/2026/DK-818.md) |
| DK-817 | Стоп груминга стоит значком в ряду кнопок, плашки замка нет [приёмка: mixed] | bug | P3 | 2026-09-06 | [tasks/archive/2026/DK-817.md](tasks/archive/2026/DK-817.md), `be84a8f07`, `b3d1a6e6d`, `ce2673c4a`, `e771bceff`, `e5ac5b145` |
| DK-716 | Работа по задаче из любого чата даёт строке «Стоп» и вход в живой чат [приёмка: mixed] | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-716.md](tasks/archive/2026/DK-716.md) |
| DK-834 | Развилки задачи хранятся машинно: разбор перечня и команда taskctl decide | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-834.md](tasks/archive/2026/DK-834.md) |
| DK-836 | Стенд меряет правку промпта: ключ предмета, вердикт и след прогона | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-836.md](tasks/archive/2026/DK-836.md) |
| DK-647 | Молчащий из-за квоты чат доносит человеку причину и срок сброса [приёмка: mixed] | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-647.md](tasks/archive/2026/DK-647.md) |
| DK-701 | Кнопка «Поднять» уходит, остановка работы видна в панели чата [приёмка: mixed] | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-701.md](tasks/archive/2026/DK-701.md) |
| DK-723 | Перезапуски конвейера складываются в один разговор задачи [приёмка: mixed] | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-723.md](tasks/archive/2026/DK-723.md) |
| DK-804 | Ворота старта отказывают при открытой блокирующей развилке | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-804.md](tasks/archive/2026/DK-804.md) |
| DK-807 | Сценарий стенда судит вердиктом модели, калиброванным примерами | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-807.md](tasks/archive/2026/DK-807.md) |
| DK-835 | Постановка любого входа идёт скиллом interview раундами вопросов | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-835.md](tasks/archive/2026/DK-835.md) |
| DK-613 | Скилл work-plan: план работ сессии ведёт одно правило и утилита | task | P2 | 2026-09-06 | [tasks/archive/2026/DK-613.md](tasks/archive/2026/DK-613.md) |
| DK-806 | Дифф агентских файлов без сценария стенда отбивается на слиянии | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-806.md](tasks/archive/2026/DK-806.md) |
| DK-713 | Цель: любой чат панели, даже архивный, принимает реплику и доносит ответ агента | task | P1 | 2026-09-06 | [tasks/archive/2026/DK-713.md](tasks/archive/2026/DK-713.md) |
| DK-615 | DK-503: диспетчер меряет продолжаемого субагента токенами, а не часами | task | P2 | 2026-09-07 | [tasks/archive/2026/DK-615.md](tasks/archive/2026/DK-615.md) |
| DK-850 | Экран архивной задачи в дашборде: тот же состав, что у живой, только без правки | bug | P2 | 2026-09-07 | [tasks/archive/2026/DK-850.md](tasks/archive/2026/DK-850.md) |
| DK-851 | Панель после первой реплики уезжает в прежний чат того же имени tmux | bug | P1 | 2026-09-07 | [tasks/archive/2026/DK-851.md](tasks/archive/2026/DK-851.md), `28e49aca6`, `2b2476328`, `b131c62bc`, `2e4ef0ee3`, `f6bd33e73`, `0fdd27118`, `aa0625d1c`, `ddcc49445` |
| DK-808 | Ревизия ядра и реестра скиллов стендом: вес падает, послушание держится [приёмка: mixed] | task | P1 | 2026-09-07 | [tasks/archive/2026/DK-808.md](tasks/archive/2026/DK-808.md) |
| DK-565 | Цель: мысль до первой правки хранится машинно, а правила проверяются прогоном | task | P1 | 2026-09-07 | [tasks/archive/2026/DK-565.md](tasks/archive/2026/DK-565.md) |
| DK-614 | Скилл board-chat: правила разговора диспетчера живут в devkit | task | P2 | 2026-09-07 | [tasks/archive/2026/DK-614.md](tasks/archive/2026/DK-614.md) |
| DK-859 | Новый чат в освободившемся окне tmux склеивается с архивными заходами прежних жильцов | bug | P1 | 2026-09-07 | [tasks/archive/2026/DK-859.md](tasks/archive/2026/DK-859.md) |
| DK-612 | Дашборд перестаёт приписывать правила к заданию сессии | task | P2 | 2026-09-08 | [tasks/archive/2026/DK-612.md](tasks/archive/2026/DK-612.md) |
| DK-861 | Кольцо закрытой задачи не сходится из-за брошенных планов субагентов | bug | P2 | 2026-09-08 | [tasks/archive/2026/DK-861.md](tasks/archive/2026/DK-861.md) |
| DK-870 | Конвейер гасит воронкой сессию, ждущую субагентов или приёмки человеком | bug | P1 | 2026-09-08 | [tasks/archive/2026/DK-870.md](tasks/archive/2026/DK-870.md) |
| DK-872 | Список чатов при возврате в разговор показывает старый состав | bug | P2 | 2026-09-08 | [tasks/archive/2026/DK-872.md](tasks/archive/2026/DK-872.md) |
| DK-696 | Панель показывает ждущие ответа задачи и ведёт прямо к вопросу [приёмка: mixed] | task | P2 | 2026-09-09 | [tasks/archive/2026/DK-696.md](tasks/archive/2026/DK-696.md), `9be21738a` |
| DK-864 | Вопрос человеку приходит текстом в чате, а не виджетом AskUserQuestion [приёмка: mixed] | task | P2 | 2026-09-09 | [tasks/archive/2026/DK-864.md](tasks/archive/2026/DK-864.md) |
| DK-882 | decide дописывает вариант ответа в заведённую развилку | task | P2 | 2026-09-09 | [tasks/archive/2026/DK-882.md](tasks/archive/2026/DK-882.md) |
| DK-571 | Фоновая команда мимо реестра сторожа: весть о её конце теряется | bug | P1 | 2026-09-09 | [tasks/archive/2026/DK-571.md](tasks/archive/2026/DK-571.md) |
| DK-588 | doctor --fix из подставного HOME уводит launchd-агентов машины | bug | P1 | 2026-09-09 | [tasks/archive/2026/DK-588.md](tasks/archive/2026/DK-588.md), `f7d9f082`, `de754658` |
| DK-847 | Список чатов панели держит только разговоры человека [приёмка: mixed] | task | P2 | 2026-09-09 | [tasks/archive/2026/DK-847.md](tasks/archive/2026/DK-847.md) |
| DK-888 | go:dashboard тесты красные на main: talk_state пуст у чата без хода | bug | P1 | 2026-09-10 | [tasks/archive/2026/DK-888.md](tasks/archive/2026/DK-888.md) |
| DK-880 | Правило разговора едет по собеседнику вместо метки задачи | task | P2 | 2026-09-10 | [tasks/archive/2026/DK-880.md](tasks/archive/2026/DK-880.md) |
| DK-510 | Сторож снаружи процесса поднимает упавшую сессию заново | task | P1 | 2026-09-10 | [tasks/archive/2026/DK-510.md](tasks/archive/2026/DK-510.md) |
| DK-893 | Плашка работы в чате не встаёт при открытии и гаснет на десятой минуте | bug | P1 | 2026-09-10 | [tasks/archive/2026/DK-893.md](tasks/archive/2026/DK-893.md) |
| DK-863 | Конец сессии засоряет ленту хвостом терминала и глотает реплику человека | bug | P2 | 2026-09-10 | [tasks/archive/2026/DK-863.md](tasks/archive/2026/DK-863.md) |
| DK-860 | Фиктивная запись реестра забирает имя окна у живого чата задачи | bug | P1 | 2026-09-10 | [tasks/archive/2026/DK-860.md](tasks/archive/2026/DK-860.md) |
| DK-899 | Оболочка снимает голову, которая ждёт машинного события | bug | P1 | 2026-09-10 | [tasks/archive/2026/DK-899.md](tasks/archive/2026/DK-899.md) |
| DK-914 | Сессия без задачи получает правила плана и отзывчивости, указатель зовёт скилл | bug | P2 | 2026-09-11 | [tasks/archive/2026/DK-914.md](tasks/archive/2026/DK-914.md) |
| DK-922 | Ответ человека возвращает строку в работу, а сессию задачи поднимать некому | bug | P1 | 2026-09-11 | [tasks/archive/2026/DK-922.md](tasks/archive/2026/DK-922.md) |
| DK-916 | Интервью идёт вглубь по кейсам, а внутренности уходят исполнителю [приёмка: mixed] | task | P1 | 2026-09-11 | [tasks/archive/2026/DK-916.md](tasks/archive/2026/DK-916.md) |
| DK-931 | Команда taskctl run поднимает голову задачи лестницей носителей | task | P1 | 2026-09-11 | [tasks/archive/2026/DK-931.md](tasks/archive/2026/DK-931.md) |
| DK-938 | Кнопка чата у цели открывает мёртвый груминг, реплика не доходит до «Входящих» | bug | P1 | 2026-09-11 | [tasks/archive/2026/DK-938.md](tasks/archive/2026/DK-938.md), `1279e699`, `4fdfd287`, `95ebdafc`, `c7cab464`, `66fe22dc`, `492870f1`, `752b552d`, `88847f6c`, `206f1f17` |
| DK-933 | LLD: взвод ребра «после», уровни цепочки и выстрел по слиянию кода | LLD | P1 | 2026-09-11 | [tasks/archive/2026/DK-933.md](tasks/archive/2026/DK-933.md) |
| DK-930 | agentctl wait ждёт слияния и закрытия строки, конца процесса и назначенного часа | task | P1 | 2026-09-11 | [tasks/archive/2026/DK-930.md](tasks/archive/2026/DK-930.md) |
| DK-935 | Кнопка и подъёмы дашборда запускают голову через taskctl run | task | P1 | 2026-09-11 | [tasks/archive/2026/DK-935.md](tasks/archive/2026/DK-935.md) |
| DK-943 | Ребро «после» снимается слиянием предпосылки | task | P1 | 2026-09-11 | [tasks/archive/2026/DK-943.md](tasks/archive/2026/DK-943.md) |
| DK-932 | Разряды «слияние:» и «закрытие:», close и merge поднимают припаркованных | task | P1 | 2026-09-11 | [tasks/archive/2026/DK-932.md](tasks/archive/2026/DK-932.md) |
| DK-947 | Выкат без человека сам доводит отметку smoke проверяющим другой модели | task | P1 | 2026-09-12 | [tasks/archive/2026/DK-947.md](tasks/archive/2026/DK-947.md) |
| DK-934 | Взведённая строка стартует сама по слиянию предпосылки | task | P1 | 2026-09-12 | [tasks/archive/2026/DK-934.md](tasks/archive/2026/DK-934.md) |
| DK-936 | Стенд трёх ожиданий на временном репозитории | task | P1 | 2026-09-12 | [tasks/archive/2026/DK-936.md](tasks/archive/2026/DK-936.md) |
| DK-940 | Команда chain строит цепочку уровнями | task | P1 | 2026-09-12 | [tasks/archive/2026/DK-940.md](tasks/archive/2026/DK-940.md) |
| DK-964 | Галочки вариантов груминга встают только после перезагрузки | bug | P2 | 2026-09-12 | [tasks/archive/2026/DK-964.md](tasks/archive/2026/DK-964.md) |
| DK-958 | Вычитка путает хвост «а не» с формой «не X, а Y» | bug | P2 | 2026-09-12 | [tasks/archive/2026/DK-958.md](tasks/archive/2026/DK-958.md) |
| DK-967 | Ворота ёмкости считают работой мёртвые окна tmux | bug | P1 | 2026-09-12 | [tasks/archive/2026/DK-967.md](tasks/archive/2026/DK-967.md) |
| DK-968 | Упавший прогон оставляет временное дерево, и ёмкость занята | bug | P1 | 2026-09-12 | [tasks/archive/2026/DK-968.md](tasks/archive/2026/DK-968.md) |
| DK-962 | Горячий список prose и пары вычитки без «ворот», «рубежа» и одушевления утилит | task | P2 | 2026-09-12 | [tasks/archive/2026/DK-962.md](tasks/archive/2026/DK-962.md) |
| DK-941 | Агент в чате взводит цепочку задач по просьбе человека | task | P1 | 2026-09-13 | [tasks/archive/2026/DK-941.md](tasks/archive/2026/DK-941.md) |
| DK-942 | Диалог цепочки на дашборде, список задач и номера уровней | task | P1 | 2026-09-13 | [tasks/archive/2026/DK-942.md](tasks/archive/2026/DK-942.md) |
| DK-979 | Ход с живой фоновой командой считается холостым, и воронка снимает голову | bug | P1 | 2026-09-13 | [tasks/archive/2026/DK-979.md](tasks/archive/2026/DK-979.md) |
| DK-966 | Воронка снимает голову по фантомным проходам от лишних отметок конца | bug | P0 | 2026-09-13 | [tasks/archive/2026/DK-966.md](tasks/archive/2026/DK-966.md) |
| DK-826 | Записи работы вымывают из реестра привязку живого разговора | bug | P1 | 2026-09-14 | [tasks/archive/2026/DK-826.md](tasks/archive/2026/DK-826.md), `7e62c763`, `c12d62c5`, `077266f1`, `411ee47c`, `8188cc35`, `68e6a884` |
| DK-793 | Стоп и перезапуск чата не спрашивают окно у живого клиента | bug | P1 | 2026-09-14 | [tasks/archive/2026/DK-793.md](tasks/archive/2026/DK-793.md) |
| DK-825 | Архив чата прячет разговор, а процесс в окне живёт дальше | bug | P1 | 2026-09-14 | [tasks/archive/2026/DK-825.md](tasks/archive/2026/DK-825.md) |
| DK-609 | Снятый шаг уходит из плана, а расхождение с делом ловит сторож | task | P2 | 2026-09-14 | [tasks/archive/2026/DK-609.md](tasks/archive/2026/DK-609.md) |
| DK-971 | Ход цикла цели в чате не кончается до стоп-маркера, а сторож видит движение самого цикла | task | P1 | 2026-09-14 | [tasks/archive/2026/DK-971.md](tasks/archive/2026/DK-971.md) |
| DK-992 | Опрос досок дашбордом множится под нагрузкой и валит машину | bug | P1 | 2026-09-14 | [tasks/archive/2026/DK-992.md](tasks/archive/2026/DK-992.md) |
| DK-978 | Чат без плана ловит сторож на втором ходе, а кольцо показывает ракету | task | P2 | 2026-09-14 | [tasks/archive/2026/DK-978.md](tasks/archive/2026/DK-978.md) |
| DK-996 | Скилл work-plan: критерий у пункта, чекпоинт и политика провала | task | P2 | 2026-09-15 | [tasks/archive/2026/DK-996.md](tasks/archive/2026/DK-996.md) |
| DK-852 | Голова разговора выглядит субагентом, и agentctl plan ей отказывает | bug | P1 | 2026-09-15 | [tasks/archive/2026/DK-852.md](tasks/archive/2026/DK-852.md) |
| DK-998 | Тест потолка кеша доски считает запуски, не дождавшись фонового подъёма | bug | P1 | 2026-09-15 | [tasks/archive/2026/DK-998.md](tasks/archive/2026/DK-998.md) |
| DK-1003 | Отбитая команда доски снимает привязку разговора к задаче | bug | P1 | 2026-09-15 | [tasks/archive/2026/DK-1003.md](tasks/archive/2026/DK-1003.md) |
| DK-974 | Обход развилки до парковки вопросом, вопрос без рекомендации отбивается | task | P1 | 2026-09-16 | [tasks/archive/2026/DK-974.md](tasks/archive/2026/DK-974.md) |
| DK-969 | Интервью показывает три состава кейсов, а правка идёт по номерам [приёмка: mixed] | task | P2 | 2026-09-16 | [tasks/archive/2026/DK-969.md](tasks/archive/2026/DK-969.md) |
| DK-1018 | Скилл chat вместо board-chat, строка хука открывает его на ярусе mini | task | P2 | 2026-09-16 | [tasks/archive/2026/DK-1018.md](tasks/archive/2026/DK-1018.md) |
| DK-1011 | Реплика в снятый чат поднимает сессию резюмом, пузыря «не доставлено» с повтором и отменой нет | bug | P1 | 2026-09-16 | [tasks/archive/2026/DK-1011.md](tasks/archive/2026/DK-1011.md) |
| DK-1026 | стенд devkitctl падает: .git/objects песочницы исчезает под обходом | bug | P1 | 2026-09-16 | [tasks/archive/2026/DK-1026.md](tasks/archive/2026/DK-1026.md) |
| DK-603 | regcheck засчитывает падение сборки базы как красноту теста | bug | P1 | 2026-09-16 | [tasks/archive/2026/DK-603.md](tasks/archive/2026/DK-603.md) |
| DK-1023 | тест ожидания goal-loop падает, когда отметка пишется в конце секунды | bug | P1 | 2026-09-16 | [tasks/archive/2026/DK-1023.md](tasks/archive/2026/DK-1023.md) |
| DK-1007 | Холостой прогон move --dry-run снимает привязку сессии к задаче | bug | P1 | 2026-09-17 | [tasks/archive/2026/DK-1007.md](tasks/archive/2026/DK-1007.md) |
| DK-467 | Маскировка токенов доктором рвёт экранирование и ломает settings.json | bug | P1 | 2026-09-17 | [tasks/archive/2026/DK-467.md](tasks/archive/2026/DK-467.md) |
| DK-630 | Настройку доставки реплики раскладывает доктор | task | P1 | 2026-09-17 | [tasks/archive/2026/DK-630.md](tasks/archive/2026/DK-630.md) |
| DK-597 | review resolve --push отказывает на ветке без upstream | bug | P2 | 2026-09-17 | [tasks/archive/2026/DK-597.md](tasks/archive/2026/DK-597.md) |
| DK-820 | Обкатка гоняет прозу как шаги при незакрытом блоке сценария вместо отказа | bug | P2 | 2026-09-17 | [tasks/archive/2026/DK-820.md](tasks/archive/2026/DK-820.md) |
| DK-123 | shipctl start в корп-контуре зовёт merge, которого там нет | bug | P2 | 2026-09-17 | [tasks/archive/2026/DK-123.md](tasks/archive/2026/DK-123.md) |
| DK-122 | Отказ «конвейер занят» не говорит, кто держит замок | task | P2 | 2026-09-17 | [tasks/archive/2026/DK-122.md](tasks/archive/2026/DK-122.md) |
| DK-509 | Рубеж символов на коммите не щадит testdata: снимок не закоммитить | bug | P2 | 2026-09-17 | [tasks/archive/2026/DK-509.md](tasks/archive/2026/DK-509.md) |
| DK-508 | CI не гоняет тесты модулей cmdout и secretctl | bug | P2 | 2026-09-17 | [tasks/archive/2026/DK-508.md](tasks/archive/2026/DK-508.md) |
| DK-970 | Панель чата после архива уходит в «Новый чат» вместо соседнего разговора | bug | P2 | 2026-09-17 | [tasks/archive/2026/DK-970.md](tasks/archive/2026/DK-970.md) |
| DK-719 | Открытая форма черновика после груминга не становится формой задачи | bug | P2 | 2026-09-17 | [tasks/archive/2026/DK-719.md](tasks/archive/2026/DK-719.md) |
| DK-1022 | Сторож калек на записи: слово из списка вне обратных кавычек получает подсказку с заменой | task | P2 | 2026-09-17 | [tasks/archive/2026/DK-1022.md](tasks/archive/2026/DK-1022.md) |
| DK-1024 | Сторож выборки prose: запись долгоживущего текста без эталонов в контексте отбивается подсказкой с командой и жанром | task | P2 | 2026-09-17 | [tasks/archive/2026/DK-1024.md](tasks/archive/2026/DK-1024.md) |
| DK-957 | Чат цели без плашки про отправку и строки про пустые «Входящие» | task | P1 | 2026-09-18 | [tasks/archive/2026/DK-957.md](tasks/archive/2026/DK-957.md) |
| DK-725 | Цель стоит первой в полосе равных, подтянутые задачи под ней | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-725.md](tasks/archive/2026/DK-725.md) |
| DK-398 | goal-start сверяет бюджет цели с остатком бакета до сброса | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-398.md](tasks/archive/2026/DK-398.md) |
| DK-620 | proofread: инвариант структуры в «Что не трогает», пара DK-428, проход страницы после пунктов | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-620.md](tasks/archive/2026/DK-620.md) |
| DK-618 | Корпус прозы: поля «форма» и «тип» у фрагмента, ключ sample --form, формат блока | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-618.md](tasks/archive/2026/DK-618.md) |
| DK-622 | check-prose.py: текст находки про перестройку с тем же утверждением и пометка в «Ход работы» | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-622.md](tasks/archive/2026/DK-622.md) |
| DK-1025 | Стенд по правилу ядра гоняет раскладку без ядра | bug | P1 | 2026-09-18 | [tasks/archive/2026/DK-1025.md](tasks/archive/2026/DK-1025.md) |
| DK-904 | Сорванный опрос tmux хоронит разговоры и обнуляет занятость задач | bug | P1 | 2026-09-18 | [tasks/archive/2026/DK-904.md](tasks/archive/2026/DK-904.md) |
| DK-889 | Полка ждущих держит архивные и отвеченные разговоры | bug | P2 | 2026-09-18 | [tasks/archive/2026/DK-889.md](tasks/archive/2026/DK-889.md) |
| DK-900 | Субагент затирает план родителя общей меткой agentctl plan | bug | P2 | 2026-09-18 | [tasks/archive/2026/DK-900.md](tasks/archive/2026/DK-900.md) |
| DK-1043 | Форма черновика выбирает исход записи: грумить или сразу выполнить [приёмка: mixed] | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-1043.md](tasks/archive/2026/DK-1043.md) |
| DK-1041 | Поиск с телефона гаснет вместе с клавиатурой при наборе и стирании | bug | P1 | 2026-09-18 | [tasks/archive/2026/DK-1041.md](tasks/archive/2026/DK-1041.md) |
| DK-396 | Сводка считает остановки конвейера по разрядам парковки | task | P1 | 2026-09-18 | [tasks/archive/2026/DK-396.md](tasks/archive/2026/DK-396.md) |
| DK-472 | Процедура записи чистого вердикта в board-ship и промтах ревьювера | task | P1 | 2026-09-18 | [tasks/archive/2026/DK-472.md](tasks/archive/2026/DK-472.md) |
| DK-631 | Тесты привязки и гигиена реестра | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-631.md](tasks/archive/2026/DK-631.md) |
| DK-457 | Отказ съёмщика квоты оставляет след: панель файлом, версии в тексте | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-457.md](tasks/archive/2026/DK-457.md) |
| DK-986 | Вкладка дашборда греет машину: опросы мимо видимости и вечные анимации | bug | P2 | 2026-09-18 | [tasks/archive/2026/DK-986.md](tasks/archive/2026/DK-986.md) |
| DK-822 | Дашборд поднимается одной строкой установки devkit | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-822.md](tasks/archive/2026/DK-822.md) |
| DK-650 | Ранг в форме задачи расходится со списком у задач с хвостом поправок | bug | P2 | 2026-09-18 | [tasks/archive/2026/DK-650.md](tasks/archive/2026/DK-650.md) |
| DK-894 | shipctl выбирает команду выката по путям диффа задачи | task | P2 | 2026-09-18 | [tasks/archive/2026/DK-894.md](tasks/archive/2026/DK-894.md) |
| DK-449 | prompt-test для формы DK-444: сценарии черновика и файла задачи на стенде | task | P2 | 2026-09-19 | [tasks/archive/2026/DK-449.md](tasks/archive/2026/DK-449.md) |
| DK-1059 | Потолок go test в parallel.py не поспевает за выросшим dashboard | bug | P2 | 2026-09-19 | [tasks/archive/2026/DK-1059.md](tasks/archive/2026/DK-1059.md) |
| DK-464 | proofread правит машинные строки раздела «Ход работы» | bug | P2 | 2026-09-19 | [tasks/archive/2026/DK-464.md](tasks/archive/2026/DK-464.md) |
| DK-1055 | obeycheck --task пишет след в дерево, названное --devkit | bug | P2 | 2026-09-19 | [tasks/archive/2026/DK-1055.md](tasks/archive/2026/DK-1055.md) |
| DK-1060 | shipctl двигает метку выката при включённой подписи тегов | bug | P0 | 2026-09-19 | [tasks/archive/2026/DK-1060.md](tasks/archive/2026/DK-1060.md) |
| DK-887 | Сторож прозы не меряет машинные строки файла задачи как прозу | bug | P2 | 2026-09-19 | [tasks/archive/2026/DK-887.md](tasks/archive/2026/DK-887.md) |
| DK-1062 | poc_chatwarm.mjs не завершается, живой polling списка чатов держит node | bug | P1 | 2026-09-19 | [tasks/archive/2026/DK-1062.md](tasks/archive/2026/DK-1062.md) |
| DK-812 | review clean записывает чистый вердикт второго круга | bug | P2 | 2026-09-19 | [tasks/archive/2026/DK-812.md](tasks/archive/2026/DK-812.md) |
| DK-1054 | Экран задачи получает дату движения строки, поля строки сверяет тест | bug | P2 | 2026-09-19 | [tasks/archive/2026/DK-1054.md](tasks/archive/2026/DK-1054.md) |
| DK-1063 | poc_deadraise.mjs и poc_bench_chat.mjs не завершаются, тот же живой polling | bug | P1 | 2026-09-19 | [tasks/archive/2026/DK-1063.md](tasks/archive/2026/DK-1063.md) |
| DK-1064 | TestStaticPulseRing и TestChatOutboxQueueSendsItself скрыты зависанием, настоящие баги | bug | P1 | 2026-09-19 | [tasks/archive/2026/DK-1064.md](tasks/archive/2026/DK-1064.md) |
| DK-881 | Правило плана называет порог повода и не просит плана на один ответ | task | P2 | 2026-09-20 | [tasks/archive/2026/DK-881.md](tasks/archive/2026/DK-881.md) |
| DK-689 | README taskctl не говорит, что обкатка режет блок сценария построчно | bug | P2 | 2026-09-20 | [tasks/archive/2026/DK-689.md](tasks/archive/2026/DK-689.md) |
| DK-1056 | След стенда с разбором судьи проходит рубеж символов без правки руками | task | P2 | 2026-09-20 | [tasks/archive/2026/DK-1056.md](tasks/archive/2026/DK-1056.md) |
| DK-1058 | Машинные строки файла задачи после правки сверяет хук, а не перечень в промпте | task | P2 | 2026-09-20 | [tasks/archive/2026/DK-1058.md](tasks/archive/2026/DK-1058.md) |
| DK-1052 | dashboard secret не печатает токен агентской сессии | task | P2 | 2026-09-20 | [tasks/archive/2026/DK-1052.md](tasks/archive/2026/DK-1052.md) |
| DK-1057 | Фикстурный проект стенда проходит taskctl lint | task | P2 | 2026-09-20 | [tasks/archive/2026/DK-1057.md](tasks/archive/2026/DK-1057.md) |
| DK-1032 | Указатель на скилл chat приходит хуком по транскрипту, а не в каждой реплике | task | P3 | 2026-09-20 | [tasks/archive/2026/DK-1032.md](tasks/archive/2026/DK-1032.md) |
| DK-902 | Цель: снятие блокировки поднимает ждущих, конвейер не встаёт на ожидании | task | P1 | 2026-09-20 | [tasks/archive/2026/DK-902.md](tasks/archive/2026/DK-902.md) |
| DK-911 | Этап задачи ставит инструмент, а не память диспетчера | task | P1 | 2026-09-20 | [tasks/archive/2026/DK-911.md](tasks/archive/2026/DK-911.md) |
| DK-1081 | Проверяющий субагент ложится этапом «разработка», и ворота close сверяют его с ним самим | bug | P1 | 2026-09-20 | [tasks/archive/2026/DK-1081.md](tasks/archive/2026/DK-1081.md) |
| DK-910 | taskctl list и show печатают живой этап задачи и признак «брошена» | task | P1 | 2026-09-20 | [tasks/archive/2026/DK-910.md](tasks/archive/2026/DK-910.md) |
| DK-912 | taskctl spend сводит токены задачи по этапам из транскриптов | task | P1 | 2026-09-20 | [tasks/archive/2026/DK-912.md](tasks/archive/2026/DK-912.md) |
| DK-913 | taskctl spend считает оркестрацию, постановку, фон и стенд сквозными статьями | task | P1 | 2026-09-20 | [tasks/archive/2026/DK-913.md](tasks/archive/2026/DK-913.md) |
| DK-1088 | Привязка сессии к цели пишется в реестр чатов при старте цикла, срез считает «фон» после конца цикла | bug | P1 | 2026-09-21 | [tasks/archive/2026/DK-1088.md](tasks/archive/2026/DK-1088.md) |
| DK-909 | Цель: этап задачи виден со строки доски, а токены сводятся по этапам | task | P1 | 2026-09-21 | [tasks/archive/2026/DK-909.md](tasks/archive/2026/DK-909.md) |
| DK-999 | TestFeedTailSkipsWholeJournals красит по нагрузке машины | bug | P1 | 2026-09-22 | [tasks/archive/2026/DK-999.md](tasks/archive/2026/DK-999.md) |
| DK-1130 | Тест markdown дашборда не знает про inlineCodeSpan, TestMarkdownBlocks красный на main | bug | P1 | 2026-09-23 | [tasks/archive/2026/DK-1130.md](tasks/archive/2026/DK-1130.md) |
| DK-1122 | Стена прогона померена на -j 3, 4, 5 и 8, потолок длительности стоит по замеру | task | P1 | 2026-09-23 | [tasks/archive/2026/DK-1122.md](tasks/archive/2026/DK-1122.md) |
| DK-908 | Тест свежести снимка квоты краснеет под нагрузкой параллельного прогона | bug | P1 | 2026-09-23 | [tasks/archive/2026/DK-908.md](tasks/archive/2026/DK-908.md) |
| DK-764 | Тесты со стенным потолком времени валят чужие слияния под нагрузкой | bug | P1 | 2026-09-23 | [tasks/archive/2026/DK-764.md](tasks/archive/2026/DK-764.md) |
| DK-1132 | Юнит рендера ленты вырезает из статики все нужные функции, go:dashboard зелёный | bug | P0 | 2026-09-23 | [tasks/archive/2026/DK-1132.md](tasks/archive/2026/DK-1132.md) |
| DK-972 | LLD: шаблоны планов организации задают этапы вместо прозы скиллов [приёмка: user] | LLD | P1 | 2026-09-23 | [tasks/archive/2026/DK-972.md](tasks/archive/2026/DK-972.md), `390988668`, `8b3247233`, `a1be05727` |
| DK-1127 | Нагрузочные черновики закрываются замером после выката бюджета машины | task | P1 | 2026-09-24 | [tasks/archive/2026/DK-1127.md](tasks/archive/2026/DK-1127.md) |
| DK-879 | Служебный чат подписан задачей и ролью без haiku, чип не дублирует номер, полоса чипов уже [приёмка: mixed] | task | P1 | 2026-09-24 | [tasks/archive/2026/DK-879.md](tasks/archive/2026/DK-879.md) |
| DK-1128 | poc_panel.mjs: тест смешанной ленты субагента ломает весь прогон стенда | bug | P1 | 2026-09-24 | [tasks/archive/2026/DK-1128.md](tasks/archive/2026/DK-1128.md) |
| DK-746 | Замер ленты дашборда валит слияние на загруженной машине | bug | P1 | 2026-09-24 | [tasks/archive/2026/DK-746.md](tasks/archive/2026/DK-746.md) |
| DK-1038 | Тест цены холостого хода хука chat_in валит слияния под нагрузкой | bug | P1 | 2026-09-24 | [tasks/archive/2026/DK-1038.md](tasks/archive/2026/DK-1038.md) |
| DK-1125 | Итоги прогона по компонентам ложатся в журнал, слияния от чужой красноты считаются командой | task | P1 | 2026-09-24 | [tasks/archive/2026/DK-1125.md](tasks/archive/2026/DK-1125.md) |
| DK-845 | Тест цепочки askpass мигает под нагрузкой полного прогона | bug | P1 | 2026-09-24 | [tasks/archive/2026/DK-845.md](tasks/archive/2026/DK-845.md) |
| DK-1135 | Замер тёплого опроса кольца валит слияние на загруженной машине | bug | P1 | 2026-09-24 | [tasks/archive/2026/DK-1135.md](tasks/archive/2026/DK-1135.md) |
| DK-1161 | Отметка обкатки не гаснет от коммита файла соседней задачи | bug | P1 | 2026-09-25 | [tasks/archive/2026/DK-1161.md](tasks/archive/2026/DK-1161.md) |
| DK-685 | Ворот обкатки стоит на move check, а close и merge его минуют | bug | P1 | 2026-09-25 | [tasks/archive/2026/DK-685.md](tasks/archive/2026/DK-685.md) |
| DK-1126 | Новый тест меряет факт вместо стенного времени, образец стоит в стандарте, а сторож смотрит дифф | task | P1 | 2026-09-25 | [tasks/archive/2026/DK-1126.md](tasks/archive/2026/DK-1126.md) |
| DK-669 | Браузерные тесты дашборда мигают под параллельной нагрузкой машины | bug | P1 | 2026-09-25 | [tasks/archive/2026/DK-669.md](tasks/archive/2026/DK-669.md) |
| DK-1124 | Прогон слияния идёт пониженным приоритетом, дашборд и терминал не голодают | task | P1 | 2026-09-25 | [tasks/archive/2026/DK-1124.md](tasks/archive/2026/DK-1124.md) |
| DK-1123 | Потолок параллельности один на прогон и раздан компонентам внутрь | task | P1 | 2026-09-25 | [tasks/archive/2026/DK-1123.md](tasks/archive/2026/DK-1123.md) |
| DK-1158 | Скилл chat называет канал вопроса человеку | bug | P2 | 2026-09-25 | [tasks/archive/2026/DK-1158.md](tasks/archive/2026/DK-1158.md) |
| DK-1160 | Цикл цели поднимается после смерти своего носителя | task | P1 | 2026-09-25 | [tasks/archive/2026/DK-1160.md](tasks/archive/2026/DK-1160.md) |
| DK-1121 | Команды разбора не делают чат работой строки, кнопка запуска остаётся | bug | P1 | 2026-09-25 | [tasks/archive/2026/DK-1121.md](tasks/archive/2026/DK-1121.md) |
| DK-937 | Интервью обходит проект и возражает до первого вопроса [приёмка: mixed] | task | P1 | 2026-09-25 | [tasks/archive/2026/DK-937.md](tasks/archive/2026/DK-937.md) |
| DK-1157 | Работа поднимается после смерти сессий, включая перезагрузку машины [приёмка: user] | task | P1 | 2026-09-25 | [tasks/archive/2026/DK-1157.md](tasks/archive/2026/DK-1157.md) |
| DK-1163 | Утилиты devkit заходят в защищённые папки macOS и спамят диалогами TCC | bug | P1 | 2026-09-25 | [tasks/archive/2026/DK-1163.md](tasks/archive/2026/DK-1163.md) |
| DK-1164 | Ревьювер идёт ярусом исполнителя, спуск на ступень снят | task | P2 | 2026-09-25 | [tasks/archive/2026/DK-1164.md](tasks/archive/2026/DK-1164.md) |
| DK-1120 | Команда и ссылка агента в ленте копируются кнопкой и открываются тапом [приёмка: mixed] | task | P2 | 2026-09-25 | [tasks/archive/2026/DK-1120.md](tasks/archive/2026/DK-1120.md) |
| DK-1162 | Потолок проверяющих сессий с полным прогоном одновременно | task | P1 | 2026-09-25 | [tasks/archive/2026/DK-1162.md](tasks/archive/2026/DK-1162.md), `2790e255e`, `bb69dc576`, `632bed50b`, `d624131c3` |
| DK-1179 | LLD: якоря архитектуры и стиля: разделы скелетов, развилка «кандидат в стандарт», шапка карты и абзац ядра | LLD | P1 | 2026-09-26 | [tasks/archive/2026/DK-1179.md](tasks/archive/2026/DK-1179.md) |
| DK-1181 | Доктор ставит находки на docs/ARCHITECTURE.md и docs/STYLEGUIDE.md, кладёт скелеты по --fix, карта несёт ссылки шапкой | task | P1 | 2026-09-26 | [tasks/archive/2026/DK-1181.md](tasks/archive/2026/DK-1181.md) |
| DK-1182 | Доктор называет язык проекта без конфига форматтера или линтера находкой без автопочинки | task | P1 | 2026-09-26 | [tasks/archive/2026/DK-1182.md](tasks/archive/2026/DK-1182.md) |
| DK-1180 | Ревью, интервью и определения агентов сверяют правку с docs/ARCHITECTURE.md и docs/STYLEGUIDE.md | task | P1 | 2026-09-26 | [tasks/archive/2026/DK-1180.md](tasks/archive/2026/DK-1180.md) |
| DK-1178 | Цель: архитектура и стиль проекта записаны якорями и держат правки агентов | task | P1 | 2026-09-26 | [tasks/archive/2026/DK-1178.md](tasks/archive/2026/DK-1178.md) |
| DK-1193 | Запись ожидания залипает этапом поверх идущей работы | bug | P2 | 2026-09-27 | [tasks/archive/2026/DK-1193.md](tasks/archive/2026/DK-1193.md) |
| DK-892 | Блок вопроса в ограждении кода приходит человеку без галочек [приёмка: mixed] | bug | P2 | 2026-09-27 | [tasks/archive/2026/DK-892.md](tasks/archive/2026/DK-892.md) |
| DK-1194 | Реплика в чат задачи без живой головы лежит без подъёма и без зова | bug | P1 | 2026-09-28 | [tasks/archive/2026/DK-1194.md](tasks/archive/2026/DK-1194.md) |
| DK-1187 | Отметка подхвата ищется подстрокой и совпадает с часами машины | bug | P1 | 2026-09-28 | [tasks/archive/2026/DK-1187.md](tasks/archive/2026/DK-1187.md) |
| DK-1217 | Кеш сборки Go возвращается в прогон свежего дерева | task | P1 | 2026-09-28 | [tasks/archive/2026/DK-1217.md](tasks/archive/2026/DK-1217.md) |
| DK-1184 | Смоук молчания скрытой вкладки мигает под нагрузкой полного прогона | bug | P1 | 2026-09-29 | [tasks/archive/2026/DK-1184.md](tasks/archive/2026/DK-1184.md) |
| DK-1168 | taskctl list не проседает внутри одной фазы одного прогона | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-1168.md](tasks/archive/2026/DK-1168.md) |
| DK-1219 | Потолок параллельных прогонов накрывает прямой go test и unittest | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-1219.md](tasks/archive/2026/DK-1219.md) |
| DK-1142 | Набор шаблонов плана kit/plans: task, bug, lld, poc и парсер | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-1142.md](tasks/archive/2026/DK-1142.md) |
| DK-1205 | Список показывает последний этап у всякой задачи, тронутой агентом | task | P2 | 2026-09-29 | [tasks/archive/2026/DK-1205.md](tasks/archive/2026/DK-1205.md) |
| DK-1229 | Наклейки очереди слияний пишутся без замка конвейера | bug | P1 | 2026-09-29 | [tasks/archive/2026/DK-1229.md](tasks/archive/2026/DK-1229.md) |
| DK-1236 | План перекладывается тем же ходом, сторож не будит сессию ради записи | bug | P2 | 2026-09-29 | [tasks/archive/2026/DK-1236.md](tasks/archive/2026/DK-1236.md) |
| DK-1230 | Python-стенды скиллов не признаются замером стенного времени | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-1230.md](tasks/archive/2026/DK-1230.md) |
| DK-1218 | Очередь слияний живёт в devkit, merge ждёт замок, а отбитая чужой краснотой ветка встаёт в хвост | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-1218.md](tasks/archive/2026/DK-1218.md) |
| DK-1084 | Цель: прогон слияния не валит чужие слияния и не давит машину | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-1084.md](tasks/archive/2026/DK-1084.md) |
| DK-1119 | Этап задачи в строке списка и на форме дашборда по макету 2a и 2b [приёмка: mixed] | task | P2 | 2026-09-29 | [tasks/archive/2026/DK-1119.md](tasks/archive/2026/DK-1119.md) |
| DK-920 | Вход в Claude Design делается с плашки дашборда [приёмка: mixed] | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-920.md](tasks/archive/2026/DK-920.md) |
| DK-1191 | Подъём чата после ответа на вопрос возвращает привязку к задаче | bug | P2 | 2026-09-29 | [tasks/archive/2026/DK-1191.md](tasks/archive/2026/DK-1191.md) |
| DK-1204 | Ответ на вопрос гасит признак ожидания, плашка называет задачу и время | bug | P2 | 2026-09-29 | [tasks/archive/2026/DK-1204.md](tasks/archive/2026/DK-1204.md) |
| DK-1177 | выбор моделей чата показывает opus дважды | bug | P2 | 2026-09-29 | [tasks/archive/2026/DK-1177.md](tasks/archive/2026/DK-1177.md) |
| DK-1116 | Ярус проверяющего берётся одним кодом, модель для повтора стоит в отказе close | task | P1 | 2026-09-29 | [tasks/archive/2026/DK-1116.md](tasks/archive/2026/DK-1116.md) |
| DK-1237 | Ожидание очереди не закрывается слиянием и подменяет этап в строке | bug | P2 | 2026-09-29 | [tasks/archive/2026/DK-1237.md](tasks/archive/2026/DK-1237.md) |
| DK-1243 | Сторож плана блокирует ход только по напоминанию, сказанному на входе | bug | P2 | 2026-09-30 | [tasks/archive/2026/DK-1243.md](tasks/archive/2026/DK-1243.md) |
| DK-1169 | Вопрос человеку в живом заходе идёт диалогом выбора, форму называет команда [приёмка: mixed] | task | P2 | 2026-09-30 | [tasks/archive/2026/DK-1169.md](tasks/archive/2026/DK-1169.md) |
| DK-1233 | Полка ждущих держит признак ожидания закрытой задачи | bug | P2 | 2026-09-30 | [tasks/archive/2026/DK-1233.md](tasks/archive/2026/DK-1233.md) |
| DK-1254 | После старта форма задачи не дорисовывает этап: обход доски идёт раньше записи | bug | P2 | 2026-09-30 | [tasks/archive/2026/DK-1254.md](tasks/archive/2026/DK-1254.md) |
| DK-1199 | Запись «снята» с задачей читается дашбордом как ведущая привязка чата | bug | P2 | 2026-09-30 | [tasks/archive/2026/DK-1199.md](tasks/archive/2026/DK-1199.md) |
| DK-1009 | Чат цели идёт дорогой задачи: сессия первой репликой, запуск лестницей носителей | task | P1 | 2026-09-30 | [tasks/archive/2026/DK-1009.md](tasks/archive/2026/DK-1009.md) |
| DK-1072 | Исполнитель работает в переданном дереве, а след мимо дерева отбивает сторож | bug | P1 | 2026-09-30 | [tasks/archive/2026/DK-1072.md](tasks/archive/2026/DK-1072.md) |
| DK-1262 | Тикет трекера входит на доску черновиком и проходит груминг [приёмка: mixed] | task | P1 | 2026-10-01 | [tasks/archive/2026/DK-1262.md](tasks/archive/2026/DK-1262.md) |
| DK-1272 | Третья подписка routerai со своей лестницей ярусов и съёмщиком трат | task | P0 | 2026-10-02 | [tasks/archive/2026/DK-1272.md](tasks/archive/2026/DK-1272.md) |
| DK-536 | review add из чужого дерева молча пишет замечание в свой чекаут | bug | P1 | 2026-10-02 | [tasks/archive/2026/DK-536.md](tasks/archive/2026/DK-536.md) |
| DK-1263 | съёмка квоты не копит осиротевшие tmux-сессии | bug | P0 | 2026-10-03 | [tasks/archive/2026/DK-1263.md](tasks/archive/2026/DK-1263.md) |
| DK-1286 | Подъём без хуков паркуется находкой, заготовка уходит по мёртвому tmux | task | P2 | 2026-10-03 | [tasks/archive/2026/DK-1286.md](tasks/archive/2026/DK-1286.md) |
| DK-1295 | Битая ссылка в kit/skills/board-groom/SKILL.md:107 | bug | P3 | 2026-10-03 | [tasks/archive/2026/DK-1295.md](tasks/archive/2026/DK-1295.md) |
| DK-350 | Дашборд: форма заведения помнит черновики, лишние поля гасятся | bug | P1 | 2026-10-03 | [tasks/archive/2026/DK-350.md](tasks/archive/2026/DK-350.md) |
| DK-1292 | запуск задачи поднимает чат мимо харнеса вердикта | bug | P1 | 2026-10-06 | [tasks/archive/2026/DK-1292.md](tasks/archive/2026/DK-1292.md) |
| DK-1281 | выбор модели в чате называет квоту и поднимает разговор на ней | task | P1 | 2026-10-06 | [tasks/archive/2026/DK-1281.md](tasks/archive/2026/DK-1281.md), `855b58bce`, `ac5189424`, `a5a92210d`, `22e5ad478` |
| DK-1301 | Подключение подписки mimo четвёртым харнесом | task | P1 | 2026-10-06 | [tasks/archive/2026/DK-1301.md](tasks/archive/2026/DK-1301.md) |
| DK-1307 | Съёмщик панели берёт не тот claude из профиля логин-оболочки | bug | P1 | 2026-10-06 | [tasks/archive/2026/DK-1307.md](tasks/archive/2026/DK-1307.md) |
| DK-1304 | Использование Token Plan в блоке квоты дашборда | task | P2 | 2026-10-07 | [tasks/archive/2026/DK-1304.md](tasks/archive/2026/DK-1304.md) |
| DK-1298 | Модели чата сверх лестницы подписки | task | P2 | 2026-10-07 | [tasks/archive/2026/DK-1298.md](tasks/archive/2026/DK-1298.md), `1c5454241`, `d3141c737`, `abc904ed1`, `f38e81a70`, `272507dfb`, `f802b302d`, `5b0915b55` |
| DK-796 | Калитка пуша не признаёт доску в подкаталоге корп-контура | bug | P1 | 2026-10-07 | [tasks/archive/2026/DK-796.md](tasks/archive/2026/DK-796.md) |
| DK-839 | Заказ конвейера перекрывает вопрос человеку из строки в Backlog | bug | P1 | 2026-10-07 | [tasks/archive/2026/DK-839.md](tasks/archive/2026/DK-839.md) |
| DK-1176 | Доводка DK-470: taskctl show разыменовывает ссылку строки [долг] | task | P2 | 2026-10-07 | [tasks/archive/2026/DK-1176.md](tasks/archive/2026/DK-1176.md) |
| DK-1309 | Расход прогонов стенда доходит до свода и сходится с журналом | task | P2 | 2026-10-08 | [tasks/archive/2026/DK-1309.md](tasks/archive/2026/DK-1309.md) |
| DK-1227 | Скилл недельного разбора конвейера: расход, отказы, простой, накопитель | task | P1 | 2026-10-08 | [tasks/archive/2026/DK-1227.md](tasks/archive/2026/DK-1227.md) |
| DK-1328 | Реплика человека в ленте несёт приписку о недоставке | task | P2 | 2026-10-08 | [tasks/archive/2026/DK-1328.md](tasks/archive/2026/DK-1328.md) |
| DK-1322 | исход очереди слияний доводится до исполнителя | task | P0 | 2026-10-09 | [tasks/archive/2026/DK-1322.md](tasks/archive/2026/DK-1322.md) |
| DK-1321 | падение хода скрыто последующим уведомлением простоя | task | P0 | 2026-10-10 | [tasks/archive/2026/DK-1321.md](tasks/archive/2026/DK-1321.md) |
| DK-1324 | рядовой пуш проходит без спроса у человека | task | P0 | 2026-10-10 | [tasks/archive/2026/DK-1324.md](tasks/archive/2026/DK-1324.md) |
| DK-1312 | Длинный заход с простоями не платит мегатокены за перезапись префикса [приёмка: mixed] | task | P2 | 2026-10-10 | [tasks/archive/2026/DK-1312.md](tasks/archive/2026/DK-1312.md) |
| DK-1335 | Судья живости читает реестр ~/.claude/sessions, а сессии пишутся в каталог подписки | bug | P1 | 2026-10-10 | [tasks/archive/2026/DK-1335.md](tasks/archive/2026/DK-1335.md) |
| DK-1300 | разрешение клиента показывается блоком панели и ответ доезжает в окно | task | P1 | 2026-10-10 | [tasks/archive/2026/DK-1300.md](tasks/archive/2026/DK-1300.md) |
| DK-1351 | Тест связки ключей виснет на авторизации и держит слияния | bug | P1 | 2026-10-11 | [tasks/archive/2026/DK-1351.md](tasks/archive/2026/DK-1351.md) |
| DK-624 | Скилл board-debt: долг у диффа идёт следующей задачей исполнителя [приёмка: mixed] | task | P2 | 2026-10-11 | [tasks/archive/2026/DK-624.md](tasks/archive/2026/DK-624.md) |
| DK-1317 | швы конвейера: хвосты долга и двойной заход | task | P0 | 2026-10-12 | [tasks/archive/2026/DK-1317.md](tasks/archive/2026/DK-1317.md) |
| DK-1323 | дежурный агент разбирает неизвестные отказы конвейера | task | P0 | 2026-10-12 | [tasks/archive/2026/DK-1323.md](tasks/archive/2026/DK-1323.md) |
| DK-1235 | Галочки вопроса рисуются из признака ожидания, а не из текста реплики | bug | P2 | 2026-10-12 | [tasks/archive/2026/DK-1235.md](tasks/archive/2026/DK-1235.md) |
| DK-1349 | Реплика «кэш» падает в чаты, агенты не знают, что отвечать | bug | P1 | 2026-10-12 | [tasks/archive/2026/DK-1349.md](tasks/archive/2026/DK-1349.md) |
| DK-1350 | снимок квоты мимо не освежается: secretctl set нет [приёмка: mixed] | bug | P2 | 2026-10-12 | [tasks/archive/2026/DK-1350.md](tasks/archive/2026/DK-1350.md) |
| DK-1362 | Часы простоя cachekeep сбрасываются продлевающим ходом | bug | P1 | 2026-10-13 | [tasks/archive/2026/DK-1362.md](tasks/archive/2026/DK-1362.md), `2879bca99`, `73789da2e`, `cf6a0c01e`, `281b4ff4e`, `a8219c02b`, `da5a4dd81`, `7a38de35e`, `6bcbfa238` |
| DK-1361 | молчащая сессия на этапе не поднимается: lift берёт только брошенную | task | P0 | 2026-10-13 | [tasks/archive/2026/DK-1361.md](tasks/archive/2026/DK-1361.md) |
| DK-1364 | голова без имени харнеса берёт default машинного слоя, а не хардкод | bug | P1 | 2026-10-13 | [tasks/archive/2026/DK-1364.md](tasks/archive/2026/DK-1364.md) |
| DK-1271 | подъём чата дефолтной подписки не зависит от окружения serve | bug | P1 | 2026-10-13 | [tasks/archive/2026/DK-1271.md](tasks/archive/2026/DK-1271.md) |
| DK-1326 | Цель: конвейер поднимается сам | task | P0 | 2026-10-13 | [tasks/archive/2026/DK-1326.md](tasks/archive/2026/DK-1326.md) |
| DK-1356 | board-task: шаг board-debt не зовётся при сдаче поездом и тиком сторожка | bug | P2 | 2026-10-14 | [tasks/archive/2026/DK-1356.md](tasks/archive/2026/DK-1356.md) |
| DK-1374 | Вопрос человеку в чате встаёт отдельным блоком вместо текста с галочками [приёмка: mixed] | bug | P2 | 2026-10-14 | [tasks/archive/2026/DK-1374.md](tasks/archive/2026/DK-1374.md) |
| DK-1379 | Застрявшая реплика висит над лентой и показывается в чужих разговорах | bug | P1 | 2026-10-14 | [tasks/archive/2026/DK-1379.md](tasks/archive/2026/DK-1379.md) |
| DK-1380 | Вопрос из чужого проекта доезжает разговору без галочек | bug | P2 | 2026-10-14 | [tasks/archive/2026/DK-1380.md](tasks/archive/2026/DK-1380.md) |
| DK-662 | Диспетчер цели и пачки пересоздаётся по порогу контекста [приёмка: mixed] | task | P1 | 2026-10-17 | [tasks/archive/2026/DK-662.md](tasks/archive/2026/DK-662.md) |
| DK-828 | Простоявший чат дашборда снимается сам по сроку жизни | task | P1 | 2026-10-18 | [tasks/archive/2026/DK-828.md](tasks/archive/2026/DK-828.md) |
| DK-1390 | Продление кэша пингует без остановки и платит за мёртвый кэш | bug | P2 | 2026-10-18 | [tasks/archive/2026/DK-1390.md](tasks/archive/2026/DK-1390.md) |
| DK-499 | Рубеж длинного вывода Bash: в контекст выжимка, полный текст файлом | task | P1 | 2026-10-18 | [tasks/archive/2026/DK-499.md](tasks/archive/2026/DK-499.md) |
| DK-1396 | Слияния валятся о смоук молчания скрытой вкладки | bug | P2 | 2026-10-18 | [tasks/archive/2026/DK-1396.md](tasks/archive/2026/DK-1396.md) |
| DK-1359 | Профиль Codex подключает правила и навыки devkit | task | P2 | 2026-10-18 | [tasks/archive/2026/DK-1359.md](tasks/archive/2026/DK-1359.md) |
| DK-1403 | длинные вставки и несколько скриншотов отправляются вложениями | task | P1 | 2026-10-18 | [tasks/archive/2026/DK-1403.md](tasks/archive/2026/DK-1403.md) |
| DK-1399 | Доставка строки чата в мёртвое окно отбивается вечно и молча | bug | P1 | 2026-10-18 | [tasks/archive/2026/DK-1399.md](tasks/archive/2026/DK-1399.md) |
| DK-1414 | Дашборд сам догоняет доску проекта из origin | task | P2 | 2026-10-22 | [tasks/archive/2026/DK-1414.md](tasks/archive/2026/DK-1414.md) |
| DK-1001 | Пакет dashboard красит на -count 3 целиком, врозь зелёный [долг] | bug | P3 | 2026-10-22 | [tasks/archive/2026/DK-1001.md](tasks/archive/2026/DK-1001.md) |
| DK-1416 | board-draft сохраняет фактуру обсуждения и полную структуру | task | P3 | 2026-10-22 | [tasks/archive/2026/DK-1416.md](tasks/archive/2026/DK-1416.md), `3101850ad` |
| DK-1325 | Группы слияния проверяются и публикуются единым составом [приёмка: user] | LLD | P2 | 2026-10-22 | [tasks/archive/2026/DK-1325.md](tasks/archive/2026/DK-1325.md) |
| DK-1388 | Дашборд показывает загрузку машины кольцами и разделом ресурсов [приёмка: mixed] | task | P2 | 2026-10-22 | [tasks/archive/2026/DK-1388.md](tasks/archive/2026/DK-1388.md) |
| DK-1378 | Лента чатов показывает текстом вызовы инструментов [приёмка: mixed] | bug | P2 | 2026-10-22 | [tasks/archive/2026/DK-1378.md](tasks/archive/2026/DK-1378.md), `082ef64f7`, `092a8574b`, `fb21b5d2d`, `3d0f3000f`, `d238be76b`, `61f77118e`, `3e29f4fb1`, `1221b35c8` |
| DK-078 | агентские сценарии с подменённым HOME: тильда в путях раскрывается уже по временному HOME, писать полный путь [долг] | task | P3 | 2026-10-23 | [tasks/archive/2026/DK-078.md](tasks/archive/2026/DK-078.md) |
| DK-1363 | taskctl close не спрашивает отметку smoke у выката | bug | P1 | 2026-10-23 | [tasks/archive/2026/DK-1363.md](tasks/archive/2026/DK-1363.md) |
| DK-1337 | [dashboard] В списке задач не отображается дата | bug | P1 | 2026-10-23 | [tasks/archive/2026/DK-1337.md](tasks/archive/2026/DK-1337.md) |
| DK-1333 | Незапушенный код main роняет слияние через фикстный тест линты | bug | P1 | 2026-10-23 | [tasks/archive/2026/DK-1333.md](tasks/archive/2026/DK-1333.md) |
| DK-1282 | профиль новой подписки закрывает онбординг до первого подъёма | task | P1 | 2026-10-24 | [tasks/archive/2026/DK-1282.md](tasks/archive/2026/DK-1282.md) |
| DK-1422 | LLD: основной чат диспетчера для задачи и цели | LLD | P1 | 2026-10-24 | [tasks/archive/2026/DK-1422.md](tasks/archive/2026/DK-1422.md) |
| DK-1413 | Постановка проверена на трёх задачах, выводы внесены в DK-1318 | task | P1 | 2026-10-24 | [tasks/archive/2026/DK-1413.md](tasks/archive/2026/DK-1413.md) |
| DK-1424 | close не требует smoke у слияния документации без выката | bug | P1 | 2026-10-24 | [tasks/archive/2026/DK-1424.md](tasks/archive/2026/DK-1424.md) |
| DK-1251 | Отставший тег deployed роняет слияние на второй машине | bug | P1 | 2026-10-24 | [tasks/archive/2026/DK-1251.md](tasks/archive/2026/DK-1251.md) |
| DK-1143 | Сборка плана из шаблона: два входа, слот и «без шаблона» | task | P1 | 2026-10-24 | [tasks/archive/2026/DK-1143.md](tasks/archive/2026/DK-1143.md) |
| DK-1427 | Журнал назначений даёт записи постоянный адрес основного чата | task | P1 | 2026-10-24 | [tasks/archive/2026/DK-1427.md](tasks/archive/2026/DK-1427.md) |
| DK-1436 | Сторож доводит остановленные задачи до продолжения или разбора | bug | P1 | 2026-10-24 | [tasks/archive/2026/DK-1436.md](tasks/archive/2026/DK-1436.md) |
| DK-167 | Скрипты проверки закрытых задач остаются среди живых, close не увозит спутников [долг] | task | P3 | 2026-10-24 | [tasks/archive/2026/DK-167.md](tasks/archive/2026/DK-167.md) |
| DK-1428 | Передача основного чата новому диспетчеру без потери реплик | task | P1 | 2026-10-24 | [tasks/archive/2026/DK-1428.md](tasks/archive/2026/DK-1428.md) |
| DK-1429 | Свободное обсуждение становится основным чатом черновика | task | P1 | 2026-10-24 | [tasks/archive/2026/DK-1429.md](tasks/archive/2026/DK-1429.md) |
| DK-1451 | Конвейер передаёт проверку и отличает занятость от отказа | bug | P1 | 2026-10-25 | [tasks/archive/2026/DK-1451.md](tasks/archive/2026/DK-1451.md) |
| DK-1430 | Список чатов строится строками записей | task | P1 | 2026-10-25 | [tasks/archive/2026/DK-1430.md](tasks/archive/2026/DK-1430.md) |
| DK-1431 | Решения цели доезжают задачам через основные чаты | task | P1 | 2026-10-25 | [tasks/archive/2026/DK-1431.md](tasks/archive/2026/DK-1431.md) |
| DK-1453 | Автоматические задачи используют только разрешённые подписки | bug | P1 | 2026-10-25 | [tasks/archive/2026/DK-1453.md](tasks/archive/2026/DK-1453.md) |
| DK-1454 | Конвейер: живой PID считается работой, молчание не завершает восстановление, дежурный помнит запуск | bug | P1 | 2026-10-25 | [tasks/archive/2026/DK-1454.md](tasks/archive/2026/DK-1454.md) |
| DK-1455 | смена модели чата на подписку чужого харнеса убивает резюм | bug | P1 | 2026-10-25 | [tasks/archive/2026/DK-1455.md](tasks/archive/2026/DK-1455.md) |
| DK-1373 | Запросы доступа macOS сыпятся на дашборд пачками [приёмка: mixed] | bug | P1 | 2026-10-25 | [tasks/archive/2026/DK-1373.md](tasks/archive/2026/DK-1373.md) |
| DK-1476 | Скриншот в чате дашборда не уходит: сервер судит вложение по заявленному виду | bug | P2 | 2026-10-26 | [tasks/archive/2026/DK-1476.md](tasks/archive/2026/DK-1476.md) |
| DK-1456 | LLD становится четвёртым табом доски, раздел «Разделы» убран | task | P2 | 2026-10-26 | [tasks/archive/2026/DK-1456.md](tasks/archive/2026/DK-1456.md) |
| DK-994 | Снятый черновик оставляет свой ID фантомом в составе цели | bug | P2 | 2026-10-26 | [tasks/archive/2026/DK-994.md](tasks/archive/2026/DK-994.md) |
| DK-1481 | Вложение чата не разбирается как base64 у вставок пользователя | bug | P2 | 2026-10-26 | [tasks/archive/2026/DK-1481.md](tasks/archive/2026/DK-1481.md) |
| DK-1482 | Сценарии остановок и конфликтов конвейера разобраны в документации | task | P2 | 2026-10-26 | [tasks/archive/2026/DK-1482.md](tasks/archive/2026/DK-1482.md) |
| DK-1483 | Вложение чата уезжает undefined вместо base64 | bug | P1 | 2026-10-26 | [tasks/archive/2026/DK-1483.md](tasks/archive/2026/DK-1483.md) |
| DK-1457 | Задача попадает на доску только с заполненной постановкой | bug | P2 | 2026-10-26 | [tasks/archive/2026/DK-1457.md](tasks/archive/2026/DK-1457.md) |
| DK-1484 | dashboard: чат цели несёт задачи в шапке и плашки служебных ручек | bug | P2 | 2026-10-26 | [tasks/archive/2026/DK-1484.md](tasks/archive/2026/DK-1484.md) |
| DK-1152 | dashboard: тесты входа клиента падают по двухсекундному сроку под наложением прогонов [долг] | bug | P2 | 2026-10-27 | [tasks/archive/2026/DK-1152.md](tasks/archive/2026/DK-1152.md) |
| DK-1464 | Срок у строки доски абсолютной датой с правкой и подсветкой в панели | task | P2 | 2026-10-27 | [tasks/archive/2026/DK-1464.md](tasks/archive/2026/DK-1464.md) |
| DK-489 | Принятая LLD сразу уходит в нарезку и груминг строк [долг] | task | P2 | 2026-10-27 | [tasks/archive/2026/DK-489.md](tasks/archive/2026/DK-489.md) |
| DK-1432 | Миграция подключает старые разговоры к основному чату | task | P1 | 2026-10-27 | [tasks/archive/2026/DK-1432.md](tasks/archive/2026/DK-1432.md) |
| DK-1465 | Главная дашборда собирает межпроектный обзор с формой быстрой записи | task | P2 | 2026-10-27 | [tasks/archive/2026/DK-1465.md](tasks/archive/2026/DK-1465.md) |
| DK-1463 | Резюм второго окна конвейера умирает после ночного поезда | bug | P1 | 2026-10-27 | [tasks/archive/2026/DK-1463.md](tasks/archive/2026/DK-1463.md) |
| DK-871 | Роли и этапы в истории основного чата задачи | task | P1 | 2026-10-27 | [tasks/archive/2026/DK-871.md](tasks/archive/2026/DK-871.md) |
| DK-1466 | Часовое условие взвода с аргументом времени и уведомлениями браузера | task | P2 | 2026-10-28 | [tasks/archive/2026/DK-1466.md](tasks/archive/2026/DK-1466.md) |
| DK-1468 | Команда участников с ролями, сужением выбора агента и профилями | task | P2 | 2026-10-28 | [tasks/archive/2026/DK-1468.md](tasks/archive/2026/DK-1468.md) |
| DK-1445 | Выбор отдельных сценариев работает в текстовом чате | task | P0 | 2026-10-28 | [tasks/archive/2026/DK-1445.md](tasks/archive/2026/DK-1445.md) |
| DK-1470 | Контроль задачи проверкой за N дней до срока и кнопкой дожать | task | P2 | 2026-10-28 | [tasks/archive/2026/DK-1470.md](tasks/archive/2026/DK-1470.md) |
| DK-1497 | Заголовок чата в списке дашборда становится «1» на реплике с нумерацией | bug | P2 | 2026-10-28 | [tasks/archive/2026/DK-1497.md](tasks/archive/2026/DK-1497.md) |
| DK-1446 | Дашборд выбирает сценарии и показывает продолжение | task | P2 | 2026-10-29 | [tasks/archive/2026/DK-1446.md](tasks/archive/2026/DK-1446.md) |
| DK-1360 | Независимая проверка допускает ту же модель в отдельной сессии | task | P0 | 2026-10-29 | [tasks/archive/2026/DK-1360.md](tasks/archive/2026/DK-1360.md) |
| DK-1415 | Конвейер гасит задачу с исполнителем, возобновлённым через SendMessage | bug | P1 | 2026-10-30 | [tasks/archive/2026/DK-1415.md](tasks/archive/2026/DK-1415.md) |
| DK-1503 | Выкат главной и формы срока чинится по шести находкам | bug | P2 | 2026-10-30 | [tasks/archive/2026/DK-1503.md](tasks/archive/2026/DK-1503.md) |
| DK-1449 | lift.py: повторные строки подъёма тика в Выкате неотличимы [долг] | task | P3 | 2026-10-30 | [tasks/archive/2026/DK-1449.md](tasks/archive/2026/DK-1449.md) |
| DK-1442 | Конвейер поднимается поверх живого исполнителя цикла цели | bug | P1 | 2026-10-30 | [tasks/archive/2026/DK-1442.md](tasks/archive/2026/DK-1442.md) |
| DK-898 | Окно конвейера не снимается по парковке при живой работе | bug | P2 | 2026-10-30 | [tasks/archive/2026/DK-898.md](tasks/archive/2026/DK-898.md) |
| DK-538 | Отложенный прогон поднимается сторожком в льготное окно | task | P2 | 2026-10-30 | [tasks/archive/2026/DK-538.md](tasks/archive/2026/DK-538.md), `2a2a711db` |
| DK-1469 | Типизированный черновик со словарём в два слоя и карточками разбора | task | P2 | 2026-10-30 | [tasks/archive/2026/DK-1469.md](tasks/archive/2026/DK-1469.md) |
| DK-1521 | Чат задачи с носителем-конвейером открывается пустым | bug | P1 | 2026-10-30 | [tasks/archive/2026/DK-1521.md](tasks/archive/2026/DK-1521.md) |
| DK-1522 | Ответ интервью смешивает выбор сценариев и слова пользователя | bug | P1 | 2026-10-30 | [tasks/archive/2026/DK-1522.md](tasks/archive/2026/DK-1522.md), `11fb45216`, `9da9cc16b`, `7ee3d42c2`, `acc8acdde` |
| DK-1512 | Конвейер сохраняет хвост и причину отказа при пересоздании головы | bug | P1 | 2026-10-30 | [tasks/archive/2026/DK-1512.md](tasks/archive/2026/DK-1512.md) |
| DK-1523 | Чат задачи в поднимающей вкладке пуст при разрешённом жильце | task | P2 | 2026-10-31 | [tasks/archive/2026/DK-1523.md](tasks/archive/2026/DK-1523.md) |
| DK-1417 | Взятый у диффа долг зависает в In progress, работы за строкой нет | bug | P2 | 2026-10-31 | [tasks/archive/2026/DK-1417.md](tasks/archive/2026/DK-1417.md) |
| DK-028 | devkitctl doctor: разбор taken берёт первую строку с = и молча принимает снимок из будущего [долг] | bug | P3 | 2026-10-31 | [tasks/archive/2026/DK-028.md](tasks/archive/2026/DK-028.md) |
| DK-1226 | Виток оболочки перебивает запись держателя хода при живой сессии чата | bug | P2 | 2026-10-31 | [tasks/archive/2026/DK-1226.md](tasks/archive/2026/DK-1226.md) |
| DK-722 | Безголовый проход конвейера теряет команду дольше двух минут | bug | P1 | 2026-10-31 | [tasks/archive/2026/DK-722.md](tasks/archive/2026/DK-722.md) |
| DK-1537 | Выбор ответа в чате виден и отправляется без закрепа | bug | P2 | 2026-11-01 | [tasks/archive/2026/DK-1537.md](tasks/archive/2026/DK-1537.md) |
| DK-1144 | Ворота taskctl move check и close читают этапы шаблона | task | P1 | 2026-11-01 | [tasks/archive/2026/DK-1144.md](tasks/archive/2026/DK-1144.md) |
| DK-1547 | [dashboard] Незачатый чат с черновиком тонет в списке | task | P2 | 2026-11-02 | [tasks/archive/2026/DK-1547.md](tasks/archive/2026/DK-1547.md) |
| DK-1545 | Подтверждение груминга показывает подготовленную задачу [приёмка: mixed] | task | P2 | 2026-11-02 | [tasks/archive/2026/DK-1545.md](tasks/archive/2026/DK-1545.md) |
| DK-1582 | Запуск облачного чата не оставляет процессы после проверки | bug | P1 | 2026-11-03 | [tasks/archive/2026/DK-1582.md](tasks/archive/2026/DK-1582.md) |
| DK-919 | Плашка работы гаснет посреди хода, строку активности чата рисуем заново [срок: 2026-11-03] | bug | P1 | 2026-11-03 | [tasks/archive/2026/DK-919.md](tasks/archive/2026/DK-919.md) |
| DK-1562 | Тест taskctl зависает в голом окружении из-за headless-подъёма головы | bug | P1 | 2026-11-03 | [tasks/archive/2026/DK-1562.md](tasks/archive/2026/DK-1562.md) |
| DK-1546 | [dashboard] Возврат в последний разговор с телефона [приёмка: mixed] | task | P2 | 2026-11-03 | [tasks/archive/2026/DK-1546.md](tasks/archive/2026/DK-1546.md) |
| DK-1581 | Подписка OpenCode Go доступна через Claude Code | task | P2 | 2026-11-04 | [tasks/archive/2026/DK-1581.md](tasks/archive/2026/DK-1581.md) |
| DK-187 | Замена «ярус» на «уровень» в доке, выводе agentctl и промптах [долг] | task | P2 | 2026-11-04 | [tasks/archive/2026/DK-187.md](tasks/archive/2026/DK-187.md) |
| DK-1565 | Ответ «По рекомендации» без текста кладёт в ленту пустое сообщение | bug | P2 | 2026-11-04 | [tasks/archive/2026/DK-1565.md](tasks/archive/2026/DK-1565.md) |
| DK-1568 | Панель теряет отправленную реплику на переезде к родившемуся разговору | bug | P2 | 2026-11-04 | [tasks/archive/2026/DK-1568.md](tasks/archive/2026/DK-1568.md) |
| DK-1094 | Показывать простой очереди слияний и возобновлять разлив | bug | P2 | 2026-11-04 | [tasks/archive/2026/DK-1094.md](tasks/archive/2026/DK-1094.md) |
| DK-1586 | Строка активности чата расходится с макетом блеском слова и левым краем | bug | P3 | 2026-11-04 | [tasks/archive/2026/DK-1586.md](tasks/archive/2026/DK-1586.md) |
| DK-1591 | Подтверждение карточек ломается ходом доски и дозором мёртвых окон | bug | P2 | 2026-11-04 | [tasks/archive/2026/DK-1591.md](tasks/archive/2026/DK-1591.md) |
| DK-1588 | Объяснять отказ доступа к каталогу транзакций доски | bug | P2 | 2026-11-04 | [tasks/archive/2026/DK-1588.md](tasks/archive/2026/DK-1588.md) |
| DK-1594 | Строка активности чата липнет к полю ввода, блеск слова медленный | bug | P3 | 2026-11-04 | [tasks/archive/2026/DK-1594.md](tasks/archive/2026/DK-1594.md) |
| DK-1595 | Доска и конкурентная работа сверены с завершениями чатов | task | P2 | 2026-11-04 | [tasks/archive/2026/DK-1595.md](tasks/archive/2026/DK-1595.md) |
| DK-1438 | Дашборд: стандарт форм [приёмка: user] | LLD | P3 | 2026-11-05 | [tasks/archive/2026/DK-1438.md](tasks/archive/2026/DK-1438.md) |
| DK-447 | Дашборд: поле заголовка черновика и человеческий отказ по правилу первой строки [приёмка: user] | task | P2 | 2026-11-05 | [tasks/archive/2026/DK-447.md](tasks/archive/2026/DK-447.md) |
| DK-1587 | Оформлять черновик до начала работы по пункту очереди | task | P1 | 2026-11-05 | [tasks/archive/2026/DK-1587.md](tasks/archive/2026/DK-1587.md) |
| DK-1319 | доктор находит дом харнеса без переменной отключения классификатора | task | P2 | 2026-11-05 | [tasks/archive/2026/DK-1319.md](tasks/archive/2026/DK-1319.md) |
| DK-1601 | Основной чат теряется после передачи и продолжения | bug | P1 | 2026-11-05 | [tasks/archive/2026/DK-1601.md](tasks/archive/2026/DK-1601.md) |
| DK-1569 | Ответы панели не доезжают до умершей сессии чата | bug | P1 | 2026-11-05 | [tasks/archive/2026/DK-1569.md](tasks/archive/2026/DK-1569.md) |
| DK-1589 | clitx-тесты принимают затянувшийся вложенный запуск за дедлок | bug | P2 | 2026-11-05 | [tasks/archive/2026/DK-1589.md](tasks/archive/2026/DK-1589.md) |
| DK-993 | Промпты devkit без слов про дашборд, панель и кнопки, рубеж в стороже скиллов [долг] | task | P2 | 2026-11-05 | [tasks/archive/2026/DK-993.md](tasks/archive/2026/DK-993.md) |
| DK-1623 | Накопитель дашборда забивает канал сотнями запросов | bug | P1 | 2026-11-06 | [tasks/archive/2026/DK-1623.md](tasks/archive/2026/DK-1623.md) |
| DK-1639 | Провал проверки блокирует независимые задачи | bug | P1 | 2026-11-07 | [tasks/archive/2026/DK-1639.md](tasks/archive/2026/DK-1639.md) |
| DK-1460 | Эскалация дежурному пишет в файл задачи без коммита и блокирует слияние | bug | P1 | 2026-11-07 | [tasks/archive/2026/DK-1460.md](tasks/archive/2026/DK-1460.md) |
| DK-1605 | Повторное продолжение задачи поднимает второй процесс того же SID | bug | P1 | 2026-11-08 | [tasks/archive/2026/DK-1605.md](tasks/archive/2026/DK-1605.md) |
| DK-1606 | Общий список чатов теряет основную строку при передаче в одну секунду | bug | P1 | 2026-11-08 | [tasks/archive/2026/DK-1606.md](tasks/archive/2026/DK-1606.md) |
| DK-1646 | Журнал обновления квот публикуется частично | bug | P1 | 2026-11-08 | [tasks/archive/2026/DK-1646.md](tasks/archive/2026/DK-1646.md) |
| DK-1645 | Дежурный восстанавливает исчезнувший конвейер с лимитом попыток | task | P2 | 2026-11-08 | [tasks/archive/2026/DK-1645.md](tasks/archive/2026/DK-1645.md) |
| DK-1129 | Живой чат продолжает ход после обрыва связи посреди ответа | task | P2 | 2026-11-09 | [tasks/archive/2026/DK-1129.md](tasks/archive/2026/DK-1129.md) |
| DK-1659 | Глубина ревью зависит от рисков, критерии качества идут первыми | task | P2 | 2026-11-09 | [tasks/archive/2026/DK-1659.md](tasks/archive/2026/DK-1659.md) |
| DK-1661 | Волна правил пробила бюджеты весов, main красный | bug | P1 | 2026-11-09 | [tasks/archive/2026/DK-1661.md](tasks/archive/2026/DK-1661.md) |
| DK-1334 | Тик зовёт очередь слияний пустой, когда в ней стоит снятая строка | bug | P2 | 2026-11-09 | [tasks/archive/2026/DK-1334.md](tasks/archive/2026/DK-1334.md) |
| DK-1666 | Общие правила покрывают типовые ошибки контрактов, БД и тестов | task | P2 | 2026-11-09 | [tasks/archive/2026/DK-1666.md](tasks/archive/2026/DK-1666.md) |
| DK-1665 | Вопрос согласования висит в чате навсегда после подтверждения разбора | bug | P2 | 2026-11-10 | [tasks/archive/2026/DK-1665.md](tasks/archive/2026/DK-1665.md) |
| DK-1651 | Замок merge-queue.json.lock закоммичен в репозиторий | task | P3 | 2026-11-10 | [tasks/archive/2026/DK-1651.md](tasks/archive/2026/DK-1651.md) |
| DK-1675 | Чистое ревью требует оценки архитектуры и проверки каждого правила | bug | P1 | 2026-11-10 | [tasks/archive/2026/DK-1675.md](tasks/archive/2026/DK-1675.md), `0fd956c38`, `290d11c18`, `4ad7ea755` |
| DK-1650 | Очередь слияний запускает merge на неготовые строки | bug | P2 | 2026-11-13 | [tasks/archive/2026/DK-1650.md](tasks/archive/2026/DK-1650.md), `af782f512066` |
| DK-1663 | Развилка с переносом вопроса держит старт задачи | bug | P2 | 2026-11-13 | [tasks/archive/2026/DK-1663.md](tasks/archive/2026/DK-1663.md), `af782f512066` |
| DK-1679 | Чат агента висит на вопросе: ответ панели до сессии не доезжает [приёмка: mixed] | bug | P1 | 2026-11-13 | [tasks/archive/2026/DK-1679.md](tasks/archive/2026/DK-1679.md), `af782f512066` |
| DK-1683 | Guardian cloud-start не паркуется при пропаже бинар tmux | bug | P1 | 2026-11-13 | [tasks/archive/2026/DK-1683.md](tasks/archive/2026/DK-1683.md), `af782f512066` |
| DK-1690 | Синтетические сценарии devkit не создают обязательный аудит ревью | bug | P1 | 2026-11-13 | [tasks/archive/2026/DK-1690.md](tasks/archive/2026/DK-1690.md), `af782f512066` |
| DK-1691 | Тесты дашборда расходуют минуты на ожидания и подготовку стендов | bug | P1 | 2026-11-13 | [tasks/archive/2026/DK-1691.md](tasks/archive/2026/DK-1691.md), `af782f512066` |
| DK-1692 | Тик поднимает второго исполнителя рядом с agentctl run | bug | P1 | 2026-11-13 | [tasks/archive/2026/DK-1692.md](tasks/archive/2026/DK-1692.md), `af782f512066` |
| DK-1693 | Голова задачи останавливается после отчёта фоновой команды | bug | P1 | 2026-11-13 | [tasks/archive/2026/DK-1693.md](tasks/archive/2026/DK-1693.md), `af782f512066` |
| DK-1694 | Восстановить выполнение задач и движение очереди слияний [приёмка: mixed] | bug | P1 | 2026-11-13 | [tasks/archive/2026/DK-1694.md](tasks/archive/2026/DK-1694.md), `af782f512066` |
| DK-1695 | В дашборде работает профиль Codex | task | P2 | 2026-11-13 | [tasks/archive/2026/DK-1695.md](tasks/archive/2026/DK-1695.md) |
| DK-1706 | В дашборде виден остаток квоты Codex | task | P2 | 2026-11-14 | [tasks/archive/2026/DK-1706.md](tasks/archive/2026/DK-1706.md) |
| DK-1710 | Чат Codex остаётся с техническим идентификатором вместо названия | bug | P2 | 2026-11-14 | [tasks/archive/2026/DK-1710.md](tasks/archive/2026/DK-1710.md) |
| DK-1711 | Груминг на Sol завершается до первого хода | bug | P2 | 2026-11-14 | [tasks/archive/2026/DK-1711.md](tasks/archive/2026/DK-1711.md) |
| DK-1717 | Новый чат задачи показывает старые реплики других разговоров | bug | P2 | 2026-11-15 | [tasks/archive/2026/DK-1717.md](tasks/archive/2026/DK-1717.md) |
| DK-1718 | Ответ на варианты чата направляется в чужое дерево задачи | bug | P2 | 2026-11-15 | [tasks/archive/2026/DK-1718.md](tasks/archive/2026/DK-1718.md) |
| DK-1716 | Задача на Sol не запускается из-за отсутствия секции head | bug | P1 | 2026-11-15 | [tasks/archive/2026/DK-1716.md](tasks/archive/2026/DK-1716.md) |
| DK-1624 | Проверена переносимость чатов между Claude и Codex | task | P2 | 2026-11-15 | [tasks/archive/2026/DK-1624.md](tasks/archive/2026/DK-1624.md) |
| DK-1719 | Остановленный чат Codex не продолжается из-за занятой нити | bug | P1 | 2026-11-17 | [tasks/archive/2026/DK-1719.md](tasks/archive/2026/DK-1719.md) |
| DK-1720 | Первая реплика нового чата задачи уходит в старый разговор | bug | P1 | 2026-11-17 | [tasks/archive/2026/DK-1720.md](tasks/archive/2026/DK-1720.md) |
| DK-1724 | Чат незакрытой задачи Codex теряет рабочие права после конвейера | bug | P1 | 2026-11-17 | [tasks/archive/2026/DK-1724.md](tasks/archive/2026/DK-1724.md) |
| DK-1725 | waitcheck краснеет на python 3.9: стаб стенда с кириллицей не парсится | bug | P1 | 2026-11-18 | [tasks/archive/2026/DK-1725.md](tasks/archive/2026/DK-1725.md) |
| DK-1730 | Новые Sol и Astra доступны в выборе моделей дашборда | task | P2 | 2026-11-18 | [tasks/archive/2026/DK-1730.md](tasks/archive/2026/DK-1730.md), `26dbae6d7`, `f5e742bc7`, `6a1eb80a1`, `b0e5c3bc8` |
| DK-1731 | Автовыбор при запуске черновика показывает другую модель | bug | P2 | 2026-11-19 | [tasks/archive/2026/DK-1731.md](tasks/archive/2026/DK-1731.md) |
| DK-1736 | Sol и Astra 6.2 заменяют прежние версии в новом выборе | bug | P2 | 2026-11-19 | [tasks/archive/2026/DK-1736.md](tasks/archive/2026/DK-1736.md) |
| DK-1735 | Все чаты Codex получают единый режим доступа к проекту | bug | P1 | 2026-11-19 | [tasks/archive/2026/DK-1735.md](tasks/archive/2026/DK-1735.md), `7723712f2`, `2556d05e0`, `3e26b4694`, `03d908d58`, `4b9683e8b`, `cd3a198a2`, `e9b550bba`, `5459f39d9`, `c481fb55c` |
| DK-1734 | Чат Codex показывает вложения, инструменты и работу субагентов | bug | P2 | 2026-11-19 | [tasks/archive/2026/DK-1734.md](tasks/archive/2026/DK-1734.md), `6d44da34b`, `e9dd4e5c2`, `458578ef0`, `371820185`, `f532753b8`, `54ffa1dda`, `fed19034a`, `bc5fcde13`, `bcf4dc2b6`, `1c521ed47`, `7c6d14946` |
| DK-1689 | Ревью проверяет обоснование решения независимо от его описания | bug | P1 | 2026-11-19 | [tasks/archive/2026/DK-1689.md](tasks/archive/2026/DK-1689.md), `d9ffe0891` |
| DK-1739 | Обычный коммит в автономной задаче без вопроса | bug | P2 | 2026-11-19 | [tasks/archive/2026/DK-1739.md](tasks/archive/2026/DK-1739.md) |
| DK-1748 | Дашборд проверяет ход Codex при долгой тишине | bug | P2 | 2026-11-21 | [tasks/archive/2026/DK-1748.md](tasks/archive/2026/DK-1748.md) |
| DK-1749 | Аудит учитывает присваивания внутри synctest | bug | P2 | 2026-11-21 | [tasks/archive/2026/DK-1749.md](tasks/archive/2026/DK-1749.md) |
| DK-1750 | shipctl check-run запускает отдельную приёмку в Codex | bug | P1 | 2026-11-21 | [tasks/archive/2026/DK-1750.md](tasks/archive/2026/DK-1750.md) |
| DK-1751 | taskctl отклоняет доказательства операций Go и Python | bug | P1 | 2026-11-22 | [tasks/archive/2026/DK-1751.md](tasks/archive/2026/DK-1751.md) |
| DK-1752 | STYLE-001 принимает доказательство из независимого прогона | task | P1 | 2026-11-22 | [tasks/archive/2026/DK-1752.md](tasks/archive/2026/DK-1752.md), `a6f222f7c`, `ba57b9f50`, `364bc2032`, `8ccc7534b`, `f6ca02b0e` |
| DK-1753 | Отчёт аудита сбрасывает обкатку задачи | bug | P1 | 2026-11-23 | [tasks/archive/2026/DK-1753.md](tasks/archive/2026/DK-1753.md) |
| DK-1746 | Рабочий конвейер Codex обрывается и теряет исходный чат | bug | P1 | 2026-11-23 | [tasks/archive/2026/DK-1746.md](tasks/archive/2026/DK-1746.md) |
| DK-1754 | Аудит имён отклоняет результаты функций JavaScript | bug | P1 | 2026-11-23 | [tasks/archive/2026/DK-1754.md](tasks/archive/2026/DK-1754.md) |
| DK-1741 | Доводка чата дашборда: отправка, черновики, модель и план Codex | bug | P2 | 2026-11-24 | [tasks/archive/2026/DK-1741.md](tasks/archive/2026/DK-1741.md), `e308986b0` |
| DK-1755 | Доска тормозит при обновлении активных работ | bug | P2 | 2026-11-24 | [tasks/archive/2026/DK-1755.md](tasks/archive/2026/DK-1755.md) |
| DK-1757 | Пульс повторно разбирает реестр сессий | bug | P2 | 2026-11-24 | [tasks/archive/2026/DK-1757.md](tasks/archive/2026/DK-1757.md) |
| DK-1756 | Пакетный аудит и один запрос к модели для вердикта | task | P2 | 2026-11-24 | [tasks/archive/2026/DK-1756.md](tasks/archive/2026/DK-1756.md) |
| DK-1525 | Новая идея проходит интервью до готовности SCQA | task | P2 | 2026-11-28 | [tasks/archive/2026/DK-1525.md](tasks/archive/2026/DK-1525.md) |
| DK-1613 | Тест ротации без адреса краснит main: sid не сбрасывается в пусто | bug | P1 | 2026-11-28 | [tasks/archive/2026/DK-1613.md](tasks/archive/2026/DK-1613.md) |
| DK-1765 | Чат дашборда показывает разметку вместо материалов Codex | bug | P2 | 2026-11-29 | [tasks/archive/2026/DK-1765.md](tasks/archive/2026/DK-1765.md) |
| DK-1759 | После smoke агентская задача застревает в Check на разборе долга | bug | P1 | 2026-12-01 | [tasks/archive/2026/DK-1759.md](tasks/archive/2026/DK-1759.md) |
| DK-1767 | Чат Codex отклоняет сообщения во время хода | bug | P1 | 2026-12-01 | [tasks/archive/2026/DK-1767.md](tasks/archive/2026/DK-1767.md) |
| DK-1766 | Делегирование Codex из worktree прерывается до разработки | bug | P1 | 2026-12-01 | [tasks/archive/2026/DK-1766.md](tasks/archive/2026/DK-1766.md) |
| DK-1758 | Меню нового чата теряет отметку модели | bug | P3 | 2026-12-02 | [tasks/archive/2026/DK-1758.md](tasks/archive/2026/DK-1758.md) |
| DK-027 | слабый ассерт гитигнора в самопроверке devkitctl: грепает голое «не гитигнорнут» [долг] | bug | P3 | 2026-12-02 | [tasks/archive/2026/DK-027.md](tasks/archive/2026/DK-027.md) |
| DK-1769 | Аудит не принимает три проверяемых пути Go и Python | bug | P1 | 2026-12-02 | [tasks/archive/2026/DK-1769.md](tasks/archive/2026/DK-1769.md), `0a78e8dac`, `fe5843144`, `fbf89b832`, `dc74d1b68` |
| DK-1712 | UI-задачи стартуют по согласованному порядку дизайна [приёмка: user] | LLD | P1 | 2026-12-02 | [tasks/archive/2026/DK-1712.md](tasks/archive/2026/DK-1712.md), `e4c61bae5`, `e0ca5eea4`, `9d738aee5` |
| DK-1770 | Типовые записи Python требуют ручного допуска ключа аудита | bug | P1 | 2026-12-02 | [tasks/archive/2026/DK-1770.md](tasks/archive/2026/DK-1770.md) |
| DK-1768 | Задачи останавливаются после конца хода диспетчера | bug | P1 | 2026-12-02 | [tasks/archive/2026/DK-1768.md](tasks/archive/2026/DK-1768.md) |
| DK-1214 | Кнопка чата у цели говорит «разговоров ещё не было», хотя витки цели шли | bug | P1 | 2026-12-02 | [tasks/archive/2026/DK-1214.md](tasks/archive/2026/DK-1214.md) |
| DK-1774 | Аудит подтверждает HTML-ответы и перенаправления Go | bug | P1 | 2026-12-02 | [tasks/archive/2026/DK-1774.md](tasks/archive/2026/DK-1774.md) |
| DK-1607 | Чат теряет ответ формы и показывает старую модель и вопросы | bug | P1 | 2026-12-03 | [tasks/archive/2026/DK-1607.md](tasks/archive/2026/DK-1607.md) |
| DK-1777 | Тест восстановления чата стартует до выхода старой группы | bug | P1 | 2026-12-03 | [tasks/archive/2026/DK-1777.md](tasks/archive/2026/DK-1777.md) |
| DK-1787 | Скрыть служебный ответ taskctl после подтверждения разбора | bug | P2 | 2026-12-03 | [tasks/archive/2026/DK-1787.md](tasks/archive/2026/DK-1787.md) |
| DK-1789 | Аудит проверяет операции записи, блокирующие выкат чатов | bug | P1 | 2026-12-03 | [tasks/archive/2026/DK-1789.md](tasks/archive/2026/DK-1789.md) |
| DK-1784 | Аудит имён подтверждает Go INSERT с RETURNING id | bug | P1 | 2026-12-03 | [tasks/archive/2026/DK-1784.md](tasks/archive/2026/DK-1784.md) |
| DK-1792 | Аудит прослеживает вычисленный признак через возвращаемый предикат | bug | P1 | 2026-12-03 | [tasks/archive/2026/DK-1792.md](tasks/archive/2026/DK-1792.md), `277e3f456`, `500a4f727`, `040f05e71`, `39c02aae8`, `c78982f8a`, `06790fbca` |
| DK-1791 | Аудит проверяет оставшиеся операции ожидания и доставки в чатах | bug | P1 | 2026-12-03 | [tasks/archive/2026/DK-1791.md](tasks/archive/2026/DK-1791.md) |
| DK-1786 | Аудит имён подтверждает ветки и цепочки HTTP-ответов Go | bug | P1 | 2026-12-03 | [tasks/archive/2026/DK-1786.md](tasks/archive/2026/DK-1786.md) |
| DK-1780 | Браузерная обкатка теряет старый выбор при повторе вопроса | bug | P1 | 2026-12-05 | [tasks/archive/2026/DK-1780.md](tasks/archive/2026/DK-1780.md) |
| DK-1775 | Обкатка теряется после ребейза на изменения доски | bug | P1 | 2026-12-05 | [tasks/archive/2026/DK-1775.md](tasks/archive/2026/DK-1775.md) |
| DK-1785 | Аудит имён подтверждает вычисляемые результаты Go | bug | P1 | 2026-12-08 | [tasks/archive/2026/DK-1785.md](tasks/archive/2026/DK-1785.md) |
| DK-1795 | Кружок этапов в чате Codex бывает пустым или замирает | bug | P1 | 2026-12-08 | [tasks/archive/2026/DK-1795.md](tasks/archive/2026/DK-1795.md) |
| DK-1771 | Карточка задачи хранит основание допуска UI и согласие на редакцию | task | P1 | 2026-12-08 | [tasks/archive/2026/DK-1771.md](tasks/archive/2026/DK-1771.md) |
| DK-585 | Возврат закрытой задачи в работу: команда reopen и поля в архиве | task | P2 | 2026-12-09 | [tasks/archive/2026/DK-585.md](tasks/archive/2026/DK-585.md) | 40 (25+5+3+0+1, M+1, от DK-1198) | M | agent |
| DK-1772 | Старт и продолжение UI-задачи проверяют согласованный дизайн | task | P1 | 2026-12-09 | [tasks/archive/2026/DK-1772.md](tasks/archive/2026/DK-1772.md) | 66 (50+8+3+0+4, M+1) | M | agent |
| DK-1798 | Аудит подтверждает устойчивую атомарную запись JSON | bug | P1 | 2026-12-09 | [tasks/archive/2026/DK-1798.md](tasks/archive/2026/DK-1798.md) | 69 (50+8+2+5+3, M+1) | M | agent |
| DK-1655 | Реплика нового чата задачи уходит в старый разговор | bug | P2 | 2026-12-09 | [tasks/archive/2026/DK-1655.md](tasks/archive/2026/DK-1655.md), `0d33f3d3d` | 39 (25+5+1+5+2, M+1) | M | agent |
| DK-1797 | Выкат сохраняет попытку до запуска установки | task | P1 | 2026-12-09 | [tasks/archive/2026/DK-1797.md](tasks/archive/2026/DK-1797.md) | 65 (50+8+2+0+4, M+1) | M | agent |
| DK-1773 | Подготовка и проверка дизайна входят в обычную работу над UI-задачей | task | P1 | 2026-12-10 | [tasks/archive/2026/DK-1773.md](tasks/archive/2026/DK-1773.md) | 66 (50+8+3+0+4, M+1) | M | agent |
| DK-1806 | taskctl add пропускает классификацию UI в новой карточке | bug | P2 | 2026-12-12 | [tasks/archive/2026/DK-1806.md](tasks/archive/2026/DK-1806.md) | 41 (25+6+1+5+2, S+2) | S | agent |
| DK-1805 | Главная показывает разобранные черновики в «Новое без разбора» | bug | P2 | 2026-12-12 | [tasks/archive/2026/DK-1805.md](tasks/archive/2026/DK-1805.md) | 37 (25+4+1+5+0, S+2) | S | agent |
| DK-1810 | Задача из черновика без решения по UI не запускается с дашборда | bug | P2 | 2026-12-13 | [tasks/archive/2026/DK-1810.md](tasks/archive/2026/DK-1810.md) | 42 (25+6+2+5+3, M+1) | M | agent |
| DK-1808 | Проверить запуск Persistent в подписочном app-server | task | P2 | 2026-12-14 | [tasks/archive/2026/DK-1808.md](tasks/archive/2026/DK-1808.md), `a01acbe77`, `0e80bd584` | 34 (25+3+3+0+2, M+1) | M | agent |
| DK-1815 | Убрать пустую реплику и список кодов после выбора рекомендации | bug | P2 | 2026-12-16 | [tasks/archive/2026/DK-1815.md](tasks/archive/2026/DK-1815.md) | 41 (25+5+3+5+2, M+1) | M | agent |
| DK-1817 | Чат работающей задачи Codex отклоняет реплики и скрывает заголовок | bug | P1 | 2026-12-16 | [tasks/archive/2026/DK-1817.md](tasks/archive/2026/DK-1817.md) | 68 (50+7+3+5+2, M+1) | M | agent |
| DK-1819 | Devkit автоматически продолжает ревью после неполного аудита | task | P1 | 2026-12-17 | [tasks/archive/2026/DK-1819.md](tasks/archive/2026/DK-1819.md) | 64 (50+7+3+0+4) | L | agent |
| DK-1823 | Новый чат открывается без чтения истории | bug | P1 | 2026-12-17 | [tasks/archive/2026/DK-1823.md](tasks/archive/2026/DK-1823.md) | 67 (50+6+3+5+2, M+1) | M | agent |
| DK-1821 | Ссылка на материал в карточке теряет адрес дашборда | bug | P2 | 2026-12-17 | [tasks/archive/2026/DK-1821.md](tasks/archive/2026/DK-1821.md) | 42 (25+6+1+5+3, S+2) | S | agent |
| DK-1828 | Сторож повторно запускает проверку закрытой задачи | bug | P1 | 2026-12-20 | [tasks/archive/2026/DK-1828.md](tasks/archive/2026/DK-1828.md) | 70 (50+8+1+5+4, S+2) | S | agent |
| DK-1760 | Реплика из открытого чата Codex остаётся в очереди | bug | P1 | 2026-12-21 | [tasks/archive/2026/DK-1760.md](tasks/archive/2026/DK-1760.md) | 71 (50+8+3+5+4, M+1) | M | agent |
| DK-1832 | Запись доски на устаревшей main создаёт расхождение | bug | P1 | 2026-12-21 | [tasks/archive/2026/DK-1832.md](tasks/archive/2026/DK-1832.md) | 70 (50+7+3+5+4, M+1) | M | agent |
| DK-1833 | Аудит принимает запись Git-тега по коду без ручной подписи | bug | P1 | 2026-12-21 | [tasks/archive/2026/DK-1833.md](tasks/archive/2026/DK-1833.md) | 71 (50+8+3+5+4, M+1) | M | agent |
| DK-1830 | Макеты предъявляются в подключённом проекте из консоли | task | P2 | 2026-12-21 | [tasks/archive/2026/DK-1830.md](tasks/archive/2026/DK-1830.md) | 41 (25+8+3+0+4, M+1) | M | agent |
| DK-1834 | Независимый проверяющий не может подписать прогон после назначения | bug | P1 | 2026-12-22 | [tasks/archive/2026/DK-1834.md](tasks/archive/2026/DK-1834.md) | 71 (50+9+2+5+5) | L | agent |
| DK-1837 | Молчаливый ход Codex навсегда занимает чат задачи | bug | P1 | 2026-12-23 | [tasks/archive/2026/DK-1837.md](tasks/archive/2026/DK-1837.md) | 71 (50+8+3+5+4, M+1) | M | agent |
| DK-1867 | Валидатор STYLE-001 отклоняет доказательства записи веток Git и передачи результата | bug | P1 | 2026-12-25 | [tasks/archive/2026/DK-1867.md](tasks/archive/2026/DK-1867.md) | 69 (50+7+3+5+4) | L | agent |
| DK-1868 | Аудит STYLE-001 не распознаёт использование окружения при старте команды Go | bug | P1 | 2026-12-25 | [tasks/archive/2026/DK-1868.md](tasks/archive/2026/DK-1868.md) | 70 (50+7+3+5+4, M+1) | M | agent |
| DK-1843 | Повтор подтверждения разбора пропускает публикацию задач | bug | P1 | 2026-12-25 | [tasks/archive/2026/DK-1843.md](tasks/archive/2026/DK-1843.md) | 69 (50+7+3+5+4) | L | agent |
| DK-1869 | STYLE-001: валидатор пропускает чтение результата Python при обработке ошибок | bug | P1 | 2026-12-25 | [tasks/archive/2026/DK-1869.md](tasks/archive/2026/DK-1869.md) | 68 (50+6+1+5+4, S+2) | S | agent |
| DK-1870 | STYLE-001 отклоняет доказательство записи в поле через указатель | bug | P1 | 2026-12-25 | [tasks/archive/2026/DK-1870.md](tasks/archive/2026/DK-1870.md) | 68 (50+6+1+5+4, S+2) | S | agent |
| DK-1839 | Аудит продолжает работу при ограничениях валидатора | task | P0 | 2026-12-26 | [tasks/archive/2026/DK-1839.md](tasks/archive/2026/DK-1839.md) | 93 (75+9+4+0+5) | XL | agent |
| DK-1737 | Тест смерти app-server зависит от порядка записи и выхода | bug | P1 | 2026-12-28 | [tasks/archive/2026/DK-1737.md](tasks/archive/2026/DK-1737.md) | 70 (50+7+1+5+5, S+2) | S | agent |
| DK-1884 | Автозапуск Codex оставляет готовую задачу в Backlog | bug | P1 | 2026-12-29 | [tasks/archive/2026/DK-1884.md](tasks/archive/2026/DK-1884.md) | 72 (50+9+3+5+4, M+1) | M | agent |
| DK-1877 | В чате Codex кружок не движется, а действие уходит за край окна | bug | P2 | 2026-12-29 | [tasks/archive/2026/DK-1877.md](tasks/archive/2026/DK-1877.md) | 40 (25+6+2+5+0, S+2) | S | agent |
| DK-1900 | В чате пропадает кнопка и не проходит подтверждение разбора | bug | P2 | 2026-12-30 | [tasks/archive/2026/DK-1900.md](tasks/archive/2026/DK-1900.md) | 41 (25+5+3+5+2, M+1) | M | agent |
| DK-1901 | Слияние забирает чужую правку доски и задерживает публикацию | bug | P1 | 2026-12-30 | [tasks/archive/2026/DK-1901.md](tasks/archive/2026/DK-1901.md) | 70 (50+8+3+5+4) | L | agent |
| DK-1908 | Кольцо чата отстаёт от этапов задачи доски | bug | P2 | 2026-12-31 | [tasks/archive/2026/DK-1908.md](tasks/archive/2026/DK-1908.md) | 44 (25+6+3+5+4, M+1) | M | agent |
| DK-1564 | Согласование груминга: идеи на форме, задачи ссылками без портянок [приёмка: mixed] | task | P2 | 2026-12-31 | [tasks/archive/2026/DK-1564.md](tasks/archive/2026/DK-1564.md) | 37 (25+5+3+0+4) | L | mixed |
| DK-1570 | Ручной выбор глубины размышления при запуске [приёмка: mixed] | task | P2 | 2026-12-31 | [tasks/archive/2026/DK-1570.md](tasks/archive/2026/DK-1570.md), `1aadbd139`, `38f61e741`, `cc2144919`, `386218499` | 38 (25+6+3+0+3, M+1) | M | mixed |
| DK-1627 | Одновременные запросы повторяют поиск проектов | bug | P2 | 2026-12-31 | [tasks/archive/2026/DK-1627.md](tasks/archive/2026/DK-1627.md) | 42 (25+6+1+5+4, M+1) | M | agent |
| DK-1879 | Проверка дашборда показывает, где пользователь ждёт ответа | task | P1 | 2027-01-01 | [tasks/archive/2027/DK-1879.md](tasks/archive/2027/DK-1879.md) | 71 (25+8+2+0+4, M+1, от DK-1880) | M | agent |
| DK-1726 | Чат задачи меняет привязку и теряет новые реплики [приёмка: mixed] | bug | P1 | 2027-01-01 | [tasks/archive/2027/DK-1726.md](tasks/archive/2027/DK-1726.md), `a83d5d3e6`, `7c64d34c1`, `ce6708e38`, `18a7af837`, `2a9e5449e`, `6d85ebb50`, `7ddcbc2e9`, `b3f894c68`, `194426f2f`, `f5716eb03`, `0cec4d29c`, `18c2ac5f0`, `586c1051f` | 68 (50+7+2+5+3, M+1) | M | mixed |
| DK-1880 | Чтение доски в taskctl превышает 30 секунд | bug | P1 | 2027-01-01 | [tasks/archive/2027/DK-1880.md](tasks/archive/2027/DK-1880.md) | 71 (50+9+3+5+4) | L | agent |
| DK-1838 | Devkit сохраняет план задачи при первом взятии в работу | task | P1 | 2027-01-01 | [tasks/archive/2027/DK-1838.md](tasks/archive/2027/DK-1838.md) | 68 (50+10+3+0+4, M+1) | M | agent |
| DK-1841 | Devkit проверяет выкат опубликованной версии и продолжает после обрыва | task | P1 | 2027-01-01 | [tasks/archive/2027/DK-1841.md](tasks/archive/2027/DK-1841.md) | 66 (50+8+3+0+4, M+1) | M | agent |
| DK-1856 | Codex продолжает ранее начатую задачу из отдельной копии | task | P1 | 2027-01-01 | [tasks/archive/2027/DK-1856.md](tasks/archive/2027/DK-1856.md) | 63 (50+8+3+0+2) | L | agent |
| DK-1845 | OpenCode продолжает задачу в исходной сессии, все три адаптера проходят общий сценарий | task | P1 | 2027-01-01 | [tasks/archive/2027/DK-1845.md](tasks/archive/2027/DK-1845.md) | 66 (50+8+3+0+2, от DK-1846) | L | agent |
