package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/clientdir"
	"github.com/dronrider/devkit/internal/peers"
)

// msgID это идентификатор кадра в форме uuid4. Пакета ради одной строки тут не
// заводится: получателю важна только неповторимость.
func msgID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// Канал самого Claude Code: живые сессии машины держат реестр
// <каталог реестра>/<pid>.json (peers.Dirs: каталог подписки, соседние
// подписки, старый ~/.claude/sessions) и слушают UDS /tmp/cc-socks/<pid>.sock.
// Реплика, написанная в этот сокет, будит простаивающую сессию за секунды,
// включая окно vscode, которому дашборд до сих пор не мог сказать ничего
// вовсе.
//
// Кадр разобран живой пробой (фальшивый пир слушал сокет, настоящая сессия ему
// написала): это JSON-строка с переводом строки на конце, по одной на сообщение.
// Отправителя получатель проверяет сам, по учётным данным сокета, и никакого
// токена в кадре нет: peerToken нужен не для отправки, лежит он файлом
// <pid>.<hex>.key в том же каталоге реестра. Класс разрешений отправителя
// едет прямо в тексте атрибутом from-mode, и на нём стоит единственный
// барьер: разойдись он с классом получателя, тот придержит сообщение до
// ответа человека.

// peer это живая сессия машины из реестра клиента. Разбор реестра, живость
// процесса и рубеж молчания живут в общем пакете internal/peers (DK-910): те же
// слова о живости печатает taskctl под строкой доски, и считать их дважды
// значило бы разводить экран со списком.
type peer = peers.Peer

// peerDirs это каталоги реестра клиента.
func peerDirs(home string) []string { return peers.Dirs(home) }

// sockDir это каталог сокетов сессий, его знает клиент.
const sockDir = peers.SockDir

// peers читает реестр живых сессий, ключ это ID сессии. Мёртвые записи
// отсеиваются тут же: до сокета такой сессии дело всё равно не дойдёт, а в
// списке диалогов она горела бы живой работой.
func (s *server) peers() map[string]peer { return s.peersOf(true) }

// peerGone это запись сессии, чей процесс не пережил хода: живой её нет, а
// последнее, что клиент успел записать, было «busy». По ней панель отличает
// пропажу посреди хода от разговора, законченного по-человечески (DK-893).
// Времени смерти в реестре нет вовсе: клиент трогает запись на смене
// состояния, а падение состояния не меняет, поэтому свежесть меряется тем же
// рубежом простоя, что и работа. Старая запись это просто остановленный
// разговор, и слов про пропажу он не просит.
func (s *server) peerGone(sid string, now time.Time) (peer, bool) {
	p, ok := s.peersOf(false)[sid]
	if !ok || p.Alive() || p.Status != "busy" {
		return peer{}, false
	}
	if age, ok := p.TurnAge(now); !ok || age > workIdleAfter {
		return peer{}, false
	}
	return p, true
}

// peersOf читает реестр целиком, живые записи или все. Мёртвые нужны одному
// месту, состоянию чата: остальным они врали бы живой работой.
func (s *server) peersOf(onlyAlive bool) map[string]peer { return peers.Load(s.cfg.Home, onlyAlive) }

