# Локальная проверка продолжения задачи

Сценарий запускает три клиентских входа devkit на временных досках. Нужны
Python 3.9+, Git, Go, Codex CLI и OpenCode 1.18.15. Проверен Codex CLI
0.180.0-alpha.5. Клиенты и скомпилированные утилиты должны быть доступны
из PATH. Пакеты Python и вход в модельную подписку не требуются.

Из корня devkit соберите утилиты проверяемой версии и запустите все шесть
строк. У каждой свой временный HOME, каталог состояния и файловый Git origin.
Запросы модели принимает сервер на loopback.

```sh
bin=$(mktemp -d)
for name in agentctl taskctl shipctl dashboard; do
  GOWORK=off GOMAXPROCS=2 go -C "tools/$name" build -p 2 -o "$bin/$name" . || exit
done
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --restart
```

Стенд печатает каталог протоколов, затем для каждой строки статус `passed`
и опубликованный SHA. Ошибка даёт `blocked` и ненулевой код возврата.
Опция `--case` выбирает отдельную строку, например `--case opencode-false`.
С `--artifacts` можно выбрать родительский каталог результатов. По умолчанию
он определяется системным каталогом временных файлов. Для теста с утилитами
из PATH опустите `--bin`.

Матрица проверяет сохранённый план после правки TOML, пропуск лишнего
этапа, публикацию, выкат и независимое подтверждение версии. Ручной
режим проверяет показ полного состава и отклонение реплики соседнего
чата. В автономном режиме проверяется фактическая история клиента.
Используются настоящие команды и локальный Git. Модель, проверяемое
приложение и его среда имитируются. Дашборд запускает управляемый
конвейер после подготовительного `shipctl start`. Ключ `--restart`
проверяет перезапуск OpenCode с восстановлением той же исходной сессии.

Для проверки потери первого вывода Stop в самостоятельном Codex
выберите ручную строку с дополнительной подменой на границе вывода
хука. Стенд проверит, что реплика без кода оставляет запрос открытым,
а следующий Stop снова показывает вопрос с кодом.

```sh
DK1845_DROP_CODEX_PUBLICATION_NOTICE=1 python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --case codex-false
```

## Транспортные регрессии OpenCode

Запускайте нужные варианты отдельными строками. Выданное, но ещё не
отправленное поручение и начатый SDK-вызов проверяются разными
точками сбоя. Сервер OpenCode останавливает только его тестовый
драйвер, а временный профиль остаётся доступен повторному процессу.

```sh
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --opencode-regression clarification
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --opencode-regression lost-receipt
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --opencode-regression resume
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --opencode-regression missing-notice
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --opencode-regression restart-before-sdk
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --opencode-regression restart-after-sdk
python3 -B tools/devkitctl/testdata/continuation/matrix.py --bin "$bin" --opencode-regression environment-error
```

- `clarification` открывает пользовательский ход между выдачей и вызовом SDK.
  Этап должен поступить после результата уточнения.
- `lost-receipt` скрывает фактически полученный HTTP 204. Исходная запись
  в истории должна подтвердить приём один раз.
- `resume` вручную останавливает активный ход. После реплики
  `devkit resume XR-005` рабочий план продолжает исходная сессия.
- `missing-notice` задерживает запись вопроса публикации. Раннее «да»
  оставляет запрос открытым.
- `restart-before-sdk` убивает тестовый сервер после выдачи, когда
  вызов SDK ещё не начался. Та же сессия получает отложенный шаг и
  доводит задачу до приёмки.
- `restart-after-sdk` убивает тестовый сервер после фактического приёма,
  но до записи подтверждения. Повторный сервер сверяет исходный ход
  по истории и продолжает со следующего этапа.
- `environment-error` возвращает HTTP 401 от локальной модели на этапе
  тестов. Проверяются запись причины и условия возобновления в исходной
  сессии, отсутствие следующего запроса и продолжение по явной реплике.

Эти команды входят в сценарий `taskctl rehearse DK-1845`. Обкатка
берёт код из коммита, собирает утилиты дерева и запускает каждую строку
в отдельном временном окружении. Она очищает пользовательские
каталоги из PATH. Если клиенты установлены там, передайте их
абсолютные пути перед началом обкатки:

```sh
CODEX_BIN="$(command -v codex)" OPENCODE_BIN="$(command -v opencode)" taskctl rehearse DK-1845
```

Переменные выбирают исполняемые файлы клиентов. Обкатка и стенд
создают свои настройки. Протоколы локального запуска хранятся за
пределами дерева исходников.

## Как воспроизвести возврат ветки

Укажите каталог со свежими локальными сборками agentctl, taskctl и shipctl.
У каждого прогона свои каталоги проекта и домашний каталог. Вопрос о коде
проверяется на локальном приёмнике Git. События исходной нити подаются
прямо в `agentctl codex hook`.

```sh
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --control
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --linked
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --contention
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --ask
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --repeat-ask
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --receipt
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --offered
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --retry
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --faults
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --race
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --foreign
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --publication
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --interrupt
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --composition
python3 -B tools/devkitctl/testdata/continuation/clone_return.py --bin "$bin" --destination
```

В контроле и после возврата ожидается одно поручение на вычитку за два
Stop. Для открытого запроса ожидается ноль попыток отправки кода до
согласия и одна после ответа и его повтора. Режим `--git-only` показывает
разрыв на старых утилитах. После переноса только средствами Git в A
нет местных результатов B и сравнение этапов завершается ошибкой.

Для проверки из корня проекта задайте в `base` хеш коммита до исправления.
Стенд соберёт три утилиты отдельно в каждом дереве. Если у команды старта
в справке есть `--from`, стенд свяжет клоны и вернёт запуск в A. На старой
версии он перенесёт ветку средствами Git и сверит следующий этап в обеих
копиях. В B ожидается вычитка, а A снова требует план.

```sh
scenario=tools/devkitctl/testdata/continuation/clone_return.py
regcheck --base "$base" --tests "$scenario" -- python3 -B "$scenario" --regression
```
