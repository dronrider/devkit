#!/usr/bin/env python3
"""Сторожок цикла цели: цель в работе, а движения нет дольше порога, значит
зовём человека громким уведомлением.

  python3 watch.py [--idle <минуты>]
      обойти реестр целей и позвать по вставшим. Та же работа стоит за
      `devkitctl watch`, и её же будит launchd. Выход 0 всё движется, 1
      нашёлся вставший цикл, 2 ошибка запуска.

Цикл цели ведут двое, оболочка goal-run и сессия живого чата, и встают они
одинаково незаметно: зависший фон, обрыв соединения, убитая сессия. Изнутри
такой стоп не поймать (ждущая сессия жива и молчит), поэтому сторожок живёт
вне сессии, отдельным запуском по расписанию. Носитель расписания на macOS это
launchd-агент, его кладёт `devkitctl doctor --fix`.

Что цикл должен идти, сторожок узнаёт из реестра `~/.devkit/goals`: запись туда
кладёт гейт бюджета `agentctl spend --goal`, который стоит в начале каждого
витка и у оболочки, и в чате. Движением считаются только следы самого цикла:
строка хода в журнале цикла `.devkit/goal-<ID>.log`, запись в «Журнале» файла
цели и строка гейта в самой записи. Журнал запусков `.devkit/log` в источники
не входит (DK-971): туда пишет любая сессия проекта, и при живых соседях порог
тишины у цели не наступал никогда. Цель, ушедшая с доски, в Check или в Done,
снимается с надзора вместе со своей записью, а припаркованная машинной причиной
остаётся под ним и ждёт молча: её поднимает обход ждущих.

Позвав, сторожок ставит в запись отметку `stopped` и счёт зовов `shouts`, а
дальше зовёт снова через тот же порог, пока цикл стоит. Движение свежее отметки
снимает и её, и счёт, снимает их и гейт следующего витка. Сам цикл сторожок не
поднимает, а называет в зове готовую команду продолжения: стоп, доживший до
порога, оболочка своими попытками уже не пережила, а цикл в чате оболочкой не
заменяется.

Порог простоя берётся из `~/.devkit/watch.local` (строка `idle = <минуты>`), а
без файла считается умолчанием в 45 минут: виток режет работу вызовами утилит
чаще, чем раз в час, а короче десятка минут порог ловил бы долгую сборку.

Тем же тиком сторожок будит припаркованные вопросом задачи (LLD DK-400,
решение 2): строку в Blocked с причиной «вопрос:» и лежащим ответом в разговоре
задачи тик отдаёт команде `taskctl -C <корень> wake <ID>`. Она снимает признак
ожидания и парковку и поднимает голову задачи лестницей `taskctl run` (DK-931,
DK-932).

Тем же тиком идёт обход ждущих соседа (DK-932): строки в Blocked с причиной
«слияние: <ID>» или «закрытие: <ID>» поднимает `taskctl -C <корень> wake`,
когда предпосылка слита в main либо закрыта. Первыми этот обход зовут сами
`shipctl merge` и `taskctl close`, а тик добирает событие, прошедшее мимо них.
Правило совпадения живёт в taskctl одно на троих.

Тем же тиком идёт страховка ожидания (LLD DK-430, решение 3). Инструмент
`taskctl ask` паркует задачу сам, не дождавшись ответа, но SIGKILL от харнеса
не перехватывается ничем: убитый ход оставляет признак ожидания со своим сроком
и не паркует ничего, и строка молча стоит в In progress. Протухший признак
сторожок паркует сам, причиной из того же признака, где вопрос лежит текстом.
Живость решает реестр чатов `~/.devkit/sessions.log`: убитый ход ожидания не
значит убитой сессии, окно в vscode работает дальше, и парковка встала бы под
руками исполнителя. Живая сессия значит страховка молчит.

Тем же тиком идёт возврат брошенных строк (DK-1417). Долг, взятый у диффа на
сдаче, умирает вместе со взявшей сессией, и строка стоит в In progress без
ветки, сессии и записи хода, а очередь и повторный pick читают только Backlog.
Кого возвращать, отвечает `taskctl -C <корень> abandoned`: следы работы и
возраст строки живут у taskctl, и вторая копия этих правил в питоне разошлась
бы с первой. Возвращённая строка уезжает в Backlog, и следующий проход очереди
берёт её заново; строка со следом работы тиком не трогается.

Тем же тиком сторожок ведёт оба конца конвейера. Сначала очередь слияний
(DK-1218): по каждому корню обхода он зовёт `shipctl -C <корень> queue
--drain`, и одна готовая ветка уходит в main. Замок конвейера один, слияние
идёт минутами, и заход, ткнувшийся в занятый замок, раньше уходил ни с чем,
а повторные заходы диспетчеры писали одноразовыми циклами. Следом тем же
обходом идёт разлив поезда (LLD DK-306, решение 4), `shipctl -C <корень> ship
--drain`, и поезд, оставшийся без получателя события «очередь освободилась»,
доезжает до прода сам. Оба разлива идемпотентны и молчат нулём на пустой
очереди, пустом поезде, занятой очереди выката, сломанном проде и занятом
чужим заходом конвейере, а провал деплоя не поднимает код тика: уведомление
шлёт сам shipctl через признак провала и taskctl fail.

Тем же тиком продлевается кеш простаивающих потоков (DK-1312): по каждому
корню обхода тик зовёт `devkitctl cachekeep -C <корень> --max-idle <минуты>`,
и простаивающий поток получает дешёвое чтение кеша вместо платной перезаписи
префикса по возвращении. Обход внутри идёт по всем домам журналов машины,
стоку и домам включённых харнесов, поэтому живые сессии конвейера найдутся
в доме своего харнеса. Горизонт разбора держит тик на живых и недавних
потоках: мёртвое дерево тик не разбирает и не продлевает тысячами запросов,
а решение по цене само гасит продление, когда перезапись становится дешевле.
Провал вызова не поднимает код тика, пустой обход молчит нулём, уведомлений
на пустом месте нет.

Тем же тиком свежеет снимок квоты обеих подписок (DK-633): тик зовёт
`agentctl quota refresh --all --if-stale`, и протухший снимок переснимается и
тогда, когда на машине не идёт ни одной сессии, а дашборд выключен. Съём,
оставленный без свежего снимка исход и отказ видны строкой со счётом в журнале
сторожка, разбор по харнесам идёт в отчёт тика, а свежие снимки журнал не
трогают.

Тем же тиком поднимается прогон сценария (DK-718, DK-947): по каждому корню
обхода тик зовёт `shipctl -C <корень> check-run --json`, и строка Check,
выкаченная без человека в окне, получает сессию проверяющего командой
`taskctl run`. Первым делом подъём зовёт сам выкат, а тик страхует то, что
проехало мимо: провалившийся подъём, голову задачи, сдавшую строку, пачку с
закрывшимся диспетчером. Второй одинаковый отказ подъёма подряд в журнал не
идёт: тик один раз зовёт человека уведомлением и молчит до смены состояния
строки, память повторов лежит в ~/.devkit/watch.checkrun.

Тем же тиком закрываются агентские задачи из Check (DK-516): строка вида agent
с прогнанным smoke и непустым разделом «Проверка» доходит до Done без живой
сессии, а тех, кто из Check ждёт человека, тик не трогает вовсе. Отбор идёт
вердиктом `taskctl closable`, закрытие командой `taskctl close`.

Тем же тиком идёт опрос тредов чужого ревью (LLD DK-756, решения 5, 6, 7 и 8):
строку в Blocked с причиной «автор: ...» опрашивает `taskctl review poll`, а
тик по его вердикту заказывает второй круг командой `dashboard round` и зовёт
человека на молчание автора и на слитый поверх замечаний MR. Доска без таких
строк в трекер не ходит вовсе.

Тем же тиком поднимается упавший ход (DK-510): повод `turn_failed` в журнале
уведомителя называет сессию, реестр чатов даёт её панель, и, дождавшись сети,
сторож поднимает окно задачи командой `taskctl run` с репликой «продолжай»
(DK-932). Окну без задачи реплика идёт в его панель. Попыток три на сессию, а
дальше зов человеку с командой продолжения из профиля харнеса. Разбор в README,
раздел «Подъём упавшего хода».
"""
import importlib.util
import json
import cachekeep
import dashboard as dashboard_mod
import launchd
import os
import re
import shutil
import socket
import say
import subprocess
import sys
import tempfile
import time
from datetime import datetime
from pathlib import Path

DEVKIT = Path(__file__).resolve().parent.parent.parent
NOTIFIER = DEVKIT / "hooks" / "notify.py"

GOALS_DIR = "~/.devkit/goals"
# Записи этапов работы: ~/.devkit/runs/<ID>-<slug>.run, поле «root» называет
# основной чекаут задачи. Реестр целей знает только корни живых циклов, а
# разговор с задачей идёт и вне цикла, поэтому корни на обход берутся из обоих
# мест (internal/stage пишет запись на каждый вердикт и на каждый вопрос).
RUNS_DIR = "~/.devkit/runs"
CONF = "~/.devkit/watch.local"
LOG = "~/.devkit/goal-watch.log"
LOG_LIMIT = 100 * 1024
LOG_KEEP = 500

IDLE = 45 * 60       # порог простоя по умолчанию, секунды
EVERY = 5 * 60       # как часто launchd будит сторожок, секунды
# Сколько прогонов сторожка можно пропустить, прежде чем это находка доктора:
# один пропуск бывает и от спящей машины, три подряд значит носитель не работает.
HEARTBEAT_MISS = 3

STAMP = "%Y-%m-%dT%H:%M:%S"
STAMP_FORMATS = (STAMP, "%Y-%m-%dT%H:%M", "%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M")
GOAL_LOG = ".devkit/goal-%s.log"
# Раздел файла цели, куда пишут строки команды цикла, и время в такой строке.
# Пишутся они двумя видами: снимок квоты гейта («- снимок 2026-09-13T14:26: ...»)
# и запись сделанного («- 2026-09-13 14:26-22:12, ...; continue»), у второй
# время идёт парой «начало-конец» и конец бывает следующим днём.
GOAL_JOURNAL = "Журнал"
JOURNAL_TIME = re.compile(
    r"(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2})(?:-(?:(\d{4}-\d{2}-\d{2})[T ])?(\d{2}:\d{2}))?")
# Потолок ожидания подпроцесса и грация мягкого снятия, секунды. Потолок стоит
# выше собственного предела выката у shipctl (ключ `deploy_timeout`, умолчание
# 30m): сторожок обязан дать ему упасть по-своему и отметить провал на доске, а
# не убить раньше времени. Правится ключом `timeout` в ~/.devkit/watch.local.
# Грация это время между SIGTERM и SIGKILL: отметка провала это вызов
# `taskctl fail` и зов уведомителя, секунды, и полминуты кроют их с запасом,
# оставаясь на два порядка ниже потолка.
TIMEOUT = 35 * 60
GRACE = 30
BOARD = "docs/TASKS.md"
IN_PROGRESS = "In progress"
CHECK = "Check"
BLOCKED = "Blocked"
BACKLOG = "Backlog"
# Строка ответа вердикт-команды taskctl (closable, abandoned): голый ID значит
# «делать можно», проза и перечень отказов идут ниже и под этот вид не подходят.
VERDICT_ID = re.compile(r"^[A-Z][A-Z0-9]*-\d+$")
# Причина блока с машинным префиксом «вопрос:» паркует задачу вопросом человека
# (LLD DK-400, решение 2): только такую строку будит лежащий в разговоре ответ,
# «окружение:» и проза ждут своего молча.
PARKED = "[блок: вопрос:"
# Причина блока «автор:» паркует строку чужого ревью, ждущую ответа коллеги в
# тредах MR (LLD DK-756, решение 5): такую строку тик опрашивает через API
# трекера, а не ищет ей ответ в разговоре.
REVIEW_PARKED = "[блок: автор:"
# Причины блока «слияние:» и «закрытие:» паркуют строку ожиданием соседа
# (DK-932). Событие сверяет `taskctl wake`: правило совпадения живёт там одно на
# close, merge и тик, а тику остаётся знать, есть ли на доске такие строки.
WAIT_PARKED = ("[блок: слияние:", "[блок: закрытие:")
# Суффикс «[взвод]» на строке Backlog это согласие человека на самостоятельный
# старт (DK-934), часовая форма «[взвод: <время>]» добавляет к нему срок
# (DK-1466). Такую строку поднимает тот же `taskctl wake`: снятость рёбер,
# назначенный час и ворота ёмкости он считает сам, а тику остаётся знать, есть
# ли на доске взвод. Игла без закрывающей скобки ловит обе формы суффикса.
ARMED = "[взвод"
# Машинные разряды причины блока целиком (LLD DK-400, решение 2; DK-756,
# решения 5 и 6; DK-932). Цель, припаркованная таким разрядом, ждёт события, а
# не стоит: сторожок держит её запись и молчит, пока её не поднимет обход
# ждущих. Разряд «окружение:» тоже машинный, но события у него нет, и цель с ним
# судится как всякая другая.
MACHINE_PARKED = (PARKED, REVIEW_PARKED) + WAIT_PARKED
# Источники записи реестра, по которым окно считается окном задачи: сессию
# подняли заказом, она родилась в дереве задачи либо привязана человеком. Слова
# те же, что у ownSources в internal/taskhead: только такое окно `taskctl run`
# признаёт живым окном задачи, а упавший ход окна с другим источником (диспетчер
# двигал строку командами доски) поднимается репликой в его же панель.
OWN_SOURCES = ("заказ", "дерево", "рука")
# Коды `taskctl run` (DK-931): голова поднята, позван человек, сломана
# раскладка, замок занят.
RUN_RAISED, RUN_CALLED, RUN_SETUP, RUN_BUSY = 0, 1, 2, 3
# Вход разговора задачи и признак ожидания рядом с ним. Прежняя пара DK-440
# (.devkit/mail, task-<ID>.inbox) читается наравне с новой один выпуск: ответ,
# написанный до выката, обязан разбудить задачу так же, как написанный после.
CHAT_DIRS = (("chat", "task-%s.in"), ("mail", "task-%s.inbox"))
CHAT_ASK = "task-%s.ask"
# Признак без срока (DK-715) не устаревает по сроку: панель держит его до
# ответа, а не до часов, и `stale_ask` не может мерить его выходом за дедлайн,
# которого у него нет. Страховке всё равно нужен предел на тот редкий случай,
# когда писатель умер между записью признака и парковкой строки (узкое окно
# внутри одного вызова `taskctl ask`): такая строка осталась бы в In progress
# с висящим признаком до конца времён. Предел щедрый: живой вопрос решается
# минутами, а не часами, а тик идёт много чаще этого предела.
ASK_ORPHAN_AGE = 5 * 60
# Реестр чатов задачи (LLD DK-430, решение 1): по нему страховка узнаёт сессию,
# ведущую задачу, и путь её транскрипта.
SESSIONS_LOG = "~/.devkit/sessions.log"
# Порог живости сессии, тот же, что на экране дашборда: молчащий дольше
# транскрипт считается неидущей сессией.
SESSION_LIVE = 12 * 60
# Ключевые слова полей строки реестра, те же, что у писателя hooks/session-task.py
# и у го-читателя internal/sessions: значение поля идёт до следующего слова,
# поэтому пробел в пути транскрипта строку не рассыпает.
REG_KEYS = ("сессия", "задача", "проект", "дерево", "транскрипт", "источник", "повод", "tmux",
            "панель", "родитель")