// peerFrame собирает кадр канала. Подпись from-name это слово humanPeer, по
// нему сессия отличает реплику человека от соседней сессии (скилл chat,
// правило 2). Класс разрешений называется prompting
// нарочно: это тот же класс, в котором работает окно человека, и на нём
// сообщение доходит без придержания. Соврать тут нечем, дашборд не сессия
// клиента вовсе, и любой другой класс он назвал бы с тем же основанием.
func peerFrame(text, from string) ([]byte, error) {
	body := fmt.Sprintf(
		"<cross-session-message from=%q from-name=%q from-mode=%q>\n%s\n</cross-session-message>",
		from, humanPeer, "prompting", text)
	frame := map[string]any{
		"msgV":    1,
		"msg_id":  msgID(),
		"type":    "user",
		"message": map[string]string{"role": "user", "content": body},
		// next кладёт реплику в ближайшую очередь ввода: сессия берёт её
		// следующим ходом, а не после всей своей работы.
		"priority": "next",
		"from":     from,
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// peerSendTimeout держит попытку короткой: сокет мёртвой сессии подвисает на
// подключении, и реплика не должна ждать его дольше, чем человек смотрит на
// кнопку.
const peerSendTimeout = 3 * time.Second

// Барьер класса разрешений на входе у получателя снимает настройка харнеса
// crossSessionInbound: accept. Без неё реплика, написанная в сокет, ложится у
// получателя в придержанные до ответа человека в его окне, а отправителю
// доставка выглядит удачной: сокет кадр взял и соединение закрыл. Раскладывает
// ключ devkitctl doctor --fix (DK-630), а дашборд говорит про его отсутствие
// там, где человек жмёт отправку.
const (
	inboundKey    = "crossSessionInbound"
	inboundAccept = "accept"
)

// peerInboundHeld это причина для плашки, когда приём межсессионных реплик на
// машине не разрешён. Пустая строка значит, что барьера нет либо судить не по
// чему: нечитаемые и битые настройки это разговор доктора, а не плашки над
// репликой.
func peerInboundHeld(home string) string {
	data, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Inbound string `json:"crossSessionInbound"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ""
	}
	if cfg.Inbound == inboundAccept {
		return ""
	}
	return fmt.Sprintf("приём межсессионных реплик на машине не разрешён (%s не «%s» в "+
		"настройках харнеса): сессия придержит реплику до ответа человека в своём окне; "+
		"разложить: devkitctl doctor --fix", inboundKey, inboundAccept)
}

// errPeerNoAck это отказ подтверждения: байты ушли в ядро, а клиент так и не
// дочитал соединение до конца. У живого клиента событийный цикл принимает
// соединение, дочитывает кадр до полузакрытия и закрывает его сам, за
// миллисекунды (живая проба по всем сессиям машины). Молчание за целый таймаут
// значит, что цикл мёртв: connect и write проходят силами ядра (очередь
// прослушивания и буфер сокета), и до этой сверки такая доставка выглядела
// успехом (клин клиента 69975: три «реплика ушла в сокет» подряд без единого
// хода).
var errPeerNoAck = fmt.Errorf("клиент не подтвердил доставку")

// peerAwaitClose ждёт подтверждения от клиента: полузакрытие говорит ему, что
// кадр дочитан, а закрытие соединения с его стороны (EOF у нас) и есть ответ
// живого событийного цикла. Пришедшие байты вычитываются: сам ответ не нужен,
// нужен факт, что его было кому написать.
func peerAwaitClose(conn net.Conn, wait time.Duration) error {
	if u, ok := conn.(*net.UnixConn); ok {
		if err := u.CloseWrite(); err != nil {
			return fmt.Errorf("полузакрытие не прошло: %v", err)
		}
	}
	if err := conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return err
	}
	buf := make([]byte, 4096)
	for {
		_, err := conn.Read(buf)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: тишина в сокете за %v (%v)", errPeerNoAck, wait, err)
		}
	}
}

// peerSay пишет реплику в сокет живой сессии и ждёт подтверждения. Записанные
// байты успехом не считаются: их принимает ядро и у клиента с мёртвым
// событийным циклом, и реплика тогда не доходит никуда. Подтверждение это
// закрытие соединения клиентом после полузакрытия с нашей стороны; без него
// peerSay отвечает errPeerNoAck, и реплика остаётся недоставленной.
func peerSay(sock, text string) error {
	conn, err := net.DialTimeout("unix", sock, peerSendTimeout)
	if err != nil {
		return fmt.Errorf("сокет %s не отозвался: %v", sock, err)
	}
	defer conn.Close()
	from := peerSelfAddr()
	frame, err := peerFrame(text, from)
	if err != nil {
		return err
	}
	if err := conn.SetWriteDeadline(time.Now().Add(peerSendTimeout)); err != nil {
		return err
	}
	if _, err := conn.Write(frame); err != nil {
		return fmt.Errorf("кадр не записался в %s: %v", sock, err)
	}
	return peerAwaitClose(conn, peerSendTimeout)
}

// peerProbe это пустая проба живости событийного цикла: соединение без единого
// байта с немедленным полузакрытием. Живой клиент отвечает закрытием за
// миллисекунды, кадра он при этом не получает, и в разговор ничего не едет.
// Этим зондом детектор отличает живую сессию от клина с живым pty.
func peerProbe(sock string, wait time.Duration) error {
	conn, err := net.DialTimeout("unix", sock, wait)
	if err != nil {
		return fmt.Errorf("сокет %s не отозвался: %v", sock, err)
	}
	defer conn.Close()
	return peerAwaitClose(conn, wait)
}

// peerTmux это имя tmux-сессии, которое живой клиент называет о себе сам:
// реестр клиента пишет его вместе с окном и панелью ("chat-DK-161-1:@997.%997"),
// а нужна тут только сессия. Пусто значит, что клиент идёт не в tmux.
func peerTmux(p peer) string {
	if p.Tmux == "" {
		return ""
	}
	return strings.SplitN(p.Tmux, ":", 2)[0]
}

// tmuxHeld называет живой разговор, который сейчас идёт в окне name. Слово тут
// за самими клиентами, а не за реестром чатов: запись реестра кладёт хук
// старта из унаследованной переменной, и промахнуться она может (DK-673), а
// клиент называет своё окно о себе и только пока жив.
//
// Пустой ответ значит, что живого хозяина у имени нет: окно ведёт клиент
// старой версии, кончившийся разговор или не наш процесс вовсе.
func tmuxHeld(live map[string]peer, name string) string {
	if name == "" {
		return ""
	}
	for sid, p := range live {
		if peerTmux(p) == name {
			return sid
		}
	}
	return ""
}

// peerWord называет сессию словами для экрана: окно vscode отличается от
// tmux-сессии и от простого окна терминала, и человеку это видно.
func peerWord(p peer) string {
	switch p.Entrypoint {
	case "claude-vscode":
		return "окно vscode"
	case "cli":
		if n := peerTmux(p); n != "" {
			return "tmux " + n
		}
		return "окно терминала"
	}
	if p.Entrypoint != "" {
		return p.Entrypoint
	}
	return "живая сессия"
}

// peerListen поднимает свой конец канала: сессия, получившая реплику, отвечает
// на адрес отправителя, и без слушателя её ответ падает с ENOENT, а ход
// уходит впустую на пересылку. Ответ дашборду не нужен вовсе (он и так придёт
// в ленту транскриптом), поэтому соединение просто вычитывается досуха.
// peerSelfPath это путь своего конца канала, а peerSelfAddr тот же путь
// адресом канала, каким его видит агент. Считается он из номера процесса, и
// точка тут одна на всех: слушателя канала, подпись отправителя и разбор
// транскрипта, где по этому адресу узнаётся отправка человеку в панель.
func peerSelfPath() string {
	return filepath.Join(sockDir, fmt.Sprintf("%d.sock", os.Getpid()))
}

func peerSelfAddr() string { return "uds:" + peerSelfPath() }

// Сокет живёт, пока живёт процесс, и снимается на выходе.
func peerListen(logf func(string, ...any)) func() {
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		logf("свой сокет канала не поднялся: каталог %s не создался: %v", sockDir, err)
		return func() {}
	}
	path := peerSelfPath()
	// Остаток от процесса с тем же номером мешает слушать: bind по занятому
	// пути отказывает, а номера в системе переиспользуются.
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		logf("свой сокет канала %s не поднялся: %v", path, err)
		return func() {}
	}
	os.Chmod(path, 0o600)
	logf("свой конец канала сессий слушает %s", path)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetReadDeadline(time.Now().Add(peerSendTimeout))
				buf := make([]byte, 4096)
				for {
					if _, err := conn.Read(buf); err != nil {
						return
					}
				}
			}()
		}
	}()
	return func() {
		ln.Close()
		os.Remove(path)
	}
}

// Настоящий дом пользователя, а не дом процесса. Демон дашборда живёт под
// launchd с подложным HOME (свой каталог конфигурации), и всякий claude,
// поднятый оттуда, считает домом его: хуки харнеса раскрывают в нём тильду и
// не находят себя, а состояние логина ищется там же, и клиент отвечает
// «Not logged in». Дом берётся от uid через getpwuid, поэтому подложный HOME на
// него не влияет вовсе. Стенду эту цепочку не повернуть, и свой дом он называет
// переменной DEVKIT_DASH_HOME: без неё читается машина как есть. Ключ отдельный
// от DEVKIT_HOME: та называет дерево devkit, от которого берутся профили
// (runs.go), и стенду нужны обе переменные разом.
func realHome() string {
	if h := strings.TrimSpace(os.Getenv("DEVKIT_DASH_HOME")); h != "" {
		return h
	}
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return u.HomeDir
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return ""
}

// clientHomeFn это шов дома, под которым заводится служебный каталог подъёма
// клиента (`internal/clientdir`). Настоящий дом берётся от uid через getpwuid,
// и подменить его на время прогона нечем: HOME на него не влияет. Без шва
// каждый прогон стенда заводил бы настоящий `~/.devkit/client` на машине
// разработчика (замечание ревью DK-1163). Довод это дом из конфига, он идёт в
// дело там, где настоящего не нашлось. Шов держит одно только место каталога:
// дом окружения подпроцесса зовущий берёт сам, и подменять его тут нечего.
var clientHomeFn = func(fallback string) string { return realHomeOr(fallback) }

// serviceDir это служебный каталог подъёма клиента под настоящим домом.
func serviceDir(fallback string) (string, error) {
	return clientdir.Service(clientHomeFn(fallback))
}

// silentEnv это маркер служебного вызова клиента: хуки devkit по нему молчат.
// Без него каждая суммаризация заголовка писала в ленту уведомлений «ход
// закончен» и строку в реестр чатов, потому что claude -p это полноценная
// сессия харнеса со всеми хуками (баг девятого круга POC). Флаг --bare клиента
// тут не годится: он и правда пропускает хуки, но заодно теряет логин, и вызов
// отвечает «Not logged in».
const silentEnv = "DEVKIT_SILENT=1"

// homeEnv собирает окружение подпроцесса с настоящим домом: остальное
// наследуется как было. silent помечает вызов служебным.
func homeEnv(silent bool) []string {
	return homeEnvAt(realHome(), silent)
}

// homeEnvAt это то же окружение с названным домом. Дом приходит доводом там,
// где его выбирает зовущий, а не машина: настройки харнеса ищутся под домом
// пользователя, а стенду нужен свой.
func homeEnvAt(home string, silent bool) []string {
	out := []string{}
	for _, kv := range os.Environ() {
		// Свои ключи переставляются заново, чтобы унаследованные не спорили с
		// поставленными тут.
		if strings.HasPrefix(kv, "HOME=") || strings.HasPrefix(kv, "DEVKIT_SILENT=") ||
			strings.HasPrefix(kv, "DEVKIT_NO_FOCUS=") {
			continue
		}
		out = append(out, kv)
	}
	if home != "" {
		out = append(out, "HOME="+home)
	}
	if silent {
		out = append(out, silentEnv)
	}
	// Опрос фокуса гасится всякому подпроцессу дашборда: он ходит в System
	// Events, а разрешение на это macOS просит у дашборда и заново после каждой
	// пересборки (находка одиннадцатого круга POC).
	return append(out, noFocusEnv)
}

// procHomeEnv собирает окружение подпроцесса под домом дашборда: утилиты доски
// читают реестр и журнал из ~/.devkit того же дома, что и сам дашборд (DK-910).
// Пустой дом оставляет окружение процесса как есть.
func procHomeEnv(home string) []string {
	if home == "" {
		return nil
	}
	return homeEnvAt(home, false)
}

// runProcHome это runProc с настоящим домом пользователя. Им зовётся всё, что
// поднимает клиента харнеса: под чужим домом он не найдёт ни своих хуков, ни
// своего логина. Каталог служебный: подпроцесс сам поднимает клиента, и
// каталог этот достаётся клиенту рабочим.
func runProcHome(name string, args ...string) ([]byte, error) {
	dir, err := serviceDir("")
	if err != nil {
		return nil, err
	}
	return runProcQuietAt(realHome(), dir, false, name, args...)
}

// runProcQuiet это тот же запуск, помеченный служебным: хуки devkit на нём
// молчат, и лента уведомлений не наполняется ходами, которых человек не делал.
// dir задаёт рабочую директорию: клиент кладёт транскрипт в каталог по ней, и
// служебный вызов из каталога проекта всплыл бы в его списке чатов отдельной
// сессией.
func runProcQuiet(dir string, silent bool, name string, args ...string) ([]byte, error) {
	return runProcQuietAt(realHome(), dir, silent, name, args...)
}

// runProcQuietAt это тот же служебный запуск под названным домом.
//
// Каталог обязателен. Прежде пустой dir оставлял рабочий каталог демона, а под
// launchd это корень файловой системы: поднятый оттуда клиент обходил весь
// диск и упирался в защищённые папки macOS, а системные диалоги доступа
// вставали на имя дашборда (DK-1163). Наследовать тут нечего, и пустой каталог
// это отказ с причиной.
func runProcQuietAt(home, dir string, silent bool, name string, args ...string) ([]byte, error) {
	return runProcQuietWithin(context.Background(), home, dir, silent, procTimeout, 0, nil, name, args...)
}

func runProcQuietWithin(parent context.Context, home, dir string, silent bool, limit, stopGrace time.Duration, stderr io.Writer, name string, args ...string) ([]byte, error) {
	if err := clientdir.Check(dir, ""); err != nil {
		return nil, fmt.Errorf("%s не поднят: %v", name, err)
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env := homeEnvAt(home, silent); env != nil {
		cmd.Env = env
	}
	cmd.WaitDelay = time.Second
	if stopGrace > 0 {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = stopGrace
	}
	cmd.Stderr = stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		if stopGrace > 0 {
			// Обработчик SIGTERM ещё может дописать отчёт перед выходом.
			return out, fmt.Errorf("%s не ответил за %s и снят по сроку: %w", name, limit, context.Cause(ctx))
		}
		return nil, fmt.Errorf("%s не ответил за %s и снят по сроку", name, limit)
	}
	return out, err
}