# Журнал уведомителя: по нему сторож узнаёт про упавший ход (DK-510). Своего
# журнала падений тут нет, notify.py пишет строку на каждое событие сессии,
# включая пропущенный баннер, и состояние сеанса зовётся по всей истории его
# строк, а не по последней: падение сменяется уведомлением простоя через
# минуту, и последняя строка сеанса его не назовёт (DK-1321).
NOTIFY_LOG = "~/.devkit/notify.log"
# Повод, которым уведомитель метит упавший ход. Слово то же, что в
# hooks/notify.py и в матчере события StopFailure.
TURN_FAILED = "turn_failed"
# Поводы, которые не доказывают, что упавший ход пошёл дальше: уведомления
# простоя пишутся и у мёртвого разговора, а событие субагента приходит из
# фоновой сессии. Их-то последними и приносило падение, заслоняя его (DK-1321).
NOT_LIFE = ("idle_prompt", "agent_needs_input", "subagent_stop")
# Исход, которым резюм не поможет: пустой баланс подписки. Берутся вместе
# номер и слово, потому что харнес кладёт их и в тип ошибки, и в текст последней
# реплики, а по одному номеру падение неспецифично.
DEBT_MARK = "402 Insufficient balance"
# Коды причин оперативных эскалаций дежурному (DK-1460). Эскалация ложится
# записью в журнал инцидентов, а не строкой в файл задачи: незакоммиченная
# строка держала грязь в рабочем дереве, и слияние задачи останавливалось на
# записи самого сторожка. Код причины устойчив и различает остановки: по нему
# журнал склеивает повторы одной остановки и разводит разные.
STALE_REASON = "простой головы"
DEBT_REASON = "пустой баланс подписки"
SPENT_REASON = "подъём не помог"
# Счёт попыток подъёма по сессиям: строки «сессия <ID> падение <метка> попыток
# <N> исход <слово>».
RESUME_STATE = "~/.devkit/watch.resume"
# Потолок попыток подъёма на одну сессию. Три это столько же, сколько харнес
# тратит внутри хода на ответ 529 и сколько держит потолок повторов очереди
# слияний (queueRetryLimit): после трёх поданных реплик дело уже не в сети,
# дальше резюму конец, и исход уходит дежурному.
RESUME_TRIES = 3
# Реплика подъёма. Слово короткое нарочно: оно уезжает в ленту разговора и
# читается там наравне с репликами человека.
RESUME_WORD = "продолжай"
# Грация вокруг метки падения, секунды. Транскрипт пишется за секунду до того,
# как хук отдаёт строку журналу, и без грации своя же запись падения читалась
# бы движением разговора.
RESUME_GRACE = 60
# Возраст падения, после которого подъём не подаётся, секунды. Панель зовётся
# по имени, а имя `task-<ID>` переживает свою сессию: через полсуток за ним
# стоит уже другой разговор, и реплика уехала бы чужому. Инцидент, ради
# которого сторож заведён, меряется десятками минут. Полсуток простоя это уже
# исчерпание: попытки тут не тратятся, исход уходит дежурному (DK-1321).
RESUME_STALE = 12 * 60 * 60
# Проба сети: TCP до входа API с коротким потолком. Сети нет, значит подъём
# ждёт следующего тика и попытки не тратит. Отвалившийся вход в клиента этой
# пробой не ловится, он живёт задачей DK-578.
NET_HOST = "api.anthropic.com"
NET_PORT = 443
NET_TIMEOUT = 4
# Хвост журнала запусков, из которого берётся последняя метка времени: файл
# растёт всю жизнь проекта, и читать его целиком каждые пять минут незачем.
# Размер тут с запасом на ночь: строки расписания идут каждые пять минут и
# уносят последний живой вызов далеко от конца файла.
TAIL = 128 * 1024
# Порядок ключей записи реестра: сначала то, что пишет гейт, потом отметки
# сторожка. Незнакомые ключи не теряются, они дописываются в хвост.
KEYS = ("goal", "root", "file", "seen", "stopped", "shouts")

LABEL = "ru.devkit.goal-watch"
PLIST = "~/Library/LaunchAgents/%s.plist" % LABEL


def home_path(home, path):
    """Путь из шапки модуля с подставленным домом: тесты гоняют сторожок на
    своём доме, живой прогон на настоящем."""
    tail = path[2:] if path.startswith("~/") else path
    return Path(home) / tail


def default_home():
    return Path(os.path.expanduser("~"))


def stamp_of(text):
    """Метка времени строки, None если не разобрана."""
    text = (text or "").strip()
    for fmt in STAMP_FORMATS:
        try:
            return datetime.strptime(text, fmt)
        except ValueError:
            pass
    return None


def read_entry(path):
    """Запись реестра словарём. Формат тот же, что у остальных локальных файлов
    devkit: строки `ключ = значение`, решётка комментарий."""
    data = {}
    try:
        text = Path(path).read_text(encoding="utf-8", errors="replace")
    except OSError:
        return data
    for ln in text.splitlines():
        ln = ln.strip()
        if not ln or ln.startswith("#"):
            continue
        key, sep, val = ln.partition("=")
        if sep:
            data[key.strip()] = val.strip()
    return data


def write_entry(path, data):
    lines = ["%s = %s" % (k, data[k]) for k in KEYS if data.get(k)]
    lines += ["%s = %s" % (k, v) for k, v in sorted(data.items()) if k not in KEYS]
    try:
        Path(path).write_text("\n".join(lines) + "\n", encoding="utf-8")
    except OSError:
        pass


def conf_minutes(key, default, home=None):
    """Число минут из ~/.devkit/watch.local в секундах. Нет файла, нет строки или
    строка непонятная, значит умолчание."""
    home = default_home() if home is None else home
    for name, val in read_entry(home_path(home, CONF)).items():
        if name != key:
            continue
        try:
            minutes = int(val)
        except ValueError:
            return default
        return minutes * 60 if minutes > 0 else default
    return default


def conf_idle(home=None):
    """Порог простоя в секундах: строка `idle = <минуты>` в ~/.devkit/watch.local."""
    return conf_minutes("idle", IDLE, home)


def conf_timeout(home=None):
    """Потолок ожидания подпроцесса в секундах: строка `timeout = <минуты>` там
    же, где порог простоя."""
    return conf_minutes("timeout", TIMEOUT, home)


def here(start=None):
    """Корень проекта, из которого запущен сторожок: ближайший каталог вверх по
    дереву с `.devkit` внутри. Тем же поиском журнал запусков находят сами
    утилиты. Не нашлось значит строки в журнал никто и не пишет, и окну
    достаётся сам путь запуска."""
    path = os.path.abspath(start or os.getcwd())
    while True:
        if os.path.isdir(os.path.join(path, ".devkit")):
            return path
        up = os.path.dirname(path)
        if up == path:
            return os.path.abspath(start or os.getcwd())
        path = up


def run_soft(argv, timeout=None, grace=GRACE, **kw):
    """Запуск подпроцесса с мягким снятием по времени. Отвечает тем же
    `CompletedProcess`, что `subprocess.run`, и на месте его же.

    Не уложившемуся вызову сначала идёт SIGTERM, и только не вышедшему за грацию
    SIGKILL. Разница тут не косметическая: через тот же запускатель катится
    разлив очереди, а `shipctl` при провале выката сам ставит признак провала и
    зовёт `taskctl fail`. Под SIGKILL от `subprocess.run(timeout=...)` он не
    успевает ничего, и провал остаётся строкой в журнале сторожка, до доски не
    доходя.

    Строка о снятии дописывается в вывод: без неё снятый вызов в отчёте тика
    неотличим от вызова, упавшего своим кодом."""
    proc = subprocess.Popen(argv, **kw)
    snip = ""
    try:
        out, err = proc.communicate(timeout=timeout)
    except subprocess.TimeoutExpired:
        proc.terminate()
        snip = "по SIGTERM"
        try:
            out, err = proc.communicate(timeout=grace)
        except subprocess.TimeoutExpired:
            proc.kill()
            snip = "по SIGKILL, за грацию %s не вышел" % say.human_age(grace)
            out, err = proc.communicate()
    if snip and isinstance(out, str):
        out = "%s\nвызов не уложился в %s и снят %s" % (
            (out or "").rstrip(), say.human_age(timeout or 0), snip)
    return subprocess.CompletedProcess(argv, proc.returncode, out, err)


class Timed:
    """Запускатель служебных вызовов сторожка с потолком ожидания. Повисший
    подпроцесс без него держит сторожок до убийства launchd, и остаток обхода не
    случается вовсе. Снимается вызов мягко, это работа `run_soft`."""

    def __init__(self, call, timeout=None):
        self.call = run_soft if call is None else call
        self.timeout = TIMEOUT if timeout is None else timeout

    def __call__(self, argv, **kw):
        kw.setdefault("timeout", self.timeout)
        kw.setdefault("grace", GRACE)
        try:
            return self.call(argv, **kw)
        except subprocess.TimeoutExpired:
            return subprocess.CompletedProcess(
                argv, 124, "вызов не уложился в %s и снят" % say.human_age(self.timeout), None)


def last_round_stamp(root, goal):
    """Момент последней строки журнала цикла `.devkit/goal-<ID>.log`, None если
    журнала нет. Туда пишет строку каждый виток, и оболочка, и живой чат ключом
    `--say`, так что это движение самого цикла, а не его окружения."""
    try:
        with open(os.path.join(root, GOAL_LOG % goal), "rb") as f:
            f.seek(0, os.SEEK_END)
            f.seek(max(0, f.tell() - TAIL))
            tail = f.read().decode("utf-8", "replace")
    except OSError:
        return None
    for ln in reversed(tail.splitlines()):
        st = stamp_of(ln.split(" ")[0])
        if st is not None:
            return st
    return None


def last_journal_stamp(path):
    """Момент последней записи в «Журнале» файла цели, None если файла нет или
    записей в нём ещё нет. Строку журнала пишут только команды цикла
    (`agentctl spend --record` снимок квоты, `agentctl lap` запись сделанного),
    поэтому это тоже след самого цикла.

    Времена в записи идут парой «начало-конец», и берётся из них самое позднее:
    запись, закрывшая пятичасовой виток, сделана в его конце."""
    try:
        text = Path(path).read_text(encoding="utf-8", errors="replace")
    except (OSError, TypeError):
        return None
    best = None
    for ln in goal_section(text, GOAL_JOURNAL):
        for m in JOURNAL_TIME.finditer(ln):
            day, beg, end_day, end = m.group(1), m.group(2), m.group(3), m.group(4)
            for st in (stamp_of("%s %s" % (day, beg)),
                       stamp_of("%s %s" % (end_day or day, end)) if end else None):
                if st is not None and (best is None or st > best):
                    best = st
    return best


def goal_section(text, name):
    """Строки раздела файла цели по его заголовку, без самого заголовка. Разбор
    тут свой и простой: заголовок второго уровня открывает раздел, следующий
    такой же его закрывает."""
    out, inside = [], False
    for ln in text.splitlines():
        if ln.startswith("## "):
            inside = ln[3:].strip() == name
            continue
        if inside:
            out.append(ln)
    return out


def board_row(root, goal_id):
    """Раздел доски и строка цели в нём: («In progress», «| DK-100 | ... |»).
    Пустой раздел значит, что цели на доске нет либо доски нет вовсе.

    Доска читается тут напрямую, а не через `taskctl show`: сторожок обязан
    работать и тогда, когда на машине сломано всё остальное, включая бинари
    devkit и их место в PATH."""
    try:
        text = Path(root, BOARD).read_text(encoding="utf-8", errors="replace")
    except OSError:
        return "", ""
    section = ""
    for ln in text.splitlines():
        if ln.startswith("## "):
            section = ln[3:].strip()
            continue
        if not ln.startswith("|"):
            continue
        cell = ln.split("|")[1].strip() if ln.count("|") > 1 else ""
        if cell == goal_id:
            return section, ln
    return "", ""


def board_section(root, goal_id):
    return board_row(root, goal_id)[0]


def parked_by_machine(row):
    """Припаркована ли строка машинной причиной: суффикс «[блок: <разряд>: ...]»
    с разрядом из тех, что снимает не рука человека, а событие. Проза в причине
    значит ожидание без источника события, и такую строку сторожок судит как
    всякую другую."""
    return any(mark in row for mark in MACHINE_PARKED)


def board_present(root):
    return Path(root, BOARD).is_file()


# -- пробуждение припаркованных вопросом --------------------------------------

def chat_hook():
    """Модуль подхвата реплики hooks/chat-in.py либо None. Признак ожидания .ask
    у разговора задачи читается тем же разбором, каким его читает подхват, иначе
    вторая копия формата разъехалась бы с первой на первой же правке. Дефис в
    имени файла не годится для import, поэтому модуль грузится по пути."""
    return hook_module("chat-in")


def hook_module(name):
    search_path = sys.path[:]
    sys.path.insert(0, str(DEVKIT / "hooks"))
    try:
        spec = importlib.util.spec_from_file_location(
            "devkit_" + name.replace("-", "_"), str(DEVKIT / "hooks" / (name + ".py")))
        if spec is None or spec.loader is None:
            return None
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        return mod
    except (OSError, ImportError, SyntaxError):
        return None
    finally:
        sys.path[:] = search_path


def task_tree(root, task_id):
    """Дерево задачи по правилу shipctl (treePath): ../<проект>-<id нижним
    регистром>. Дерево переживает парковку, и разговор задачи с ответом лежит
    в нём, а спрашивающий из основного чекаута оставляет его там же."""
    top = os.path.normpath(root.rstrip(os.sep))
    return os.path.join(os.path.dirname(top), os.path.basename(top) + "-" + task_id.lower())


def section_rows(root, section, needle=""):
    """ID задач корня, стоящих в названной секции доски, при непустом needle
    только строки с этой подстрокой. Доска читается напрямую, а не через
    `taskctl list`: сторожок работает и там, где бинари devkit сломаны.

    Имя секции сверяется началом заголовка: у Check в заголовке стоит пояснение
    («## Check (готово, ждёт проверки пользователем)»), и точное равенство
    прошло бы мимо всей секции молча."""
    try:
        text = Path(root, BOARD).read_text(encoding="utf-8", errors="replace")
    except OSError:
        return []
    rows, here = [], False
    for ln in text.splitlines():
        if ln.startswith("## "):
            here = ln[3:].strip().startswith(section)
            continue
        if not here or not ln.startswith("|") or (needle and needle not in ln):
            continue
        cell = ln.split("|")[1].strip() if ln.count("|") > 1 else ""
        if cell and cell != "ID" and not set(cell) <= set("-: "):
            rows.append(cell)
    return rows


def parked_rows(root):
    """Задачи корня, припаркованные вопросом: список ID."""
    return section_rows(root, BLOCKED, PARKED)


def lying_answer(root, task_id, now, hook=None):
    """Ответ задаче, лежащий в её разговоре, и счёт пропущенных адресных строк.
    Ответом задаче считается только безадресная строка: адрес у реплики это
    адресат разговора, и строка «..., сессии <ID>: ...» написана живому окну, а
    не задаче (LLD DK-430, решение 2). Разбор адресата берётся у подхвата тем же
    импортом, каким берётся срок ожидания: вторая копия формата разъехалась бы с
    первой на первой же правке.

    Разговор ищется в двух деревьях, основном и дереве задачи: исполнитель
    спрашивает из своего дерева, диспетчер из основного. Свежий признак ожидания
    .ask отдаёт разговор инструменту ожидания, и будить рано: ответ заберёт сам
    ждущий заход, паркуется только вопрос, оставшийся без ответа."""
    hook = chat_hook() if hook is None else hook
    if hook is None:
        return None, 0
    until_now = time.mktime(now.timetuple())
    lying = []
    for base in (root, task_tree(root, task_id)):
        for sub, pattern in CHAT_DIRS:
            d = os.path.join(base, ".devkit", sub)
            until = hook.ask_stamp(os.path.join(d, CHAT_ASK % task_id))
            if until is not None and until > until_now:
                return None, 0
            lying.append(os.path.join(d, pattern % task_id))
    addressed = 0
    for src in lying:
        try:
            with open(src, encoding="utf-8", errors="replace") as f:
                lines = [l.strip() for l in f.read().split("\n") if l.strip()]
        except OSError:
            continue
        for line in lines:
            if not hook.addressee(line):
                return line, addressed
            addressed += 1
    return None, addressed


def drop_asks(root, task_id):
    """Снимает все возможные признаки ожидания задачи, в обоих деревьях и в
    обеих раскладках имён чата. Пробуждение отвечает и за эту уборку: признак
    без срока (DK-715) не устаревает сам, и переживи он пробуждение, панель
    рисовала бы вопрос уже не ждущей строке до второго вопроса или ручного
    вмешательства."""
    for base in (root, task_tree(root, task_id)):
        for sub, _ in CHAT_DIRS:
            path = os.path.join(base, ".devkit", sub, CHAT_ASK % task_id)
            try:
                os.remove(path)
            except OSError:
                pass


def devkit_bin(name, which=None):
    """Путь бинаря devkit для вызовов тика. launchd даёт сторожку системный
    PATH без каталога бинарей, поэтому за PATH стоят каталоги установки
    релиза, те же, что перебирает update."""
    which = shutil.which if which is None else which
    found = which(name)
    if found:
        return found
    import update
    for d in update.BIN_DIRS:
        cand = os.path.expanduser(os.path.join(d, name))
        if os.access(cand, os.X_OK):
            return cand
    return ""


def taskctl_bin(which=None):
    return devkit_bin("taskctl", which)


# Умолчание ключа hook у wake: подхват грузится самим тиком. Отдельная метка
# вместо None тут потому, что None это законное значение «подхват не
# загрузился», и стенд обязан уметь его передать.
LOAD_HOOK = object()


def progress_rows(root):
    """ID задач корня, стоящих в In progress."""
    return section_rows(root, IN_PROGRESS)


def session_rows(home=None):
    """Строки реестра чатов разобранными полями, в порядке записи. Читателей у
    реестра двое, страховка ожидания и подъём упавшего хода, и разбор у них
    один."""
    home = default_home() if home is None else home
    try:
        text = home_path(home, SESSIONS_LOG).read_text(encoding="utf-8", errors="replace")
    except OSError:
        return []
    rows = []
    for ln in text.splitlines():
        f = ln.split()
        if len(f) < 3 or f[1] != "сессия":
            continue
        vals, key = {}, ""
        for tok in f[1:]:
            if tok in REG_KEYS and vals.get(key):
                key = tok
                continue
            if not key:
                key = tok
                continue
            vals[key] = (vals[key] + " " + tok).strip() if vals.get(key) else tok
        rows.append(vals)
    return rows


def session_alive(sid, now, home=None):
    """Идёт ли сессия sid прямо сейчас. Мера одна на дашборд и на сторожок:
    свежесть транскрипта, путь к которому лежит готовым полем в реестре чатов.
    Незнакомая сессия и пустое поле это «не идёт»: страховке нужен живой
    собеседник, а не запись о нём."""
    if not sid:
        return False
    path = ""
    for vals in session_rows(home):
        if vals.get("сессия") == sid:
            path = vals.get("транскрипт", "")
    if not path or path == "-":
        return False
    try:
        mod = os.path.getmtime(path)
    except OSError:
        return False
    return time.mktime(now.timetuple()) - mod < SESSION_LIVE


def stale_ask(root, task_id, now, hook):
    """Протухший признак ожидания задачи: путь, ждущая сессия и суть вопроса.
    Свежий признак значит, что заход ждёт ответа сам, и трогать его нечем.
    Признак со сроком устаревает по сроку. Признак без срока (DK-715, поле
    `until` в разборе `None`) по сроку не устареет никогда, и мерить его
    приходится возрастом самого файла с потолком `ASK_ORPHAN_AGE`: свежий
    такой признак трогать нечем, а залежавшийся при мёртвой сессии (второй
    гейт у звонящего park_stale) это и есть брошенное ожидание. Ищется в обоих
    деревьях, основном и дереве задачи: инструмент пишет признак в чекаут, а
    брошенный ход бывает и в дереве задачи."""
    until_now = time.mktime(now.timetuple())
    for base in (root, task_tree(root, task_id)):
        for sub, _ in CHAT_DIRS:
            path = os.path.join(base, ".devkit", sub, CHAT_ASK % task_id)
            ask = hook.ask_fields(path)
            if ask is None:
                continue
            if ask["until"] is not None:
                if ask["until"] > until_now:
                    return None
            else:
                try:
                    age = until_now - os.path.getmtime(path)
                except OSError:
                    continue
                if age < ASK_ORPHAN_AGE:
                    return None
            return {"path": path, "session": ask["session"],
                    "question": "; ".join(q for q in ask["questions"] if q)}
    return None


def park_stale(root, now, call=None, taskctl=None, hook=LOAD_HOOK, home=None):
    """Страховка ожидания: паркует строку, за которой остался протухший признак
    и не осталось живой сессии. Возврат это строки отчёта, как у пробуждения.

    Норма это парковка самим инструментом, страховка идёт тем же тиком, что и
    пробуждение, и повторный проход ничего не меняет: припаркованная строка из
    In progress уже ушла. Признак снимается вместе с парковкой, иначе следующий
    тик считал бы его брошенным заново."""
    call = subprocess.run if call is None else call
    bin = taskctl_bin() if taskctl is None else taskctl
    lines = []
    rows = progress_rows(root)
    if hook is LOAD_HOOK:
        hook = chat_hook() if rows else None
    if rows and hook is None:
        lines.append("корень %s: подхват реплики hooks/chat-in.py не загрузился, "
                     "признак ожидания разбирать нечем: брошенные вопросы стоят" % root)
        return lines
    for tid in rows:
        ask = stale_ask(root, tid, now, hook)
        if ask is None:
            continue
        if session_alive(ask["session"], now, home):
            lines.append("задача %s в %s: ожидание брошено, но сессия %s жива: "
                         "с вопросом разбирается сам заход" % (tid, root, ask["session"]))
            continue
        if not bin:
            lines.append("задача %s в %s: ожидание брошено, а бинаря taskctl нет ни в "
                         "PATH, ни в каталогах релиза: строка стоит в In progress" % (tid, root))
            continue
        reason = "вопрос: " + (ask["question"] or "заход спросил человека и не дождался ответа")
        try:
            p = call([bin, "-C", root, "move", tid, "blocked", "--reason", reason,
                      "-m", "docs(tasks): %s припаркована брошенным вопросом" % tid, "--push"],
                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                     env={**os.environ, "DEVKIT_BOARD_SYNC": "1"})
        except OSError as e:
            lines.append("задача %s в %s: припарковать не вышло, %s" % (tid, root, e))
            continue
        if p.returncode != 0 and ("запись доски отложена:" in (p.stdout or "")
                                  or tid in progress_rows(root)):
            lines.append("задача %s в %s: taskctl отказал с кодом %d: %s"
                         % (tid, root, p.returncode, (p.stdout or "").strip()))
            continue
        try:
            os.remove(ask["path"])
        except OSError:
            pass
        if p.returncode != 0:
            # Строка из In progress ушла, значит парковка отработала, а
            # споткнулся её хвост: доска не уехала в origin. Признак снимается
            # всё равно, иначе он лежал бы вечно, а неуехавшая доска называется
            # в отчёте: чинит её человек; следующий тик к ней не возвращается.
            lines.append("задача %s в %s припаркована страховкой, но доска не уехала в origin: %s"
                         % (tid, root, (p.stdout or "").strip()))
            continue
        lines.append("задача %s в %s припаркована страховкой: ход ожидания убит, живой сессии за строкой нет"
                     % (tid, root))
    return lines


# -- возврат брошенных строк ---------------------------------------------------

def return_abandoned(root, call=None, taskctl=None):
    """Возврат брошенных строк: долг, взятый у диффа на сдаче, попадает на
    конец жизни исполнителя, и строка стоит в In progress без ветки и сессии,
    которых не видит ни очередь, ни повторный pick (DK-1417). Возврат это
    строки отчёта, как у страховки ожидания.

    Кого возвращать, отвечает `taskctl abandoned`, а не разбор доски тут:
    следы работы и возраст строки живут у taskctl, и вторая копия этих правил
    в питоне разошлась бы с первой. Возвращённая строка уезжает в Backlog
    командой move, как парковка идёт своим move: за тиком никого нет, и доска,
    оставленная грязной, отбила бы следующий merge предполётом. Живая строка
    тиком не трогается вовсе: у неё есть след, и отказ вердикта молчит."""
    call = subprocess.run if call is None else call
    bin = taskctl_bin() if taskctl is None else taskctl
    lines = []
    if not progress_rows(root):
        return lines
    if not bin:
        lines.append("корень %s: строка в In progress без следов работы, а бинаря taskctl "
                     "нет ни в PATH, ни в каталогах релиза: возврат стоит" % root)
        return lines
    try:
        p = call([bin, "-C", root, "abandoned"], stdout=subprocess.PIPE,
                 stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        return ["корень %s: спросить taskctl abandoned не вышло, %s" % (root, e)]
    if p.returncode != 0:
        return ["корень %s: taskctl abandoned отказал с кодом %d: %s"
                % (root, p.returncode, " ".join((p.stdout or "").split()))]
    for ln in (p.stdout or "").splitlines():
        tid = ln.strip()
        if not VERDICT_ID.match(tid):
            break
        try:
            r = call([bin, "-C", root, "move", tid, "backlog",
                      "-m", "docs(tasks): %s возвращена тиком, работы за строкой нет" % tid,
                      "--push"],
                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                     env={**os.environ, "DEVKIT_BOARD_SYNC": "1"})
        except OSError as e:
            lines.append("задача %s в %s: вернуть не вышло, %s" % (tid, root, e))
            continue
        if r.returncode != 0 and ("запись доски отложена:" in (r.stdout or "")
                                  or tid in progress_rows(root)):
            lines.append("задача %s в %s: taskctl отказал с кодом %d: %s"
                         % (tid, root, r.returncode, " ".join((r.stdout or "").split())))
            continue
        if r.returncode != 0:
            # Строка из In progress ушла, значит возврат отработал, а споткнулся
            # его хвост: доска не уехала в origin. Чинит её человек, следующий
            # тик к возвращённой строке не возвращается.
            lines.append("задача %s в %s возвращена тиком, но доска не уехала в origin: %s"
                         % (tid, root, (r.stdout or "").strip()))
            continue
        lines.append("задача %s в %s возвращена тиком: работы за строкой нет, "
                     "очередь берёт её заново" % (tid, root))
    return lines


# -- подъём упавшего хода -----------------------------------------------------

def notify_events(home=None, tail=TAIL):
    """История событий каждой сессии из журнала уведомителя: словарь «начало ID
    сессии -> список полей строк» по времени записи. Журнал пишет первые восемь
    знаков ID, полный ID и адрес лежат в реестре чатов.

    История нужна целиком, а не последнее событие: падение хода сменяется
    уведомлением простоя через минуту, и по последней строке сеанс упавший
    выглядел бы живым (DK-1321). Ключи строки разбираются по первому
    вхождению: текст баннера едет хвостом и своё слово «повод» в разбор не
    заносит, а сам он отдаётся полем «text» с метки «текст»: по нему ищется
    исход, которым резюм не поможет."""
    home = default_home() if home is None else home
    path = home_path(home, NOTIFY_LOG)
    try:
        with open(path, "rb") as fh:
            fh.seek(0, os.SEEK_END)
            fh.seek(max(0, fh.tell() - tail))
            text = fh.read().decode("utf-8", errors="replace")
    except OSError:
        return {}
    hist = {}
    for ln in text.splitlines():
        f = ln.split()
        if len(f) < 4:
            continue
        when = stamp_of(f[0])
        if when is None:
            continue
        vals, at = {}, None
        for i, tok in enumerate(f):
            if tok in ("сессия", "повод", "задача", "проект") and tok not in vals \
                    and i + 1 < len(f):
                vals[tok] = f[i + 1]
            if tok == "текст" and at is None:
                at = i
        sid = vals.get("сессия", "-")
        if sid == "-" or not vals.get("повод"):
            continue
        hist.setdefault(sid, []).append({
            "when": when, "reason": vals["повод"],
            "task": vals.get("задача", "-"), "project": vals.get("проект", "-"),
            "text": " ".join(f[at + 1:]) if at is not None else ""})
    # Строки журнала пишутся по одной, но в файле их порядок ломают и чужой
    # хвост, и писавшие параллельно события: для истории важен ход времени.
    for events in hist.values():
        events.sort(key=lambda ev: ev["when"])
    return hist


def session_fall(events):
    """Последнее падение хода в истории сеанса и оживление после него. Возврат
    (падение, оживление): падение это поле строки повода turn_failed,
    оживление событие после него, чей повод доказывает, что разговор пошёл
    дальше. Второе пустое, когда оживления нет, и оба пустые, когда падения
    нет вовсе: сеанс не падал либо его падение уже вышло из хвоста журнала."""
    last = -1
    for i, ev in enumerate(events):
        if ev["reason"] == TURN_FAILED:
            last = i
    if last < 0:
        return None, None
    for ev in events[last + 1:]:
        if ev["reason"] not in NOT_LIFE:
            return events[last], ev
    return events[last], None


def debt_reason(text):
    """Имя причины, которой резюм не поможет, либо пусто. Сюда же пустой
    баланс подписки: ход не поднимется ни на одной попытке, и три тика под
    ним прожжены впустую."""
    low = (text or "").lower()
    if "insufficient balance" in low or ("402" in low and "insufficient" in low):
        return DEBT_MARK
    return ""


def duty_incident(root, task, reason, why, now=None, home=None):
    """Оперативная эскалация дежурному записью в журнал инцидентов (DK-1460).
    Возврат это слово для строки отчёта, где запись лежит либо почему её
    не было.

    Запись это адрес дежурного (DK-1323): дежурный находит её тем же обходом
    журнала, что и остановки конвейера, а исторические строки с меткой в
    файлах задач продолжают читаться наравне с ней. Коммитимых файлов запись
    не трогает: строка в файле задачи оставляла грязь в рабочем дереве, и
    слияние задачи останавливалось на записи самого сторожка. Задачи у
    разговора может не быть (чат без задачи, общий отказ конвейера), и это
    не отказ: адреса у инцидента нет, и исход уходит громким зовом человеку
    в местах вызова. Отказ журнала называется словами, а не пропускается:
    молчание было бы ложной отметкой успешной эскалации."""
    if not task or task == "-":
        return "записи нет: у разговора нет задачи"
    import duty
    hook = duty.incidents_mod()
    if hook is None:
        return "запись не ушла: модуль инцидентов не нашёлся"
    ident = hook.report(task, reason, why, root=str(root), home=home, now=now)
    if not ident:
        return "запись не ушла: журнал инцидентов не записался"
    return "инцидент %s" % ident


def net_probe(host=NET_HOST, port=NET_PORT, timeout=NET_TIMEOUT):
    """Есть ли сеть до входа API. Проба это TCP-соединение с коротким потолком:
    ответ службы тут не нужен, нужен факт, что пакеты ходят."""
    try:
        socket.create_connection((host, port), timeout).close()
    except OSError:
        return False
    return True


def chat_address(sid, home=None):
    """Адрес разговора по началу ID сессии: последняя строка реестра чатов, чей
    ID начинается на sid. Пустой ответ значит, что сессии в реестре нет."""
    found = None
    for vals in session_rows(home):
        if vals.get("сессия", "").startswith(sid):
            found = vals
    return found


def field(row, key):
    """Поле строки реестра без прочерка: незаполненное поле пишется знаком «-»,
    и читателю оно то же самое, что пустое."""
    val = (row or {}).get(key, "")
    return "" if val == "-" else val


def read_resume(home=None):
    """Счёт попыток подъёма по сессиям."""
    home = default_home() if home is None else home
    data = {}
    try:
        text = home_path(home, RESUME_STATE).read_text(encoding="utf-8", errors="replace")
    except OSError:
        return data
    for ln in text.splitlines():
        f = ln.split()
        if len(f) < 8 or f[0] != "сессия":
            continue
        try:
            tries = int(f[5])
        except ValueError:
            continue
        data[f[1]] = {"stamp": f[3], "tries": tries, "said": f[7]}
    return data


def write_resume(data, home=None):
    home = default_home() if home is None else home
    path = home_path(home, RESUME_STATE)
    lines = ["сессия %s падение %s попыток %d исход %s" % (
        sid, st["stamp"], st["tries"], st["said"]) for sid, st in sorted(data.items())]
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("\n".join(lines) + ("\n" if lines else ""), encoding="utf-8")
    except OSError:
        pass


def talking(row, when):
    """Идёт ли в разговоре ход прямо сейчас. Мера это транскрипт: запись позже
    метки падения значит, что кто-то уже поднял ход, и вторая реплика легла бы
    поверх работающего."""
    path = field(row, "транскрипт")
    if not path:
        return False
    try:
        mod = os.path.getmtime(path)
    except OSError:
        return False
    return mod > time.mktime(when.timetuple()) + RESUME_GRACE


def pane_alive(name, call=None, tmux=None):
    """Стоит ли панель разговора в tmux. Имя ищется точным («=имя»), иначе tmux
    берёт первую подходящую по началу."""
    call = subprocess.run if call is None else call
    if not tmux or not name:
        return False
    try:
        p = call([tmux, "has-session", "-t", "=" + name],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError:
        return False
    return p.returncode == 0


def say_pane(name, word, call=None, tmux=None):
    """Подать реплику в панель разговора. Возврат (получилось, слова).

    Дорога та же, которой agentctl подаёт виток модели (`usage.go`), текст
    ключом `-l` и ввод отдельным Enter."""
    call = subprocess.run if call is None else call
    if not tmux:
        return False, "бинаря tmux нет в PATH, подать реплику нечем"
    target = "=%s:" % name
    for step in (["send-keys", "-t", target, "-l", word],
                 ["send-keys", "-t", target, "Enter"]):
        try:
            p = call([tmux] + step, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        except OSError as e:
            return False, "tmux не запустился, %s" % e
        if p.returncode != 0:
            return False, "tmux отказал на send-keys с кодом %d" % p.returncode
    return True, "реплика «%s» подана в панель %s" % (word, name)


def run_head(root, task, call=None, taskctl=None):
    """Подъём головы задачи командой `taskctl run` (DK-931) с репликой
    «продолжай»: живое окно задачи получает её, а без живого окна лестница идёт
    дальше, как у любого подъёма. Возврат это код лестницы и слова вывода одной
    строкой."""
    call = subprocess.run if call is None else call
    bin = taskctl_bin() if taskctl is None else taskctl
    if not bin:
        return RUN_SETUP, "бинаря taskctl нет ни в PATH, ни в каталогах релиза"
    try:
        p = call([bin, "-C", root, "run", task, "--order", RESUME_WORD],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        return RUN_SETUP, str(e)
    return p.returncode, " ".join((p.stdout or "").split())


def lift_rows(root, call=None, taskctl=None, home=None, remaining=None):
    """Подъём строк, оставшихся в работе без живой сессии (DK-1157). Возврат это
    строки отчёта, как у пробуждения и страховки.

    Стоит после страховки нарочно: строка, которую та увела в Blocked за
    брошенным вопросом, на этом тике уже не поднимается. Саму механику держит
    модуль lift, тик только зовёт её по корню."""
    import lift
    try:
        state_home = str(home_path(default_home() if home is None else home, "~/.devkit"))
        lines, raised = lift.lift_root(
            root, call=call, taskctl=taskctl, home=state_home,
            left=None if remaining is None else remaining[0])
        if remaining is not None:
            remaining[0] = max(0, remaining[0] - raised)
        return lines
    except Exception as e:
        return ["корень %s: подъём осиротевших строк не отработал, %s" % (root, e)]


def duty_rows(root, call=None, taskctl=None, home=None, app_only=False):
    """Дежурный по записям исхода корня (DK-1323). Возврат это строки отчёта.

    Стоит за подъёмом осиротевших строк: одна и та же работа не должна
    уезжать и туда, и сюда. Саму механику держит модуль duty, тик только зовёт
    её по корню."""
    import duty
    try:
        recovery_call = None if isinstance(call, Timed) and call.call is run_soft else call
        return duty.duty_root(root, call=call, taskctl=taskctl, home=home,
                              recovery_call=recovery_call, app_only=app_only)
    except Exception as e:
        return ["корень %s: разбор дежурного не отработал, %s" % (root, e)]


def resume_failed(now, call=None, home=None, tmux=None, probe=None, taskctl=None):
    """Подъём упавшего хода (DK-510, DK-1321). Возврат это строки отчёта, как
    у пробуждения и страховки.

    Обрыв посреди ответа уже ведёт notify через turn_recover, такие падения
    этот тик пропускает по отметке владения. Собственные попытки харнеса
    короче инцидента, ради которого сторож заведён. Закрытый на переезде
    ноутбук возвращается в сеть через десятки минут, а ход к тому времени давно
    упал. Тик видит падение по журналу уведомителя, дожидается сети и подаёт
    реплику «продолжай» в панель того же разговора, отчего лента продолжается в
    той же сессии.

    Падение ищется по всей истории сеанса, а не по последнему поводу:
    уведомление простоя приходит через минуту после падения и раньше съедало
    его. Снимает счёт оживление после падения, то есть событие разговора, а не
    уведомление простоя и не конец фонового субагента.

    Счёт попыток идёт по сессиям и переживает новое падение. Три подряд значит,
    что дело уже не в сети: дальше резюму конец, и исход уходит дежурному
    строкой в файле задачи да уведомлением. Тем же исходом кончаются простой
    старше двенадцати часов и падение, которого резюм не вылечит (пустой баланс
    подписки), попытки на них не тратятся. Слой дежурного агента появится в
    DK-1323, здесь остаётся его адрес: слово «эскалация дежурному» в записи.

    Барьер идущего хода стоит раньше исхода и раньше счёта попыток. Последняя
    реплика подъёма могла сработать, а ход длиться дольше тика: своего повода в
    журнале он ещё не написал, и по одному счёту такой разговор выглядел бы не
    поднявшимся. Живой транскрипт гасит и подъём, и исход."""
    call = subprocess.run if call is None else call
    home = default_home() if home is None else home
    tmux = shutil.which("tmux") if tmux is None else tmux
    probe = net_probe if probe is None else probe
    state = read_resume(home)
    lines, net, live = [], None, set()
    for sid, events in sorted(notify_events(home).items()):
        fall, alive = session_fall(events)
        if fall is None or alive is not None:
            # Падения нет вовсе либо сеанс после него ожил: счёт попыток
            # снимается, и следующее падение начинает его заново.
            state.pop(sid, None)
            continue
        # Этот обрыв уже принадлежит хуку; второй отправитель нарушит лимит.
        managed = home_path(home, "~/.devkit/turn-recover/%s.json" % sid)
        try:
            if json.loads(managed.read_text()).get("managed"):
                continue
        except (OSError, ValueError):
            pass
        live.add(sid)
        prev = state.get(sid, {})
        mark = fall["when"].strftime(STAMP)
        tries = prev.get("tries", 0)
        fresh = prev.get("stamp") != mark
        said_before = prev.get("said")

        def keep(said, line=""):
            state[sid] = {"stamp": mark, "tries": tries, "said": said}
            if line and (fresh or prev.get("said") != said):
                lines.append(line)

        row = chat_address(sid, home)
        if row is None:
            keep("адрес", "сессия %s: ход упал, а сессии нет в реестре чатов: "
                          "адреса для подъёма нет" % sid)
            continue
        task = field(row, "задача") or (fall["task"] if fall["task"] != "-" else "")
        root = field(row, "дерево") or here()
        if task:
            import taskstate
            run = taskstate.app_runs(home, root, [task]).get(task)
            if run and run["appChat"] in ("", field(row, "сессия")):
                state.pop(sid, None)
                continue

        def outcome(title, why, reason):
            # Исход идёт дежурному: инцидент в журнале и фоновое уведомление
            # (DK-1323, DK-1460). Слой дежурного поднимается тиком по записи
            # журнала, а громкий зов человеку остаётся хвостом его разбора,
            # а не этим уведомлением. Команда продолжения в тихий уведомитель
            # не едет: её носит хвост разбора, когда ясно, чем кончился исход.
            note = duty_incident(root, task, reason, "%s, сессия %s" % (why, sid),
                                 now, home)
            said = shout(title, "%s в %s: %s. Исход дежурному: инцидент в журнале "
                                "и это фоновое уведомление; поднимется дежурный"
                         % (sid, os.path.basename(root.rstrip("/")), why),
                         root, call, task, quiet=True)
            keep("эскалация", "сессия %s: %s; исход дежурному, %s; %s"
                              % (sid, why, note, said))

        if said_before == "зов" or (said_before == "эскалация" and not fresh):
            # Зов или исход уже ушли, и по тому же падению сторож молчит:
            # баннер каждые пять минут человек выключит вместе со сторожком.
            # Новое падение со своей меткой исход несёт заново.
            keep(said_before)
            continue
        if talking(row, fall["when"]):
            keep("идёт", "сессия %s: ход упал, но разговор пишет дальше: подъём не нужен" % sid)
            continue
        age = time.mktime(now.timetuple()) - time.mktime(fall["when"].timetuple())
        if age > RESUME_STALE:
            # Простой старше двенадцати часов это исчерпание заранее: реплика
            # за такое падение уехала бы чужому разговору, и попытки на него
            # не тратятся, исход уходит дежурному.
            human = say.human_age(age)
            outcome("ход упал %s назад" % human,
                    "ход упал %s назад, простой старше двенадцати часов" % human,
                    STALE_REASON)
            continue
        debt = debt_reason(fall.get("text"))
        if debt:
            # Пустой баланс резюмом не лечится: три попытки прожгли бы время
            # тика, и исход уходит дежурному сразу с названием причины.
            outcome("ход упал: " + debt, debt + ": резюмом не лечится", DEBT_REASON)
            continue
        if tries >= RESUME_TRIES:
            outcome("ход упал: подъём не помог",
                    "подъём не помог %d раз подряд" % RESUME_TRIES, SPENT_REASON)
            continue
        pane = field(row, "tmux")
        if not pane:
            keep("панель", "сессия %s: ход упал, а панели у разговора нет: реплику подъёма "
                           "подать некуда, продолжает человек" % sid)
            continue
        if not pane_alive(pane, call, tmux):
            # Панель ушла вместе с процессом: это уже не упавший ход, а
            # кончившаяся сессия, и поднимать её сторожу нечем. Попытка на такое
            # не тратится, а про само падение человеку сказал баннер DK-172.
            keep("панель", "сессия %s: ход упал, а панели %s в tmux уже нет: "
                           "разговор кончился вместе с ней" % (sid, pane))
            continue
        net = probe() if net is None else net
        if not net:
            keep("сеть", "сессия %s: ход упал, а сети нет: подъём ждёт следующего тика, "
                         "попытка не тратится" % sid)
            continue
        if task and field(row, "источник") in OWN_SOURCES:
            # Окно задачи поднимает та же лестница, что любой подъём головы
            # (DK-931, DK-932): живому окну задачи уходит реплика, а окно,
            # умершее вместе с панелью, сюда не доходит, его отсеял барьер выше.
            code, note = run_head(root, task, call, taskctl)
            if code == RUN_BUSY:
                keep("оболочка", "сессия %s: ход упал, а голову %s держит оболочка конвейера "
                                 "(замок занят): упавший ход она разбирает сама" % (sid, task))
                continue
            if code == RUN_CALLED:
                keep("зов", "сессия %s: ход упал, поднять голову %s нечем, taskctl run позвал "
                            "человека; %s" % (sid, task, note))
                continue
            ok = code == RUN_RAISED
            if not ok:
                note = "taskctl run отказал с кодом %d: %s" % (code, note)
        else:
            ok, note = say_pane(pane, RESUME_WORD, call, tmux)
        tries += 1
        state[sid] = {"stamp": mark, "tries": tries, "said": "подъём" if ok else "отказ"}
        lines.append("сессия %s: ход упал, подъём %d из %d; %s"
                     % (sid, tries, RESUME_TRIES, note))
    # Сессия, чьи строки уехали из хвоста журнала, счёта больше не просит:
    # без уборки её запись лежала бы в файле до конца времён.
    write_resume({k: v for k, v in state.items() if k in live}, home)
    return lines


# -- закрытие агентской задачи из Check ---------------------------------------

PIPELINE_STATE = "~/.devkit/watch.pipeline"


def pipeline_incidents(root, operation, failures, home=None, call=None, taskctl=None):
    """Первый отказ остаётся в журнале, второй одинаковый уходит дежурному.
    Успех и штатное ожидание снимают память повтора. За живой головой или
    сессией задачи разбирается её исполнитель, нового разбора не поднимаем."""
    if home is None:
        return list(failures.values())
    path = home_path(home, PIPELINE_STATE)
    try:
        memory = json.loads(path.read_text(encoding="utf-8"))
        if not isinstance(memory, dict):
            memory = {}
    except (OSError, ValueError):
        memory = {}
    key = root + ":" + operation
    previous = memory.get(key) or {}
    if not isinstance(previous, dict):
        previous = {}
    import lift
    rows, _ = lift.board_rows(root, call=call, taskctl=taskctl) if any(t != "*" for t in failures) else ([], "")
    active = {r.get("id") for r in rows
              if (r.get("stage_session") or "").startswith(lift.ALIVE)
              or r.get("stage_head") == "голова жива"}
    current, lines = {}, []
    for task, line in failures.items():
        if task != "*" and (task in active or lift.head_up(task, home_path(home, "~/.devkit"))):
            continue
        prev = previous.get(task) or {}
        same = isinstance(prev, dict) and prev.get("line") == line
        entry = {"line": line, "sent": same and prev.get("sent", False)}
        current[task] = entry
        if not same:
            lines.append(line)
        else:
            recorded = duty_incident(root, task if task != "*" else None,
                                     operation, line, home=home)
            if recorded.startswith("инцидент "):
                # Повтор доводит счётчик той же записи, а строка отчёта и зов
                # уходят один раз: тик повторяется каждые пять минут, и дежурный
                # по той же остановке не поднимается дважды.
                if not entry["sent"]:
                    lines.append("%s; исход дежурному, %s" % (line, recorded))
                entry["sent"] = True
            elif not entry["sent"]:
                diagnostic = ("shipctl -C %s queue --drain --json" % root if operation == "слияние"
                              else "shipctl -C %s ship --drain" % root if operation == "выкат"
                              else "taskctl -C %s closable" % root)
                said, delivered = shout_result("конвейер стоит: " + operation,
                                               line + "; " + recorded + "; диагностика: " + diagnostic,
                                               root, call, task=None if task == "*" else task)
                entry["sent"] = delivered
                lines.append("%s; %s; уведомление: %s" % (line, recorded, said))
    if current:
        memory[key] = current
    else:
        memory.pop(key, None)
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(memory, ensure_ascii=False), encoding="utf-8")
    except OSError as e:
        lines.append("память отказов конвейера не записана: %s" % e)
    return lines


def close_agent(root, call=None, taskctl=None, home=None):
    """Закрывает строки Check, которые вправе закрыть автоматика. Возврат это
    строки отчёта, как у пробуждения и страховки.

    Задачу вида agent прогоняет и закрывает сам агент, но сессия кончается
    раньше закрытия чаще, чем доживает до него: слитая, выкаченная и
    прогнанная строка стоит в Check до следующей живой сессии, и человек видит
    вставший конвейер там, где делать ему нечего. Тик доводит такую строку до
    Done сам.

    Кого закрывать, отвечает `taskctl closable`, а не разбор доски тут:
    вид приёмки, форма файла задачи и рубеж непустой «Проверки» живут у
    taskctl, и вторая копия этих правил в питоне разошлась бы с первой на
    первой же правке. Повтор отказа закрытия уходит дежурному; без бинаря
    остаётся уведомление по корню: задачи для адресного разбора нет.

    Закрытие идёт `taskctl -C <корень> close <ID> -m ... --push`, как парковка
    идёт своим move: за тиком никого нет, и правка доски, оставленная грязной
    в основном чекауте, отбила бы следующий merge предполётом. Успешное
    закрытие видно журналом, уведомление остаётся повтору общего сбоя.
    """
    call = subprocess.run if call is None else call
    bin = taskctl_bin() if taskctl is None else taskctl
    if not section_rows(root, CHECK):
        return pipeline_incidents(root, "закрытие Check", {}, home, call, bin)
    if not bin:
        if home is None:
            return []
        return pipeline_incidents(root, "закрытие Check",
                                  {"*": "бинаря taskctl нет: закрытие Check стоит"}, home, call, bin)
    try:
        p = call([bin, "-C", root, "closable"], stdout=subprocess.PIPE,
                 stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        return pipeline_incidents(root, "закрытие Check",
                                  {"*": "корень %s: спросить taskctl closable не вышло, %s" % (root, e)},
                                  home, call, bin)
    if p.returncode != 0:
        return pipeline_incidents(root, "закрытие Check",
                                  {"*": "корень %s: taskctl closable отказал с кодом %d: %s"
                                   % (root, p.returncode, " ".join((p.stdout or "").split()))},
                                  home, call, bin)
    lines, failures = [], {}
    for ln in (p.stdout or "").splitlines():
        tid = ln.strip()
        if not VERDICT_ID.match(tid):
            break
        try:
            r = call([bin, "-C", root, "close", tid,
                      "-m", "docs(tasks): %s закрыта тиком сторожка" % tid, "--push"],
                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        except OSError as e:
            failures[tid] = "задача %s в %s: закрыть не вышло, %s" % (tid, root, e)
            continue
        if r.returncode != 0 and tid in section_rows(root, CHECK):
            failures[tid] = ("задача %s в %s: taskctl отказал с кодом %d: %s"
                             % (tid, root, r.returncode, " ".join((r.stdout or "").split())))
            continue
        if r.returncode != 0:
            # Строка из Check ушла, значит закрытие отработало, а споткнулся
            # его хвост: доска не уехала в origin. Чинит её человек, следующий
            # тик к закрытой строке не возвращается.
            lines.append("задача %s в %s закрыта тиком, но доска не уехала в origin: %s"
                         % (tid, root, (r.stdout or "").strip()))
            continue
        lines.append("задача %s в %s закрыта тиком: вид agent, smoke прогнан, "
                     "раздел «Проверка» непуст" % (tid, root))
    return lines + pipeline_incidents(root, "закрытие Check", failures, home, call, bin)


# -- опрос тредов чужого ревью ------------------------------------------------

def review_rows(root):
    """Строки ревью корня, ждущие ответа автора: список ID. Отбор идёт по
    машинной причине парковки «автор:», как пробуждение идёт по «вопрос:»
    (LLD DK-400, решение 2; LLD DK-756, решение 5). Остальные парковки опрос
    не трогает, и доска без таких строк в сеть не ходит вовсе."""
    return section_rows(root, BLOCKED, REVIEW_PARKED)


def review_round(root, tid, call=None, dashboard=None):
    """Второй круг по строке: заказ уходит в живую сессию задачи, а без неё
    поднимается новая. Обе дороги держит `dashboard round`, та же команда, что
    поднимает работу с экрана: живые сессии, подписки и права машинного контура
    живут у дашборда, и вторая копия этих правил в питоне разошлась бы с первой
    на первой правке.

    Возврат это строка отчёта и признак, что второй круг начат. Не начатый
    круг это повод позвать человека: реплика автора уже лежит в MR, и молчание
    тут неотличимо от штатной работы."""
    call = subprocess.run if call is None else call
    bin = devkit_bin("dashboard") if dashboard is None else dashboard
    if not bin:
        return ("задача %s в %s: бинаря dashboard нет ни в PATH, ни в каталогах релиза: "
                "второй круг начинает человек" % (tid, root)), False
    try:
        p = call([bin, "round", "-C", root, tid],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        return ("задача %s в %s: второй круг не начат, %s" % (tid, root, e)), False
    text = " ".join((p.stdout or "").split())
    if p.returncode != 0:
        return ("задача %s в %s: второй круг не начат, dashboard round отказал с кодом %d: %s"
                % (tid, root, p.returncode, text)), False
    return ("задача %s в %s: %s" % (tid, root, text)), True


def review_poll(root, now, call=None, taskctl=None, dashboard=None):
    """Опрос тредов чужого MR по строкам, ждущим автора. Возврат это строки
    отчёта, как у пробуждения.

    Ходит в трекер не тик, а `taskctl review poll <ID> --json`: адрес MR,
    id тредов, шаг опроса и порог молчания лежат в журнале ревью и в
    `.devkit/review.conf`, туда же уезжает пометка строки. Тику остаётся то,
    чего доска не знает: разбудить второй круг и позвать человека."""
    call = subprocess.run if call is None else call
    bin = taskctl_bin() if taskctl is None else taskctl
    rows = review_rows(root)
    if not rows:
        return []
    if not bin:
        return ["корень %s: строки ревью ждут автора (%d), а бинаря taskctl нет ни в PATH, "
                "ни в каталогах релиза: треды не опрошены" % (root, len(rows))]
    lines = []
    for tid in rows:
        try:
            p = call([bin, "-C", root, "review", "poll", tid, "--json",
                      "-m", "docs(tasks): %s опрос тредов MR" % tid, "--push"],
                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        except OSError as e:
            lines.append("задача %s в %s: опрос тредов не вышел, %s" % (tid, root, e))
            continue
        out = (p.stdout or "").strip()
        if p.returncode != 0:
            lines.append("задача %s в %s: taskctl review poll отказал с кодом %d: %s"
                         % (tid, root, p.returncode, " ".join(out.split())))
            continue
        try:
            verdict = json.loads(out)
        except ValueError:
            lines.append("задача %s в %s: вердикт опроса не разобрался: %s"
                         % (tid, root, " ".join(out.split())))
            continue
        lines += ["задача %s в %s: %s" % (tid, root, ln) for ln in verdict.get("lines") or []]
        lines += review_act(root, tid, verdict, call, dashboard)
    return lines


def review_act(root, tid, verdict, call, dashboard):
    """Что тик делает с вердиктом опроса: будит второй круг, зовёт человека
    либо молчит. Судьбу строки и пометки правит сама команда доски, тику
    остаётся то, что живёт вне доски."""
    lines = []
    if verdict.get("events"):
        line, started = review_round(root, tid, call, dashboard)
        lines.append(line)
        if not started:
            lines.append(shout("%s: автор ответил в тредах MR" % tid,
                               "; ".join(verdict["events"]) + ". Второй круг начать некому: " + line,
                               root, call, tid))
        return lines
    if verdict.get("silence"):
        lines.append(shout("%s: автор молчит" % tid,
                           "Ответа в тредах MR нет дольше порога, пора потолкать коллегу.",
                           root, call, tid))
        return lines
    if verdict.get("fate") and verdict.get("noise"):
        lines.append(shout("%s: MR слит поверх замечаний" % tid,
                           "MR слит, а блокирующие замечания ревью остались открытыми.",
                           root, call, tid))
    return lines


def wake_raise(root, tid, call=None, taskctl=None):
    """Пробуждение припаркованной вопросом строки: заказ уходит в
    `taskctl wake <ID>` (DK-932). Команда снимает признак ожидания и парковку и
    поднимает голову задачи лестницей `taskctl run` (DK-931). Возврат это строка
    отчёта и признак, что строка вышла из Blocked.

    Своей копии подъёма у тика нет: предполёт, порядок ходов и лестница
    носителей живут в taskctl, и вторая копия этих правил в питоне разошлась бы
    с первой на первой правке. Отказ не роняет тик: предполёт отказывает до
    снятия парковки, строка остаётся припаркованной вопросом с лежащим ответом,
    отчёт называет причину словами, и следующий тик повторит заход."""
    call = subprocess.run if call is None else call
    bin = taskctl_bin() if taskctl is None else taskctl
    if not bin:
        return ("задача %s в %s: ответ лежит, а бинаря taskctl нет ни в PATH, ни в "
                "каталогах релиза: строка стоит в Blocked" % (tid, root)), False
    try:
        p = call([bin, "-C", root, "wake", tid, "--push"],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        return ("задача %s в %s: сессия не поднята, %s: строка стоит в Blocked"
                % (tid, root, e)), False
    text = " ".join((p.stdout or "").split())
    if p.returncode != 0:
        return ("задача %s в %s: сессия не поднята, taskctl wake отказал с кодом %d: %s"
                % (tid, root, p.returncode, text)), False
    return ("задача %s в %s разбужена ответом: %s" % (tid, root, text)), True


def wake(root, now, call=None, hook=LOAD_HOOK, taskctl=None):
    """Будит припаркованные вопросом строки корня с лежащим ответом. Возврат
    это строки отчёта, по одной на будимость и итог на корень: тик молчит о
    корне только там, где парковок нет вовсе.

    Своего `taskctl move` у тика тут нет: и возврат строки в In progress, и
    подъём её головы делает `taskctl wake <ID>` одним ходом (DK-922, DK-932).
    У задачи, поднятой рукой, планировщика нет вовсе: оболочка конвейера вышла
    по стопу wait_human и снесла окно, и строка, разбуженная одним только move,
    стояла бы в работе с непрочитанным ответом во входе. Разделить эти два хода
    нельзя и по второй причине: припаркованная строка это единственное, чем
    задача видна следующему тику, и снятая до неудачного подъёма парковка
    оставляла бы её без подъёмщика вовсе. Поэтому отказ подъёма тик только
    называет словами: строка стоит в Blocked, ответ лежит, а следующий заход
    повторит.

    Не загрузившийся подхват останавливает пробуждение всего корня, и тик
    говорит об этом строкой отчёта: разбирать адресата своей копией формата
    нельзя, а будить не разбирая значит гнать в origin правку доски по чужой
    реплике."""
    call = subprocess.run if call is None else call
    lines, woke = [], 0
    parked = parked_rows(root)
    if hook is LOAD_HOOK:
        hook = chat_hook() if parked else None
    if parked and hook is None:
        lines.append("корень %s: подхват реплики hooks/chat-in.py не загрузился, "
                     "разбирать адресата нечем: припаркованные строки стоят" % root)
        return lines
    for tid in parked:
        answer, addressed = lying_answer(root, tid, now, hook)
        if not answer:
            if addressed:
                lines.append("задача %s в %s: во входе лежат реплики с адресатом сессии (%d), "
                             "ответом задаче они не считаются: строка стоит в Blocked"
                             % (tid, root, addressed))
            continue
        line, raised = wake_raise(root, tid, call, taskctl)
        lines.append(line)
        if not raised:
            continue
        # Признак ожидания снимает сам подъём, и в обоих деревьях (wakeRow в
        # tools/taskctl/wake.go). Тут подметаются прежние имена DK-440:
        # taskctl знает только .devkit/chat, а признак, написанный до выката
        # имён, пережил бы пробуждение и рисовал бы в панели вопрос уже не
        # ждущей строке.
        drop_asks(root, tid)
        woke += 1
    if parked:
        lines.append("корень %s: припаркованных вопросом %d, разбужено %d"
                     % (os.path.basename(root.rstrip("/")), len(parked), woke))
    return lines


def waiters(root, call=None, taskctl=None):
    """Обход ждущих (DK-932, DK-934): строки Blocked с причиной «слияние: <ID>»
    или «закрытие: <ID>» и взведённые строки Backlog. Поднимают их первыми
    `shipctl merge` и `taskctl close` в конце своей работы, а тик добирает
    событие, прошедшее мимо них: слияние или закрытие руками, упавший хвост,
    событие до выката утилит. Взведённой строке тик нужен и сам по себе:
    ёмкость, которой ей не хватило прошлым проходом, освобождается без всякого
    события доски.

    Правило совпадения, перевод строки и подъём держит `taskctl wake`, тик его
    только зовёт, и только по корню, где такие строки есть: доска без ждущих
    тику процесса не стоит. Возврат это строки отчёта, пусто там, где
    ждущих нет или событие ещё не случилось."""
    rows = [tid for needle in WAIT_PARKED for tid in section_rows(root, BLOCKED, needle)]
    rows += section_rows(root, BACKLOG, ARMED)
    if not rows:
        return []
    call = subprocess.run if call is None else call
    bin = taskctl_bin() if taskctl is None else taskctl
    name = os.path.basename(root.rstrip("/"))
    if not bin:
        return ["корень %s: строки ждут подъёма (%d), а бинаря taskctl нет ни в PATH, ни в "
                "каталогах релиза: обход ждущих не прошёл" % (name, len(rows))]
    try:
        p = call([bin, "-C", root, "wake", "--quiet", "--push"],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        return ["корень %s: обход ждущих не вышел, %s" % (name, e)]
    lines = ["корень %s: %s" % (name, ln.strip()) for ln in (p.stdout or "").splitlines() if ln.strip()]
    if p.returncode != 0:
        lines.append("корень %s: taskctl wake вышел с кодом %d: строки, оставшиеся стоять, "
                     "повторит следующий тик" % (name, p.returncode))
    return lines


def quota_snap(call=None, agentctl=None):
    """Съём остатка подписок тем же тиком (DK-633): снимок квоты обязан свежеть
    и без живых сессий, иначе между заходами он стоит часами, а корректор
    вердикта слепнет ровно к началу следующей задачи. Снимает
    `agentctl quota refresh --all --if-stale`: перечень подписок, порог
    свежести и замок живут в agentctl, тик его только будит, а панель
    /usage и кабинет z.ai дёргаются не чаще протухания снимка. PATH
    собирается как у launchd-агента дашборда: системное умолчание launchd не
    знает ни tmux, ни claude, которыми снимается панель первой подписки.

    Возврат это отчёт тика целиком и строка для журнала сторожка либо None.
    В отчёт идёт разбор по харнесам как есть: живой случай 15:59 из DK-633
    разбирался вслепую ровно потому, что деталь резалась до счёта. В журнал
    идёт счёт исходов, и только когда что-то снялось, оставлено или отказало,
    а «всё свежо» капало бы туда каждые пять минут."""
    call = subprocess.run if call is None else call
    bin = devkit_bin("agentctl") if agentctl is None else agentctl
    if not bin:
        line = ("снимок квоты: бинаря agentctl нет ни в PATH, ни в каталогах "
                "релиза, снимки стареют до ручного refresh")
        return line, line
    import dashboard
    env = dict(os.environ)
    env["PATH"] = dashboard.agent_path(bin)
    try:
        p = call([bin, "quota", "refresh", "--all", "--if-stale"],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, env=env)
    except OSError as e:
        line = "снимок квоты: съём не запустился, %s" % e
        return line, line
    text = (p.stdout or "").strip()
    if p.returncode != 0:
        flat = " ".join(text.split())
        return ("снимок квоты: съём кончился кодом %d\n%s" % (p.returncode, text),
                "снимок квоты: съём кончился кодом %d: %s" % (p.returncode, flat[:500]))
    first = text.splitlines()[0] if text else ""
    note = None
    if re.search(r"(снято|оставлено) [1-9]", first):
        note = "снимок квоты: %s" % first
    return "снимок квоты: %s" % text, note


NO_DRAIN = "разлив не нужен"


# Горизонт разбора продлений, минуты: потоки, молчащие дольше, тик не читает.
# Окно продления часового TTL доходит до порога выгоды (около 16 часов
# простоя), и горизонт берётся из окна истечения, чтобы не резать живые
# потоки после перерыва тика; дальше режутся только мёртвые деревья.
CACHEKEEP_IDLE_MIN = int((cachekeep.keep_horizon() + 59) // 60)


def cache_keep(root, call=None, devkitctl=None):
    """Продление кеша простаивающих потоков корня (DK-1312): тик зовёт
    `devkitctl cachekeep -C <корень> --max-idle <минуты>`, и поток, простаивающий
    дольше TTL кеша, получает продлевающий запрос клиентом своего харнеса,
    пока чтение дешевле перезаписи префикса. Дома журналов, resume по харнесу
    и порог выгоды решает сам cachekeep, тик его только будит, с горизонтом
    разбора, чтобы не читать чужие мёртвые деревья каждые пять минут.

    Пустой обход (нет журналов, нет решений, нечего продлевать) выходит нулём
    или кодом 2 и значимым не считается: иначе журнал сторожка тонул бы в нём
    на каждом тике. Значимым считается состоявшееся продление, истечение кеша
    и провал вызова. Провал не поднимает код тика: строка о нём идёт в журнал,
    а повторять уведомление из сторожка значило бы звонить дважды.

    PATH собирается как у съёма квоты: продлевающий запрос уходит клиентом
    харнеса через agentctl, которого системный PATH launchd не знает. Тик
    обходит все дома подписок, поэтому DEVKIT_HARNESS из окружения сессии
    до дочернего вызова не доходит: сужение остаётся прямой команде cachekeep."""
    call = subprocess.run if call is None else call
    bin = devkit_bin("devkitctl") if devkitctl is None else devkitctl
    name = os.path.basename(root.rstrip("/"))
    if not bin:
        return ("корень %s: бинаря devkitctl нет ни в PATH, ни в каталогах "
                "релиза: кеш простаивающих потоков не продлевается" % name), True
    import dashboard
    env = dict(os.environ)
    env["PATH"] = dashboard.agent_path(bin)
    env.pop("DEVKIT_HARNESS", None)
    try:
        p = call([bin, "cachekeep", "-C", root, "--max-idle", str(CACHEKEEP_IDLE_MIN)],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, env=env)
    except OSError as e:
        return ("корень %s: продление кеша не вышло, %s" % (name, e)), True
    text = " ".join((p.stdout or "").split())
    if p.returncode not in (0, 2):
        return ("корень %s: продление кеша упало с кодом %d: %s"
                % (name, p.returncode, text)), True
    if re.search(r"продлено [1-9]|истекло [1-9]", text):
        return ("корень %s: %s" % (name, text)), True
    return ("корень %s: %s" % (name, text if text else "продлений не нужно")), False


def drain(root, call=None, shipctl=None, home=None, taskctl=None):
    """Разлив поезда корня (LLD DK-306, решения 2 и 4): тик зовёт
    `shipctl -C <корень> ship --drain`, чтобы поезд, оставшийся без получателя
    после перезагрузки или падения сессий, не стоял до ручного ship. Разлив
    идемпотентен: пустой поезд, занятая очередь, сломанный прод и занятый чужим
    заходом конвейер выходят нулём со строкой «разлив не нужен», и такой исход
    значимым не считается. Возврат это строка отчёта и признак значимости:
    значимое (выкат или провал) идёт в журнал сторожка, остальное только в
    отчёт тика, иначе журнал тонул бы в пустом поезде каждые пять минут.

    Провал вызова не поднимает код тика и не глушит остальные корни:
    уведомление на провал деплоя шлёт сам shipctl через признак провала и
    taskctl fail. Повтор одного отказа на следующем тике уходит уведомлением
    по корню один раз до успеха или смены причины."""
    call = subprocess.run if call is None else call
    bin = devkit_bin("shipctl") if shipctl is None else shipctl
    name = os.path.basename(root.rstrip("/"))
    if not bin:
        line = ("корень %s: бинаря shipctl нет ни в PATH, ни в каталогах релиза: "
                "поезд стоит до ручного ship" % name)
        return line, bool(pipeline_incidents(root, "выкат", {"*": line}, home, call, taskctl))
    try:
        p = call([bin, "-C", root, "ship", "--drain"],
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        line = "корень %s: разлив не вышел, %s" % (name, e)
        entries = pipeline_incidents(root, "выкат", {"*": line}, home, call, taskctl)
        return line, bool(entries)
    text = " ".join((p.stdout or "").split())
    if p.returncode != 0:
        line = "корень %s: разлив упал с кодом %d: %s" % (name, p.returncode, text)
        entries = pipeline_incidents(root, "выкат", {"*": line}, home, call, taskctl)
        return line, bool(entries)
    pipeline_incidents(root, "выкат", {}, home, call, taskctl)
    return ("корень %s: %s" % (name, text)), NO_DRAIN not in (p.stdout or "")


NO_QUEUE = "очередь слияний пуста"


def merge_queue(root, call=None, shipctl=None, home=None, taskctl=None):
    """Разлив очереди слияний (DK-1218): тик зовёт
    `shipctl -C <корень> queue --drain`, и одна готовая ветка уходит в main.
    Одна за заход, а не все: слияние с полным прогоном в свежем дереве идёт
    минутами, и следующая ветка едет следующим тиком.

    Очередь стоит раньше разлива поезда нарочно. Слияние копит поезд, а разлив
    его везёт: в обратном порядке только что слитая ветка ждала бы выката
    целый тик. Замок конвейера у обоих один, и вторым идёт тот, кто ждёт.

    Пустая очередь, сломанный прод и занятый конвейер выходят нулём со
    строкой «очередь слияний пуста», и такой исход значимым не считается:
    иначе журнал сторожка тонул бы в ней каждые пять минут. Очередь из одних
    снятых строк пустой не считается: снятая работа стоит в составе, и тик
    называет её и причину снятия в отчёте и журнале, а не эскалирует
    дежурному, потому что у снятой уже есть исполнитель и поручение
    (DK-1334). Машинный исход --json отличает такой заход от отказа ворот
    по каждой задаче. Второй одинаковый отказ без живого исполнителя уходит
    дежурному. Возврат тот же, что у разлива поезда: строка отчёта
    и признак значимости."""
    call = subprocess.run if call is None else call
    bin = devkit_bin("shipctl") if shipctl is None else shipctl
    name = os.path.basename(root.rstrip("/"))
    if not bin:
        line = ("корень %s: бинаря shipctl нет ни в PATH, ни в каталогах релиза: "
                "очередь слияний стоит до ручного merge" % name)
        return line, bool(pipeline_incidents(root, "слияние", {"*": line}, home, call, taskctl))
    try:
        p = call([bin, "-C", root, "queue", "--drain"] + (["--json"] if home is not None else []),
                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        line = "корень %s: очередь не разлилась, %s" % (name, e)
        return line, bool(pipeline_incidents(root, "слияние", {"*": line}, home, call, taskctl))
    if home is not None:
        try:
            report = json.loads(p.stdout or "")
            if not isinstance(report, dict) or not isinstance(report.get("items"), list):
                raise ValueError("ожидался объект с items")
        except ValueError:
            line = "корень %s: разлив очереди упал с кодом %d: %s" % (
                name, p.returncode, " ".join((p.stdout or "").split()))
            entries = pipeline_incidents(root, "слияние", {"*": line}, home, call, taskctl)
            return line, bool(entries)
        failures = {}
        for item in report["items"]:
            if isinstance(item, dict) and item.get("failed"):
                task = item.get("id") or "*"
                failures[task] = " ".join(str(item.get("line") or "отказ без причины").split())
        entries = pipeline_incidents(root, "слияние", failures, home, call, taskctl)
        line = "корень %s: %s" % (name, " ".join(str(report.get("line") or "").split()))
        if p.returncode != 0:
            line = "корень %s: разлив очереди упал с кодом %d: %s" % (name, p.returncode, line)
        for item in report["items"]:
            if not isinstance(item, dict) or not item.get("changed"):
                continue
            block = item.get("block")
            task = item.get("id")
            if task and isinstance(block, dict) and block.get("code") == "regcheck":
                said, _ = shout_result("очередь слияний ждёт regcheck", str(item.get("line") or ""),
                                       root, call, task=task)
                entries.append("%s: %s" % (task, said))
        if entries:
            line += "; " + "; ".join(entries)
        return line, bool(entries) or any(isinstance(i, dict) and (i.get("merged") or i.get("changed")
                                                                  or i.get("held"))
                                         for i in report["items"])
    text = " ".join((p.stdout or "").split())
    if p.returncode != 0:
        return ("корень %s: разлив очереди упал с кодом %d: %s" % (name, p.returncode, text)), True
    return ("корень %s: %s" % (name, text)), NO_QUEUE not in (p.stdout or "")


NO_CHECK_RUN = "подъём не нужен"


CHECK_RUN_STATE = "~/.devkit/watch.checkrun"
# Ключ отказа всего корня в памяти повторов: бинаря нет, ответ не разобрался.
CHECK_RUN_ROOT = "*"


def check_run_memory(home):
    if not home:
        return {}
    try:
        got = json.loads(home_path(home, CHECK_RUN_STATE).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {}
    return got if isinstance(got, dict) else {}


def check_run_remember(home, memory):
    if not home:
        return
    path = home_path(home, CHECK_RUN_STATE)
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(memory, ensure_ascii=False, indent=1), encoding="utf-8")
    except OSError:
        pass


def check_run_repeat(seen, key, line):
    """Судьба отказа подъёма с учётом прошлого тика. Первый отказ и отказ с
    новыми словами идут в журнал. Второй одинаковый подряд журнал не трогает, а
    один раз зовёт человека. Дальше тик молчит, пока слова не сменятся или
    строка не выйдет из отказа: слова отказа и есть состояние строки, их
    собирает отбор по секции, виду, отметке smoke и исполнителю разработки."""
    prev = seen.get(key)
    if not isinstance(prev, dict) or prev.get("line") != line:
        seen[key] = {"line": line, "called": False}
        return "journal"
    if not prev.get("called"):
        prev["called"] = True
        return "call"
    return "quiet"


def refuse_repeat(seen, marks, key, line, title, body, root, call, task=None):
    """Отказ подъёма с судьбой прошлого тика: строки для отчёта и журнала.

    Общая часть прогона сценария и контроля (DK-1470): судьбу решает
    check_run_repeat, а различаются у кругов только слова зова человеку.
    Возврат это пара (отчёт, журнал), журнал None значит «мимо журнала»."""
    fate = check_run_repeat(seen, key, line)
    marks[key] = seen[key]
    if fate == "journal":
        return line, line
    if fate == "call":
        said = shout(title, body, root, call, task=task)
        return "%s (повтор отказа, человек позван: %s)" % (line, said), None
    return "%s (повтор отказа, человек уже позван)" % line, None


def check_run(root, call=None, shipctl=None, home=None):
    """Страховка подъёма прогона сценария (DK-718, DK-947): по строкам Check
    корня тик зовёт `shipctl -C <корень> check-run --json`, и строка,
    выкаченная без человека в окне, получает сессию проверяющего командой
    `taskctl run`, тем же путём, что у выката, и без дашборда.

    Поднимает прогон сам выкат, merge при autonomous и ship после выката, а тик
    добирает то, что мимо него проехало: выкат, у которого подъём не вышел,
    голову задачи, которая держала замок и сдала строку, пачку, чей диспетчер
    закрылся раньше перевода в Check. Решает, кому прогон нужен и кому его не
    отдавать, общий отбор internal/checkrun: вторая копия этих правил тут
    разошлась бы с первой на первой правке.

    Возврат это строка отчёта тика и строки для журнала. В журнал идёт поднятое
    и первый отказ. «Поднимать нечего» идёт только в отчёт, иначе журнал тонул
    бы отметками каждые пять минут. До DK-947 тик писал один и тот же отказ
    каждые пять минут, тридцать записей за ночь, и ни разу не позвал человека.
    Теперь второй одинаковый отказ подряд журнал не трогает, а один раз зовёт
    человека уведомлением, и дальше тик молчит до смены состояния строки."""
    call = subprocess.run if call is None else call
    name = os.path.basename(root.rstrip("/"))
    memory = check_run_memory(home)
    was = json.dumps(memory.get(root), sort_keys=True)
    seen = memory.get(root) if isinstance(memory.get(root), dict) else {}
    lines, journal, now = [], [], {}

    def refused(key, line, task=None):
        rep, jour = refuse_repeat(
            seen, now, key, line,
            "%s: проверяющий не поднимается" % name,
            "%s. Отказ повторился на тике сторожка, журнал про него молчит до "
            "смены состояния строки; разобрать и поднять руками: "
            "shipctl -C %s check-run %s" % (line, root, task or ""),
            root, call, task)
        lines.append(rep)
        if jour:
            journal.append("корень %s: %s" % (name, jour))

    if not section_rows(root, CHECK):
        lines.append("в Check пусто, %s" % NO_CHECK_RUN)
    else:
        bin = devkit_bin("shipctl") if shipctl is None else shipctl
        reps = None
        if not bin:
            refused(CHECK_RUN_ROOT, "бинаря shipctl нет ни в PATH, ни в каталогах релиза: "
                                    "прогон сценария поднимать нечем, строки Check ждут человека")
        else:
            try:
                p = call([bin, "-C", root, "check-run", "--json"],
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            except OSError as e:
                refused(CHECK_RUN_ROOT, "подъём прогона не вышел, %s" % e)
            else:
                try:
                    reps = json.loads(p.stdout or "")
                except ValueError:
                    reps = None
                if not isinstance(reps, list):
                    reps = None
                    text = " ".join((p.stdout or "").split())
                    refused(CHECK_RUN_ROOT, "подъём прогона отказал с кодом %d: %s"
                            % (p.returncode, text))
        for rep in reps or []:
            if not isinstance(rep, dict):
                continue
            line, task = str(rep.get("line") or ""), str(rep.get("id") or "")
            if rep.get("failed"):
                refused(task or line, line, task or None)
            elif rep.get("raised"):
                journal.append("корень %s: %s" % (name, line))
                lines.append(line)
            else:
                lines.append(line)
    if now:
        memory[root] = now
    else:
        memory.pop(root, None)
    if json.dumps(memory.get(root), sort_keys=True) != was:
        check_run_remember(home, memory)
    return ("корень %s: %s" % (name, "; ".join(lines))), journal


CONTROL_STATE = "~/.devkit/watch.control"
# Маркер суффикса контроля в строке доски: кандидат контрольного подъёма.
CONTROL_SUF = "[контроль: "


def control_memory(home):
    if not home:
        return {}
    try:
        got = json.loads(home_path(home, CONTROL_STATE).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {}
    return got if isinstance(got, dict) else {}


def control_remember(home, memory):
    if not home:
        return
    path = home_path(home, CONTROL_STATE)
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(memory, ensure_ascii=False, indent=1), encoding="utf-8")
    except OSError:
        pass


def control_run(root, now, call=None, shipctl=None, home=None):
    """Контроль задачи по сроку (DK-1470): по строкам работы с суффиксом
    «[контроль: N]» тик зовет `shipctl -C <корень> control-run --json`, и строка
    в окне срока получает сессию инспектора. Отбор и окно решает общий
    internal/checkrun, тик решает только повторяемость: один подъём на строку в
    день, поднятое отмечается в памяти и в журнале, дежурному уходит тихий зов.
    Отказ живёт судьбой повтора из check_run_repeat: первый идёт в журнал,
    второй одинаковый зовёт человека, дальше тик молчит до смены слов.

    Кандидаты читаются из секций работы без разбора окна: окно решает отбор
    корабля, и вторая копия правила здесь разошлась бы с первой на первой
    правке. Контрольные строки вне окна каждые пять минут отвечают «поднимать
    нечего», и эта строка идёт только в отчёт, не в журнал."""
    call = subprocess.run if call is None else call
    name = os.path.basename(root.rstrip("/"))
    day = now.strftime("%Y-%m-%d")
    memory = control_memory(home)
    state = memory.get(root) if isinstance(memory.get(root), dict) else {}
    was = json.dumps(memory.get(root), sort_keys=True)
    lifted = state.get("lifted") if isinstance(state.get("lifted"), dict) else {}
    seen = state.get("refused") if isinstance(state.get("refused"), dict) else {}
    # Свежие отметки отказа копятся отдельно от прочитанных: ключ, чей отказ
    # ушёл, из памяти выпадает, как у прогона сценария.
    marks = {}
    lines, journal = [], []

    def refused(key, line, task=None):
        rep, jour = refuse_repeat(
            seen, marks, key, line,
            "%s: инспектор контроля не поднимается" % name,
            "%s. Отказ повторился на тике сторожка, журнал про него молчит до "
            "смены состояния строки; поднять руками: "
            "shipctl -C %s control-run %s" % (line, root, task or ""),
            root, call, task)
        lines.append(rep)
        if jour:
            journal.append("корень %s: %s" % (name, jour))

    # Подъём одного дня: вчерашние отметки чистятся, завтра окно зовёт заново.
    lifted = {tid: d for tid, d in lifted.items() if d == day}
    ids = [tid for tid in section_rows(root, IN_PROGRESS, CONTROL_SUF)
           + section_rows(root, BACKLOG, CONTROL_SUF)
           if lifted.get(tid) != day]
    if not ids:
        if lifted:
            lines.append("подъёмы контроля на %s уже сделаны" % day)
        else:
            lines.append("строк с контролем нет, подъём не нужен")
    else:
        bin = devkit_bin("shipctl") if shipctl is None else shipctl
        reps = None
        if not bin:
            refused(CHECK_RUN_ROOT, "бинаря shipctl нет ни в PATH, ни в каталогах релиза: "
                                    "инспектора контроля поднимать нечем, строки контроля ждут человека")
        else:
            try:
                p = call([bin, "-C", root, "control-run"] + ids + ["--json"],
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            except OSError as e:
                refused(CHECK_RUN_ROOT, "подъём контроля не вышел, %s" % e)
            else:
                try:
                    reps = json.loads(p.stdout or "")
                except ValueError:
                    reps = None
                if not isinstance(reps, list):
                    reps = None
                    text = " ".join((p.stdout or "").split())
                    refused(CHECK_RUN_ROOT, "подъём контроля отказал с кодом %d: %s"
                            % (p.returncode, text))
        for rep in reps or []:
            if not isinstance(rep, dict):
                continue
            line, task = str(rep.get("line") or ""), str(rep.get("id") or "")
            if rep.get("failed"):
                refused(task or line, line, task or None)
            elif rep.get("raised"):
                lifted[task] = day
                journal.append("корень %s: %s" % (name, line))
                lines.append(line)
                said = shout("%s: контроль %s" % (name, task or name),
                             "%s. Инспектор контроля поднят тиком сторожка; исход дежурному"
                             % line, root, call, task=task or None, quiet=True)
                lines.append("исход дежурному, %s" % said)
            else:
                lines.append(line)
    if lifted or marks:
        memory[root] = {"lifted": lifted, "refused": marks}
    else:
        memory.pop(root, None)
    if json.dumps(memory.get(root), sort_keys=True) != was:
        control_remember(home, memory)
    return ("корень %s: %s" % (name, "; ".join(lines))), journal


def shout(title, body, root, call=None, task=None, quiet=False):
    """Зов уведомителем: громкий по умолчанию, фоновый ключом quiet.

    Зовётся он из корня проекта, как из оболочки goal-run: по рабочему дереву
    уведомитель собирает заголовок баннера и цель перехода по клику. Цель едет
    ключом `--task`: по полю события лента дашборда ведёт от вставшего цикла к
    строке цели (DK-323). Фоновый уровень идёт исходу дежурному (DK-1323):
    громкий зов там остаётся хвостом разбора."""
    return shout_result(title, body, root, call, task, quiet)[0]


def shout_result(title, body, root, call=None, task=None, quiet=False):
    """Слова уведомителя и подтверждение успешного завершения вызова."""
    call = subprocess.run if call is None else call
    argv = [sys.executable, str(NOTIFIER)]
    if quiet:
        argv.append("--quiet")
    if task:
        argv += ["--task", task]
    try:
        p = call(argv + [title, body], cwd=root,
                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    except OSError as e:
        return str(e), False
    out = (p.stdout or "").strip()
    return out or ("отправлено" if p.returncode == 0 else "код %d" % p.returncode), p.returncode == 0


# Маркеры вердикта витка, при которых цикл стоит осознанно: он позвал человека
# или упёрся и ждёт разбора. Такой стоп подъёмом не трогают, о нём зовут.
GOAL_STOPS = ("wait-human", "stuck", "over", "done")


def carrier_state(entry, now, home=None):
    """Что с носителем цикла: пара (жив ли, слова для отчёта).

    Сторожок мерил одно, время последнего движения, и зов выходил одинаковым в
    двух разных случаях. Цикл, вставший по вердикту витка, ждёт человека.
    Цикл, чья оболочка умерла вместе с машиной, не ждёт ничего и продолжать его
    некому (DK-1160). Мера живости та же, что у задач: свежесть транскрипта
    сессии из записи надзора.
    """
    marker = (entry.get("marker") or "").strip()
    if marker in GOAL_STOPS:
        return True, "цикл встал вердиктом витка «%s», ждёт человека" % marker
    sid = (entry.get("session") or "").strip()
    if not sid or sid == "-":
        return True, "носитель не записан, подъём вслепую не идёт"
    if session_alive(sid, now, home):
        return True, "носитель жив, сессия %s идёт" % sid
    return False, "носитель мёртв: сессии %s на машине нет" % sid


def resume_command(goal, root, devkit=None):
    """Команда продолжения цикла, готовая к запуску: путь до оболочки абсолютный,
    цель и корень названы. Сам сторожок цикл не поднимает (разбор в
    tools/devkitctl/README.md), поэтому в зове человеку остаётся ровно эта
    строка, а не поиск по доке."""
    devkit = DEVKIT if devkit is None else Path(devkit)
    return "python3 %s %s -C %s" % (
        devkit / "kit" / "skills" / "goal-loop" / "goal-run.py", goal, root)


def moved_at(entry, root, path):
    """Когда цикл двигался последний раз. Источника три, и все три это следы
    самого цикла: строка журнала цикла, запись в «Журнале» файла цели и строка
    гейта в самой записи. Берётся самый свежий, потому что живого цикла хватает
    и одного: цикл на долгом прогоне в «Журнал» часами не пишет, зато метит
    повороты строкой журнала, а цикл, только что отчитавшийся записью, журнала
    пока не трогал. Не разобран ни один источник, значит берётся время самой
    записи, иначе цель осталась бы без надзора.

    Вызов утилиты devkit в проекте (журнал `.devkit/log`) источником не был бы
    ошибкой, а стал: писать туда может любая соседняя сессия, и 12 сентября цель
    простояла ночь при живых соседях, потому что порог тишины не наступал
    никогда (DK-971)."""
    marks = [m for m in (last_round_stamp(root, entry.get("goal")),
                         last_journal_stamp(entry.get("file")),
                         stamp_of(entry.get("seen"))) if m]
    if marks:
        return max(marks)
    try:
        return datetime.fromtimestamp(os.path.getmtime(path))
    except OSError:
        return None


# Сколько раз подряд поднимать осиротевший цикл. Потолок тот же по смыслу, что
# у подъёма строк: цикл, который не заводится три раза, ждёт человека.
GOAL_TRIES = 3


def autonomous(root):
    """Стоит ли в проекте флаг автономного выката. Оболочка цикла его и так
    спрашивает предполётом, но сторожок обязан спросить раньше: иначе он
    тратит попытку подъёма и рапортует успех там, где цикл не стартует."""
    try:
        with open(os.path.join(root, ".devkit", "deploy.local"), encoding="utf-8") as fh:
            lines = fh.read().splitlines()
    except OSError:
        return False
    return any(re.match(r"^\s*autonomous\s*=\s*true", ln) for ln in lines)


def raise_goal(goal, root, entry, path, now, call=None, shout_call=None):
    """Подъём цикла, потерявшего носителя. Возврат это (поднялся ли, слова).

    Продолжение цикла сторожок на себя не брал, и доводы тому стоят в
    tools/devkitctl/README.md. Все они про осознанный стоп: оболочка потратила
    свои три попытки, живой чат оболочкой не продолжается, чужую сессию за
    деньги квоты без спроса не запускают. Осиротевший цикл под эти доводы не
    подходит. Попыток он не тратил, чата у него больше нет, а команда на
    подъём та же самая, которую сторожок и так кладёт человеку в зов.
    """
    try:
        tries = int(entry.get("raised", "0")) + 1
    except ValueError:
        tries = 1
    if tries > GOAL_TRIES:
        return False, ("цикл поднимали %d раза подряд, носитель не удержался: "
                       "дальше ждёт человека" % GOAL_TRIES)
    if not autonomous(root):
        return False, ("в .devkit/deploy.local нет autonomous = true: "
                       "цикл тут не поднимают, зову человека")
    call = subprocess.Popen if call is None else call
    argv = resume_command(goal, root).split()
    entry["raised"] = str(tries)
    entry["stopped"] = now.strftime(STAMP)
    write_entry(path, entry)
    # Ход запускателя тут не ждут. Цикл цели живёт часами, и ожидание его конца
    # встало бы поперёк всего тика: сторожок не дошёл бы ни до разлива, ни до
    # соседних корней.
    try:
        call(argv, cwd=root, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
             start_new_session=True)
    except OSError as e:
        return False, "оболочка не запустилась, %s" % e
    return True, "цикл поднят оболочкой, попытка %d из %d" % (tries, GOAL_TRIES)


def look(path, now, idle, call=None, home=None):
    """Что сторожок сделал с одной записью реестра: (позвали ли, строка отчёта).

    Тут же чинится сам реестр: цель, ушедшая с доски, в Check или в Done, надзора
    больше не просит, и её запись снимается. Цель, припаркованная машинным
    разрядом, запись сохраняет: она ждёт события, её поднимает обход ждущих, и
    звать по ней человека не за чем."""
    entry = read_entry(path)
    goal, root = entry.get("goal"), entry.get("root")
    if not goal or not root or not os.path.isdir(root):
        drop(path)
        return False, "запись %s снята: %s" % (
            path.name, "корня %s нет" % root if root else "в ней нет цели или корня")
    if board_present(root):
        section, row = board_row(root, goal)
        if section == BLOCKED and parked_by_machine(row):
            return False, ("цель %s в %s: припаркована машинной причиной, надзор остаётся, "
                           "поднимет обход ждущих" % (goal, root))
        if section != IN_PROGRESS:
            drop(path)
            where = "она стоит в разделе «%s»" % section if section else "её нет на доске"
            return False, "цель %s в %s: %s, запись снята" % (goal, root, where)
    moved = moved_at(entry, root, path)
    if moved is None:
        return False, "цель %s в %s: движения не измерить, записи нет времени" % (goal, root)
    gap = (now - moved).total_seconds()
    if gap < idle:
        if entry.pop("stopped", None) or entry.pop("shouts", None) or entry.pop("raised", None):
            entry.pop("shouts", None)
            entry.pop("raised", None)
            write_entry(path, entry)
        return False, "цель %s в %s: движение %s назад, тихо" % (goal, root, say.human_age(gap))
    # Зов повторяется, пока цикл стоит: молчание после первого баннера и дало
    # простой DK-727 длиной в ночь. Между повторами тот же порог, а не тик, иначе
    # человек выключит сторожок вместе с шумом.
    since = stamp_of(entry.get("stopped"))
    if since is not None:
        quiet = (now - since).total_seconds()
        if quiet < idle:
            return False, "цель %s в %s: простой %s, звали в %s, повтор через %s" % (
                goal, root, say.human_age(gap), entry["stopped"], say.human_age(idle - quiet))
    alive, why = carrier_state(entry, now, home)
    if not alive:
        ok, words = raise_goal(goal, root, entry, path, now, call)
        if ok:
            return True, "цель %s в %s: простой %s, %s; %s" % (
                goal, root, say.human_age(gap), why, words)
        # Подъём не пошёл, и дальше цикл сам не двинется. Молчать тут нельзя:
        # осиротевшая цель осталась бы без присмотра вовсе.
        why = "%s, %s" % (why, words)
    try:
        times = int(entry.get("shouts", "0")) + 1
    except ValueError:
        times = 1
    title = "цель %s: цикл стоит %s" % (goal, say.human_age(gap))
    again = ", зову %d-й раз" % times if times > 1 else ""
    body = "движения в %s нет с %s при пороге %s%s; %s; продолжить цикл: %s" % (
        os.path.basename(root.rstrip("/")), moved.strftime(STAMP), say.human_age(idle),
        again, why, resume_command(goal, root))
    said = shout(title, body, root, call, goal)
    entry["stopped"] = now.strftime(STAMP)
    entry["shouts"] = str(times)
    write_entry(path, entry)
    return True, "цель %s в %s: простой %s при пороге %s, %s, зову%s; %s" % (
        goal, root, say.human_age(gap), say.human_age(idle), why, again, said)


def drop(path):
    try:
        os.remove(path)
    except OSError:
        pass


def run_roots(home=None):
    """Корни задач из записей этапов. Реестр целей заводит только гейт бюджета
    внутри цикла цели, а `taskctl ask` зовут и по задаче, взятой напрямую: без
    второго источника страховка молчала бы ровно там, где вопрос задан вне
    цикла. Каждый вердикт pick и каждый вопрос заводят запись этапа, и поле
    «root» в ней это уже основной чекаут.

    Корень без доски пропускается: она читается напрямую, и её отсутствие
    значит, что запись пережила сам проект."""
    home = default_home() if home is None else home
    d = home_path(home, RUNS_DIR)
    if not d.is_dir():
        return []
    roots = []
    for path in sorted(d.glob("*.run")):
        root = read_entry(path).get("root", "")
        if root and root not in roots and os.path.isdir(root) and board_present(root):
            roots.append(root)
    return roots


def entries(home=None):
    home = default_home() if home is None else home
    d = home_path(home, GOALS_DIR)
    return sorted(d.glob("*.watch")) if d.is_dir() else []


def log_line(text, home=None):
    """Строка в журнал сторожка. Он же ответ на вопрос «а сторожок вообще
    работает»: по свежести последней строки это видит доктор."""
    home = default_home() if home is None else home
    path = home_path(home, LOG)
    line = "%s %s\n" % (datetime.now().strftime(STAMP), text)
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        if path.exists() and path.stat().st_size > LOG_LIMIT:
            tail = path.read_text(encoding="utf-8", errors="replace").splitlines(True)
            path.write_text("".join(tail[-LOG_KEEP:]), encoding="utf-8")
        with open(path, "a", encoding="utf-8") as f:
            f.write(line)
    except OSError:
        pass


def heartbeat(home=None):
    """Момент последнего прогона сторожка по его журналу, None если журнала нет."""
    home = default_home() if home is None else home
    try:
        lines = home_path(home, LOG).read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        return None
    for ln in reversed(lines):
        st = stamp_of(ln.split(" ")[0])
        if st is not None:
            return st
    return None


def signal_app_task_tick(home):
    """Передаёт тик дашборду для сверки его рабочих чатов Codex."""
    path = home_path(home, "~/.devkit/app-task-tick")
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(prefix=".app-task-tick-", dir=path.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as stream:
            stream.write(Path(temporary).name + "\n")
        os.replace(temporary, path)
    finally:
        Path(temporary).unlink(missing_ok=True)


def run(now=None, idle=None, home=None, out=None, call=None, taskctl=None, shipctl=None,
        agentctl=None, dashboard=None, tmux=None, probe=None, devkitctl=None):
    """Обход реестра. Возврат 0 всё движется, 1 нашёлся вставший цикл."""
    now = datetime.now() if now is None else now
    home = default_home() if home is None else home
    idle = conf_idle(home) if idle is None else idle
    out = sys.stdout if out is None else out
    limit = conf_timeout(home)
    timed = lambda root: Timed(call, limit)
    # Съём квоты идёт до обхода реестра и не зависит от него: снимок лежит на
    # уровне машины, и свежеть он обязан и там, где целей под надзором нет.
    qreport, qnote = quota_snap(timed(here()), agentctl)
    out.write(qreport + "\n")
    if qnote:
        log_line(qnote, home)
    # Сторож носителя дашборда (DK-903): launchd после замены бинаря выкатом
    # умеет застрять в spawn failed, и сам агент не поднимается. Тик спрашивает
    # /healthz и перевзводит агента, пока дашборд молчит. Подставной дом пропускает
    # проверку сам (launchd.own_home), службы машины из тестов не трогаются.
    for dline in dashboard_mod.watchdog(home):
        out.write(dline + "\n")
        log_line(dline, home)
    try:
        signal_app_task_tick(home)
    except OSError as error:
        line = "дашборду не передан тик восстановления чатов Codex: %s" % error
        out.write(line + "\n")
        log_line(line, home)
    try:
        agent_watch = hook_module("agent-watch")
        if agent_watch is not None:
            agent_watch.recover_tick(home, now.timestamp())
    except OSError as error:
        log_line("не повторена запись возврата фоновой работы: %s" % error, home)
    import budgetwake
    import lift
    import taskstate
    task_roots = run_roots(home)
    budget_roots = set(task_roots)
    budget_roots.update(read_entry(path).get("root") for path in entries(home))
    budget_left = lift.MACHINE_LIMIT
    for root in sorted(r for r in budget_roots if r and os.path.isdir(r)):
        lines, attempted = budgetwake.wake(
            root, now, call=timed(root), taskctl=taskctl,
            agentctl=agentctl, home=home, left=budget_left)
        budget_left -= attempted
        for line in lines:
            out.write(line + "\n")
            log_line(line, home)
    lift_left = [budget_left]
    # Подъём упавшего хода идёт там же, до обхода реестра: падение случается и в
    # разговоре, за которым нет ни цели, ни строки доски, а журнал уведомителя и
    # реестр чатов лежат на уровне машины (DK-510).
    for rline in resume_failed(now, timed(here()), home, tmux, probe, taskctl):
        out.write(rline + "\n")
        log_line(rline, home)
    found, watched = 0, 0
    swept = set()
    for path in entries(home):
        watched += 1
        root = read_entry(path).get("root")
        called, line = look(path, now, idle, call, home=home)
        found += 1 if called else 0
        out.write(line + "\n")
        if called:
            log_line(line, home)
        # Пробуждение идёт по корню, а не по записи: целей на одной доске
        # бывает несколько, и разговор припаркованной задачи один на всех.
        if root and root not in swept and os.path.isdir(root):
            swept.add(root)
            for wline in (wake(root, now, timed(root), taskctl=taskctl)
                          + waiters(root, timed(root), taskctl)):
                out.write(wline + "\n")
                log_line(wline, home)
            for pline in park_stale(root, now, timed(root), taskctl, home=home):
                out.write(pline + "\n")
                log_line(pline, home)
            for aline in return_abandoned(root, timed(root), taskctl):
                out.write(aline + "\n")
                log_line(aline, home)
            for lline in lift_rows(root, timed(root), taskctl, home=home, remaining=lift_left):
                out.write(lline + "\n")
                log_line(lline, home)
            for dline in duty_rows(root, timed(root), taskctl, home=home):
                out.write(dline + "\n")
                log_line(dline, home)
            for cline in close_agent(root, timed(root), taskctl, home=home):
                out.write(cline + "\n")
                log_line(cline, home)
            for rline in review_poll(root, now, timed(root), taskctl, dashboard):
                out.write(rline + "\n")
                log_line(rline, home)
    # Разговор задачи живёт и вне цикла цели, поэтому корни задач обходятся
    # тем же порядком: пробуждение ответом и страховка брошенного ожидания не
    # спрашивают, ведут ли задачу целью.
    for root in task_roots:
        if root in swept:
            continue
        swept.add(root)
        for line in (wake(root, now, timed(root), taskctl=taskctl)
                     + waiters(root, timed(root), taskctl)
                     + park_stale(root, now, timed(root), taskctl, home=home)
                     + return_abandoned(root, timed(root), taskctl)
                     + lift_rows(root, timed(root), taskctl, home=home, remaining=lift_left)
                     + duty_rows(root, timed(root), taskctl, home=home)
                     + close_agent(root, timed(root), taskctl, home=home)
                     + review_poll(root, now, timed(root), taskctl, dashboard)):
            out.write(line + "\n")
            log_line(line, home)
    # Для исхода рабочего чата достаточно состояния запуска. Запись этапа
    # могла ещё не появиться либо уже уехать с доски.
    terminal_roots = taskstate.terminal_app_roots(home) - {os.path.realpath(root) for root in swept}
    for root in sorted(terminal_roots):
        if not board_present(root):
            continue
        for line in (lift.app_terminal_root(root, timed(root), taskctl, home)
                     + duty_rows(root, timed(root), taskctl, home, app_only=True)):
            out.write(line + "\n")
            log_line(line, home)
    # Разлив идёт тем же множеством корней отдельным проходом: событие
    # «очередь освободилась» некому доставить после перезагрузки или падения
    # сессий, и без сторожка поезд стоял бы до ручного ship (LLD DK-306,
    # решение 4). Корень без доски пропускается: разливать там нечего, и
    # строка об отказе только плодила бы шум.
    for root in sorted(swept):
        # Продление кеша идёт по корню до взгляда на доску: кеш простаивающего
        # потока живёт в доме журналов его харнеса, а не в строке задачи, и
        # корню без доски продление нужно ровно так же (DK-1312).
        line, notable = cache_keep(root, timed(root), devkitctl)
        out.write(line + "\n")
        if notable:
            log_line(line, home)
        if not board_present(root):
            continue
        line, notable = merge_queue(root, timed(root), shipctl, home=home, taskctl=taskctl)
        out.write(line + "\n")
        if notable:
            log_line(line, home)
        line, notable = drain(root, timed(root), shipctl, home=home, taskctl=taskctl)
        out.write(line + "\n")
        if notable:
            log_line(line, home)
        # Подъём прогона идёт следом за разливом: строки, которые разлив только
        # что увёл в Check, свой прогон уже получили от самого ship, и тик
        # доберёт остальные.
        line, journal = check_run(root, timed(root), shipctl, home=home)
        out.write(line + "\n")
        for entry in journal:
            log_line(entry, home)
        # Контроль срока идет тем же проходом: повод у него не выкат, а окно
        # у срока строки работы, и очереди слияний он не касается.
        line, journal = control_run(root, now, timed(root), shipctl, home=home)
        out.write(line + "\n")
        for entry in journal:
            log_line(entry, home)
    log_line("целей под надзором %d, вставших %d" % (watched, found), home)
    if not watched:
        out.write("целей под надзором нет: реестр %s пуст\n" % home_path(home, GOALS_DIR))
    return 1 if found else 0


# -- носитель расписания -----------------------------------------------------

def plist_text(python, script, log, path, workdir):
    """Тело launchd-агента. Интервал тут короче порога простоя намеренно: порог
    решает, когда звать, а агент только просыпается достаточно часто, чтобы
    любой порог сработал вовремя.

    PATH задан явно тем же сборщиком, что у агента дашборда (dashboard.agent_path):
    без него дети тика (taskctl, shipctl, dashboard, agentctl) получают голый
    системный PATH launchd, не находят себя и молчат, пока в журнал сторожка не
    заглянут руками (DK-664). Рабочий каталог назван тем же служебным пустым
    каталогом подъёма клиента (dashboard.service_dir): без строки
    WorkingDirectory тик наследует корень файловой системы, и дерево его
    запусков обходило бы весь диск с диалогами доступа macOS на имя демона
    (DK-1373)."""
    return "\n".join([
        '<?xml version="1.0" encoding="UTF-8"?>',
        '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" '
        '"http://www.apple.com/DTDs/PropertyList-1.0.dtd">',
        '<plist version="1.0">',
        '<dict>',
        '  <key>Label</key><string>%s</string>' % LABEL,
        '  <key>ProgramArguments</key>',
        '  <array>',
        '    <string>%s</string>' % python,
        '    <string>%s</string>' % script,
        '    <string>watch</string>',
        '  </array>',
        '  <key>EnvironmentVariables</key>',
        '  <dict>',
        '    <key>PATH</key><string>%s</string>' % path,
        '  </dict>',
        '  <key>WorkingDirectory</key><string>%s</string>' % workdir,
        '  <key>StartInterval</key><integer>%d</integer>' % EVERY,
        '  <key>RunAtLoad</key><true/>',
        '  <key>StandardOutPath</key><string>%s</string>' % log,
        '  <key>StandardErrorPath</key><string>%s</string>' % log,
        '</dict>',
        '</plist>',
        '',
    ])


def script_of(text):
    """Путь сторожка, прописанный в готовом plist: по нему видно, на какой
    чекаут смотрит агент."""
    for ln in text.splitlines():
        ln = ln.strip()
        if ln.startswith("<string>") and ln.endswith("devkitctl.py</string>"):
            return ln[len("<string>"):-len("</string>")]
    return ""


def loaded(call=None):
    return launchd.loaded(LABEL, call)


def reload_agent(plist, call=None):
    """Перевзвести агента: снять прежнего и поднять заново."""
    return launchd.reload_agent(LABEL, plist, call)


def check(fix=False, main=None, from_main=True, home=None, platform=None, call=None,
          which=None, machine=None):
    """Носитель сторожка в машинном контуре доктора: агент стоит, смотрит на
    основной чекаут и отрабатывает по расписанию.

    Под подставным домом launchd не трогается вовсе (DK-588). Метка агента одна
    на машину, и доводка из временного дома сценария уводила живого сторожка на
    чужой чекаут, а журнал тика в скретчпад. Дом машины берётся из учётной
    записи, ключ `machine` тут для тестов.

    PATH агента собирается по бинарю dashboard из PATH, тем же сборщиком и по
    тому же якорю, что у соседней проверки: якорь taskctl тесты подделывают
    своим стендом (DoctorDepsTest и родня кладут в PATH проекта свой taskctl
    поверх обычного), и агент разъезжался бы с ним от вызова к вызову. Без
    бинаря в PATH класть PATH агента неоткуда, и это отдельная находка."""
    home = default_home() if home is None else home
    platform = sys.platform if platform is None else platform
    which = shutil.which if which is None else which
    main = DEVKIT if main is None else Path(main)
    script = main / "tools" / "devkitctl" / "devkitctl.py"
    watched = entries(home)
    if platform != "darwin":
        if watched:
            return ["носителя сторожка цикла цели на платформе %s пока нет, а целей под "
                    "надзором %d: звать python3 %s watch по своему расписанию (cron, systemd)"
                    % (platform, len(watched), script)], []
        return [], []
    import dashboard
    binary = which("dashboard")
    if not binary:
        return ["бинаря dashboard нет в PATH: PATH для сторожка не собрать; поставить бинари "
                "(devkitctl update или build) и повторить doctor --fix"], []
    plist = home_path(home, PLIST)
    log = home_path(home, LOG)
    workdir = dashboard.service_dir(home)
    want = plist_text(sys.executable, script, log, dashboard.agent_path(binary), workdir)
    have = plist.read_text(encoding="utf-8", errors="replace") if plist.exists() else ""
    if have != want:
        why = ("сторожок цикла цели не подключён" if not have else
               "launchd-агент сторожка показывает на %s" % (script_of(have) or "невесть что"))
        if not fix:
            return ["%s: вставший цикл цели останется незамеченным, поднять: devkitctl doctor --fix"
                    % why], []
        if not from_main:
            return ["%s, а devkit тут выложен worktree ветки задачи: чинить из основного чекаута %s"
                    % (why, main)], []
        plist.parent.mkdir(parents=True, exist_ok=True)
        # Каталог агента обязан существовать к моменту взвода: launchd не
        # поднимает процесс с несуществующим WorkingDirectory.
        workdir.mkdir(parents=True, exist_ok=True)
        plist.write_text(want, encoding="utf-8")
        if not launchd.own_home(home, machine):
            return [], [launchd.foreign_line("сторожок цикла цели", home, plist, machine)]
        err = reload_agent(plist, call)
        if err:
            return ["launchd не взял агента сторожка %s: %s" % (plist, err)], []
        return [], ["сторожок цикла цели подключён launchd-агентом %s (раз в %s)"
                    % (LABEL, say.human_age(EVERY))]
    # Дальше речь про службы машины, и под подставным домом судить о них не о
    # чем: поднят там агент пользователя, а не тот, что описан этим plist.
    if not launchd.own_home(home, machine):
        return [], []
    thief = launchd.hijacked(LABEL, plist, call)
    if thief:
        why = ("launchd-агент сторожка %s взведён чужим plist %s: тик идёт по чужому "
               "чекауту, а журнал уходит туда же" % (LABEL, thief))
        if not fix:
            return ["%s; вернуть своего: devkitctl doctor --fix" % why], []
        err = reload_agent(plist, call)
        if err:
            return ["launchd не взял агента сторожка %s: %s" % (plist, err)], []
        return [], ["сторожок цикла цели отобран у перехватчика %s и поднят из %s"
                    % (thief, plist)]
    if not loaded(call):
        if not fix:
            return ["launchd-агент сторожка %s положен, но не поднят: вставший цикл цели "
                    "останется незамеченным, поднять: devkitctl doctor --fix" % LABEL], []
        err = reload_agent(plist, call)
        if err:
            return ["launchd не взял агента сторожка %s: %s" % (plist, err)], []
        return [], ["сторожок цикла цели поднят launchd-агентом %s" % LABEL]
    last = heartbeat(home)
    if last is None:
        return ["сторожок цикла цели ни разу не отработал: журнала %s нет; проверить руками: "
                "python3 %s watch" % (log, script)], []
    age = (datetime.now() - last).total_seconds()
    if age > HEARTBEAT_MISS * EVERY:
        return ["сторожок цикла цели не отрабатывал %s при расписании раз в %s: агент %s поднят, "
                "но не будится; проверить руками: python3 %s watch"
                % (say.human_age(age), say.human_age(EVERY), LABEL, script)], []
    return [], []


def main(argv):
    idle = None
    i = 0
    while i < len(argv):
        if argv[i] == "--idle":
            if i + 1 >= len(argv):
                sys.stderr.write("флагу --idle нужно значение в минутах\n")
                return 2
            try:
                idle = int(argv[i + 1]) * 60
            except ValueError:
                sys.stderr.write("порог --idle задаётся целым числом минут\n")
                return 2
            i += 2
            continue
        if argv[i] in ("-h", "--help"):
            sys.stdout.write(__doc__)
            return 0
        sys.stderr.write("неизвестный флаг %s\n" % argv[i])
        return 2
    return run(idle=idle)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
