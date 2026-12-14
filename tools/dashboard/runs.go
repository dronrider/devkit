package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/uigate"
)

// Запуск и стоп работ: POST /api/projects/{p}/runs и DELETE
// /api/projects/{p}/runs/{id}. Запуск зовёт тот же механизм, что и руками
// (LLD DK-112): цель поднимает оболочка goal-run.py в её tmux-сессии
// goal-<ID>, а голову одиночной задачи поднимает общий код taskhead, тот же,
// что у `taskctl run` (DK-935): замок на ID и лестница носителей, где первым
// делом заводится tmux-сессия task-<ID> с оболочкой конвейера. Голову конвейера оболочка ведёт живой интерактивной сессией в том же
// окне и заказывает ей проходы репликами (DK-724); печатная череда `claude -p`
// осталась у неё запасным входом. Стоп это стоп сессии, ручки «пауза» нет:
// возобновление это новый запуск, читающий состояние с диска.

// goalRunRel это путь оболочки цикла цели внутри чекаута devkit. Сама
// оболочка не ставится в PATH: она python-скрипт при скилле goal-loop, и
// сервер ищет её по корням конфига, где среди проектов лежит и чекаут devkit.
const goalRunRel = "kit/skills/goal-loop/goal-run.py"

// goalRunMissing называет ненайденную оболочку: без неё цель поднимать нечем,
// и молча отвечать «не вышло» нельзя.
const goalRunMissing = "goal-run.py не нашёлся в корнях конфига (" + goalRunRel +
	"): поднимать цикл цели нечем, нужен чекаут devkit в одном из корней"

// inRoots ищет файл чекаута devkit по тем же адресам, где ищутся проекты: сам
// корень или его прямой подкаталог. Пусто, если чекаута devkit в корнях нет.
func inRoots(roots []string, rel string) string {
	for _, root := range roots {
		if p := filepath.Join(root, filepath.FromSlash(rel)); isFile(p) {
			return p
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(root, e.Name(), filepath.FromSlash(rel))
			if isFile(p) {
				return p
			}
		}
	}
	return ""
}

// devkitOwnTree это чекаут devkit, из которого поднят сам дашборд. Служба
// называет его переменной DEVKIT_HOME (тем же способом, каким ищет чекаут
// смок), и спрашивается он раньше корней конфига: агентская часть devkit едет
// вместе с кодом дашборда, ветка POC меняет их вместе, а в корнях рядом лежит
// и чекаут main, где свежих флагов ещё нет.
func devkitOwnTree() string {
	return strings.TrimSpace(os.Getenv("DEVKIT_HOME"))
}

// goalRunPath ищет оболочку цикла цели: сперва в своём дереве, потом по корням
// конфига. Порядок этот не косметика. Дашборд ветки POC звал оболочку из
// первого попавшегося корня, то есть из main, где флага --tier нет вовсе:
// оболочка печатала справку и выходила, а человек видел её целиком вместо
// поднятого цикла (живой случай на цели DK-446). Всякая правка агентской части
// расходилась бы с тем, что запускается на самом деле.
func goalRunPath(roots []string) string {
	if tree := devkitOwnTree(); tree != "" {
		if p := filepath.Join(tree, filepath.FromSlash(goalRunRel)); isFile(p) {
			return p
		}
	}
	return inRoots(roots, goalRunRel)
}

// goalRunUnknownFlag узнаёт ответ оболочки, которая не поняла переданного:
// argparse печатает справку и выходит кодом 2. Показывать эту портянку человеку
// незачем, из неё не видно ни причины, ни что делать (замечание пользователя).
func goalRunUnknownFlag(err error, said string) bool {
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 2 {
		return true
	}
	return strings.Contains(said, "unrecognized arguments") ||
		strings.Contains(said, "usage: goal-run")
}

// goalRunFlagSaid это те самые короткие слова: путь найденной оболочки в них
// стоит нарочно, потому что чинится случай выбором чекаута, а не правкой цели.
func goalRunFlagSaid(path string) string {
	return "версия оболочки цикла не понимает переданных флагов (" + path +
		"): она из другого чекаута devkit, чем сам дашборд"
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// notifyRel это путь уведомителя внутри чекаута devkit. Ищется он там же, где
// оболочка цикла: своего канала наружу дашборд не заводит, отправку держит
// hooks/notify.py (LLD DK-112), и стоп из дашборда зовёт его тем же порядком,
// что taskctl move зовёт его на Check.
const notifierRel = "hooks/notify.py"

// notifierMissing называет ненайденный уведомитель: стоп от этого не
// отменяется, но и молчать про непосланное нельзя, иначе лента показывает
// работающий цикл там, где его уже сняли.
const notifierMissing = "hooks/notify.py не нашёлся в корнях конфига: стоп остался без строки в ленте уведомлений"

// notifierPath ищет уведомитель по тем же адресам, что и оболочку цикла.
func notifierPath(roots []string) string {
	return inRoots(roots, notifierRel)
}

// sayStop зовёт уведомитель поводом run_stop: снятая сессия это то же событие,
// что стоп цикла маркером. Ошибка уведомления добавляется в ответ после
// остановки. При успехе предупреждение пустое.
func (s *server) sayStop(root, project, id, kind string) string {
	np := notifierPath(s.cfg.Roots)
	if np == "" {
		return notifierMissing
	}
	what := "цикл цели"
	switch kind {
	case "goal":
	case "chat":
		what = "разговор задачи"
	default:
		what = "конвейер задачи"
	}
	title := fmt.Sprintf("%s: %s стоп из дашборда", project, id)
	body := fmt.Sprintf("%s снят из дашборда; возобновление это новый запуск, состояние он прочтёт с диска", what)
	if kind == "chat" {
		body = "ход разговора прерван из дашборда, работа по задаче снята; разговор жив и следующую реплику возьмёт"
	}
	// Задача и проект едут своими ключами: лента ведёт от события к строке
	// доски по полю, а не по разбору заголовка (DK-323), и «Поднять виток»
	// поднимает работу того проекта, где стоп случился.
	cmd := exec.Command("python3", np, "--reason", "run_stop",
		"--task", id, "--project", project, title, body)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Sprintf("уведомление о стопе не отправлено: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return ""
}

// saySweep зовёт уведомителя поводом run_stop о снятом запуском остатке
// разговора. Снятие стоящей сессии прежде оставляло след только в журнале
// дашборда, и два живых резюма супервизора погибли молча: лента разговора
// перестала расти, а почему, не было сказано нигде (живой случай, DK-1286 в
// 22:12 и 22:17). Возврат это приписка о непосланном уведомлении, а не отказ:
// сессия уже снята, и отменять запуск из-за ленты нельзя.
func (s *server) saySweep(root, project, id, sess string) string {
	np := notifierPath(s.cfg.Roots)
	if np == "" {
		return notifierMissing
	}
	title := fmt.Sprintf("%s: %s запуск снял остаток разговора", project, id)
	body := fmt.Sprintf("tmux-сессия %s считалась досчитавшейся и снята запуском; "+
		"разговор, если он был жив, продолжится новым запуском с состояния на диске", sess)
	cmd := exec.Command("python3", np, "--reason", "run_stop",
		"--task", id, "--project", project, title, body)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Sprintf("уведомление о снятии не отправлено: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return ""
}

// runPrompt это заказ сессии конвейера одиночной задачи: свежая
// сессия-диспетчер ведёт строку по обычным скиллам доски, как это делается
// руками, своих шагов конвейера у дашборда нет. Заказ зависит от статуса
// строки: из Backlog задачу выполняют, начатую продолжают, проверенную
// закрывают. Слова те же, какими эту работу заказывают в чате, по ним скиллы
// доски и разводят конвейер.
func runPrompt(sect, id string) string {
	switch sect {
	case "in-progress":
		return "Продолжай выполнение " + id
	case "check":
		return "Закрой " + id
	}
	return "Выполни " + id
}

// rowOrder называет заказ дословно, той же строкой, что унесёт runPrompt в
// сессию конвейера (DK-286). Подсказка кнопки на экране читает готовую строку,
// а не пересказывает её ветвление вторым разбором: второй разбор рано или
// поздно разошёлся бы с настоящим заказом. У строки цели заказ один на все
// статусы, «Продолжай цель <ID>»: и «выполнить», и «продолжить» это та же
// работа, а что делать дальше, решает сама сессия по скиллу goal-loop
// (DK-971). Нет заказа у проверенной строки с пользовательской приёмкой: она
// закрывается прямо с экрана командой taskctl (closeFromCheck), без сессии
// агента, и заказывать там нечего.
func rowOrder(sect, id, accept, title string) string {
	if isGoalTitle(title) {
		return goalContinuePrompt(id, "")
	}
	if sect == "check" && accept == acceptUser {
		return ""
	}
	return runPrompt(sect, id)
}

// shQuote квотит строку для shell: tmux склеивает хвостовые аргументы
// new-session пробелами и отдаёт их шеллу, без кавычек промпт рассыпался бы
// на отдельные слова, как это уже решено в goal-run.py через shlex.quote.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// findRow ищет строку доски в ответе taskctl: по ней решается, цель это или
// одиночная задача, ею же подписывается живая работа и по её ссылке ищется
// файл цели. Цель узнаётся заголовком от слова «Цель:», как везде на доске.
func findRow(raw json.RawMessage, id string) (boardRow, bool) {
	rows, err := parseBoardRows(raw)
	if err != nil {
		return boardRow{}, false
	}
	row, ok := rows[id]
	return row, ok
}

func isGoalTitle(title string) bool {
	return strings.HasPrefix(title, "Цель:")
}

// procErr разворачивает ошибку подпроцесса в слова: stderr процесса, если он
// что-то сказал, иначе сама ошибка.
func procErr(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return strings.TrimSpace(string(ee.Stderr))
	}
	return err.Error()
}

// defaultClient это клиент, которым конвейер поднимается без выбора подписки:
// ровно то, что дашборд звал до появления выбора.
const defaultClient = "claude"

// fallbackTier это ярус, которым работа идёт, когда назначить его некому: у
// груминга он тот же самый. Верхний ярус тут не годится, он самый дорогой, а
// нижний не тянет работу конвейера.
const fallbackTier = "pro"

// effortLevels это пять уровней глубины размышления, те же, что у маппинга
// agentctl pick (DK-1570). Список нужен дашборду для проверки ручного выбора:
// кривое слово из старого экрана обязано отбиться словами, а не уехать в
// окружение сессии.
var effortLevels = []string{"low", "medium", "high", "xhigh", "max"}

// effortBad называет кривой ручной уровень словами. Пусто значит, что уровень
// назван верно либо его не выбирали вовсе.
func effortBad(effort string) string {
	if effort == "" {
		return ""
	}
	for _, v := range effortLevels {
		if v == effort {
			return ""
		}
	}
	return fmt.Sprintf("неизвестный effort %q, допустимы %s", effort, strings.Join(effortLevels, ", "))
}

// effortPair это пара окружения ручного выбора глубины (DK-1570): уровень
// ползунка меню едет в окружение поднимаемой сессии, и там его читает agentctl
// pick поверх строки «Эффорт:» файла задачи и вердикта. Выбор действует один
// запуск ровно потому, что живёт он в окружении одной сессии. Пусто, когда
// уровня не выбирали.
func effortPair(effort string) string {
	if effort == "" {
		return ""
	}
	return "DEVKIT_EFFORT=" + shQuote(effort) + " "
}

// pickLines разбирает машинные строки вердикта: ярус, подписку (via) и уровень
// глубины. Пустое значение значит, что вердикт этого не назвал; via у битого
// назначения печатается прочерком, и прочерк читается тем же пустым словом.
func pickLines(out []byte) (tier, via, effort string) {
	for _, ln := range strings.Split(string(out), "\n") {
		ln = strings.TrimSpace(ln)
		if rest, ok := strings.CutPrefix(ln, "tier:"); ok {
			tier = strings.TrimSpace(rest)
		}
		if rest, ok := strings.CutPrefix(ln, "via:"); ok {
			via = strings.TrimSpace(rest)
		}
		if rest, ok := strings.CutPrefix(ln, "effort:"); ok {
			effort = strings.TrimSpace(rest)
		}
	}
	if via == "-" {
		via = ""
	}
	return tier, via, effort
}

// pickTier спрашивает у вердикта, каким ярусом закрывать задачу. Назначающий
// тут вердикт, а не дашборд: правило доски велит брать исполнителя и ярус у
// agentctl pick, а не выбирать глазом. Вторая строка это слова про то, откуда
// ярус взялся: молчащий вердикт откатывает на pro, и молчать об откате нельзя,
// иначе подмена яруса ничем не видна.
func (s *server) pickTier(dir, id, role string) (string, string) {
	args := []string{"pick", id}
	if role != "" {
		args = append(args, "--role", role)
	}
	out, err := runProcQuiet(dir, true, binPath(agentctlBin), args...)
	if err != nil {
		return fallbackTier, fmt.Sprintf("вердикт agentctl pick не ответил (%s): ярус %s",
			procErr(err), fallbackTier)
	}
	tier, _, _ := pickLines(out)
	if tier == "" {
		return fallbackTier, fmt.Sprintf("вердикт agentctl pick яруса не назвал: ярус %s", fallbackTier)
	}
	return tier, "ярус " + tier + " по вердикту agentctl pick"
}

// handleTaskPick отдаёт вердикт agentctl pick по строке: панель рисует по нему
// кольцо на шкале глубины и подсвечивает строку модели, которая поедет без
// выбора человека (DK-1570). Читается вердикт при открытии меню, а не при
// каждой перерисовке доски: pick это подпроцесс, а доска перерисовывается
// опросом. Отказ вердикта не роняет ручку: без кольца меню остаётся рабочим, и
// причина названа полем note.
func (s *server) handleTaskPick(w http.ResponseWriter, r *http.Request) {
	found, id, _, _, ok := s.taskRow(w, r)
	if !ok {
		return
	}
	out := map[string]string{"tier": "", "via": "", "effort": ""}
	raw, err := runProcQuiet(found.Path, true, binPath(agentctlBin), "pick", id)
	if err != nil {
		out["note"] = "вердикт agentctl pick не ответил (" + procErr(err) + ")"
		s.logf("меню запуска %s: %s", id, out["note"])
		writeJSON(w, http.StatusOK, out)
		return
	}
	tier, via, effort := pickLines(raw)
	if tier == "" {
		out["note"] = "вердикт agentctl pick яруса не назвал"
		writeJSON(w, http.StatusOK, out)
		return
	}
	out["tier"], out["via"], out["effort"] = tier, via, effort
	writeJSON(w, http.StatusOK, out)
}

// runAssign решает, какой подпиской и ярусом поднимается запуск. Голоса о
// ярусе те же, что и раньше: ярус назначает вердикт, выбор человека сильнее, у
// цели вердикта на весь цикл нет и первый виток идёт pro. Подписка без выбора
// руки берётся у того же вердикта, словом via: квота, которой вердикт
// разворачивает ярус в модель, и квота подъёма обязаны быть одной. Прежде
// запуск молча поднимал клиента подписки по умолчанию с моделью чужой подписки,
// и сессия умирала на первом же ходе, если у подписки по умолчанию не было
// живого входа (живой случай, четыре запуска DK-1286 вечером 02.10). Имя
// подписки, выбранное человеком или вердиктом, сверяется с раскладкой машины:
// устаревший экран и битое назначение не должны поднимать работу неизвестно
// чем, и тихий съезд на подписку по умолчанию обманывал бы обе квоты.
func (s *server) runAssign(dir, id, wantTier, wantHarness string, goal bool) (*Harness, string, string, string) {
	// Вердикт спрашивается одним заходом на оба вопроса: ярус и подписка
	// назначаются одной строкой машины, и второй подпроцесс звал бы утилиту
	// за тем же ответом.
	var vtTier, vtVia, said string
	if !goal {
		out, err := runProcQuiet(dir, true, binPath(agentctlBin), "pick", id)
		if err != nil {
			said = fmt.Sprintf("вердикт agentctl pick не ответил (%s): ярус %s",
				procErr(err), fallbackTier)
		} else {
			vtTier, vtVia, _ = pickLines(out)
		}
	}
	var harness *Harness
	switch {
	case wantHarness != "":
		h, why := s.harnesses().pick(wantHarness)
		if h == nil {
			return nil, "", "", why
		}
		harness = h
	case vtVia != "":
		h, why := s.harnesses().pick(vtVia)
		if h == nil {
			return nil, "", "", why + "; подписку назвал вердикт запуска"
		}
		harness = h
	}
	own := harness
	if own == nil {
		own = s.harnesses().byDefault()
	}
	if wantTier != "" {
		if own != nil && len(own.tierNames()) > 0 && own.tierModel(wantTier) == "" {
			return nil, "", "", fmt.Sprintf("яруса %s в раскладке машины нет, ярусы подписки: %s",
				wantTier, strings.Join(own.tierNames(), ", "))
		}
		return harness, wantTier, "ярус " + wantTier + " выбран рукой", ""
	}
	// У цели вердикта на весь цикл нет: витки режет потолок из раздела
	// «Бюджет», а ярус первого витка это тот же pro, что у разбора.
	if goal {
		return harness, fallbackTier, "ярус " + fallbackTier + " по умолчанию цикла цели", ""
	}
	switch {
	case vtTier != "":
		return harness, vtTier, "ярус " + vtTier + " по вердикту agentctl pick", ""
	case said != "":
		return harness, fallbackTier, said, ""
	}
	return harness, fallbackTier, fmt.Sprintf("вердикт agentctl pick яруса не назвал: ярус %s", fallbackTier), ""
}

// clientMissing называет ненайденный клиент до подъёма tmux-сессии: сессия с
// ненайденной командой умерла бы молча, и стоп был бы неотличим от запуска.
// Имя приезжает раскладкой подписок (`bin` харнеса), а не зашито: у второй
// подписки клиент бывает и другой.
func clientMissing(bin string) string {
	if _, err := exec.LookPath(bin); err != nil {
		return bin + " не нашёлся в PATH: сессию конвейера поднять нечем; " +
			"PATH launchd-агенту дописывает devkitctl doctor --fix"
	}
	return ""
}

func claudeMissing() string {
	return clientMissing(defaultClient)
}

// loginProbeWord это реплика пробы входа: короткий заказ печатного режима,
// ответ на неё стоит одну мелкую генерацию, а отказ входа приходит вовсе без
// квоты, первым же ответом клиента.
const loginProbeWord = "ок"

// loginProbe проверяет до подъёма, что у подписки живой вход. Клиент с истёкшим
// токеном на любую реплику отвечает служебной строкой про вход и дальше не
// работает, и запуск поднимал бы сессию, обречённую на первый же ход (живой
// случай, четыре запуска DK-1286). Проба идёт тем же клиентом и той же
// обвязкой, что и сам запуск: вход второй подписки живёт в её каталоге
// конфигурации, и голый клиент проверял бы первую. Отказ узнаётся по служебной
// строке тем же разбором, каким её узнаёт лента чатов (loginGone), строка за
// строкой: клиент печатает отказ среди своей рамки. Всякая другая беда пробы,
// включая съём по сроку и ненайденный бинарь, запускает работу как шла: проба
// не должна ронять запуск, которому она ничего не сказала.
func (s *server) loginProbe(h *Harness) string {
	bin := defaultClient
	args := []string{"-p", loginProbeWord}
	if h != nil {
		// Проба идёт той же обвязкой, что и сам запуск: всякая подписка
		// поднимается через agentctl exec (DK-1271), и голый клиент проверял бы
		// не ту конфигурацию.
		bin = binPath(agentctlBin)
		args = append([]string{"exec", "--harness", h.Name, "--", h.Bin}, args...)
	}
	dir, err := serviceDir("")
	if err != nil {
		s.logf("проба входа не состоялась: %v", err)
		return ""
	}
	out, err := runProcQuietAt(realHome(), dir, true, bin, args...)
	said := strings.TrimSpace(string(out))
	if err != nil {
		said = strings.TrimSpace(said + " " + procErr(err))
	}
	for _, ln := range strings.Split(said, "\n") {
		if !loginGone(ln) {
			continue
		}
		name := defaultClient
		if h != nil && h.Name != "" {
			name = h.Name
		}
		return fmt.Sprintf("подписка %s: вход в клиента истёк, сессия умерла бы на первом же ходу; "+
			"зайдите на машину, выполните /login в терминале и повторите запуск", name)
	}
	return ""
}

// harnessTail это хвост строки журнала про выбранную подписку: по журналу
// разбирают, куда ушла квота, и запуск без имени от запуска с именем там обязан
// отличаться.
func harnessTail(h *Harness) string {
	if h == nil {
		return ""
	}
	return ", подписка " + h.Name
}

// Пары окружения конвейера те же, что у диалога: их собирает общая сборка
// launchEnv, и своего набора у конвейера нет. Задача и имя
// tmux-сессии для SessionStart-хука, настоящий HOME и заглушка опроса фокуса.
// HOME тут не мелочь: tmux-сервер, поднятый демоном, наследует его подложный
// дом, agentctl exec разворачивает в нём тильду раскладки харнеса, и
// CLAUDE_CONFIG_DIR второй подписки указывал в пустой каталог демона, а клиент
// отвечал «Not logged in» (живой случай, запуск DK-269 на второй подписке).
// Окружение приходит доводом, а не собирается тут: собирает его одно место на
// все дороги подъёма (launchEnv), и звать его в обход сервера некому.

// Оболочка конвейера задачи (taskhead.TaskRunRel) ищется там же и тем же
// порядком, что оболочка цикла цели. Дерево, где она нашлась, и есть дерево
// devkit для подъёма: из него же берётся профиль харнеса.
const taskRunMissing = "task-run.py не нашёлся в корнях конфига (" + taskhead.TaskRunRel +
	"): поднимать конвейер задачи нечем, нужен чекаут devkit в одном из корней"

func taskRunPath(roots []string) string {
	if tree := devkitOwnTree(); tree != "" {
		if p := filepath.Join(tree, filepath.FromSlash(taskhead.TaskRunRel)); isFile(p) {
			return p
		}
	}
	return inRoots(roots, taskhead.TaskRunRel)
}

// headRequest собирает заказ подъёма головы задачи для общего кода taskhead.
// Дерево devkit это то, где нашлась оболочка конвейера: без неё голова прожила
// бы один ход, и отказать тут честнее, чем поднять работу, которая умрёт на
// первом же ожидании. Профиль харнеса берётся по имени подписки: выбранной
// человеком, иначе подписки по умолчанию из раскладки машины. Клиента с
// режимом разрешений, ярусом и обвязкой `agentctl exec` второй подписки
// собирает секция [head] этого профиля, своей сборки клиента у дашборда больше
// нет.
//
// Окружение окна приезжает приставкой из той же сборки, что у разговора
// (launchEnv), с меткой печатного режима и признаком hidden: настоящий дом,
// путь с утилитами кита, чистка чужого наследства tmux-сервера. Пары
// приставки стоят после пар taskhead и перекрывают их. Дом замка и реестра
// тоже настоящий, машинный: `taskctl run` из тика смотрит туда же, и замок у
// всех дорог выходит один.
func (s *server) headRequest(proj *Project, id, sess string, h *Harness, model, order, again, role string, hidden bool, effort string) (taskhead.Request, error) {
	tr := taskRunPath(s.cfg.Roots)
	if tr == "" {
		return taskhead.Request{}, errors.New(taskRunMissing)
	}
	adopt, err := taskhead.AdoptWait()
	if err != nil {
		return taskhead.Request{}, err
	}
	name := ""
	if h != nil {
		name = h.Name
	} else if own := s.harnesses().byDefault(); own != nil {
		name = own.Name
	}
	home := realHomeFn()
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	dk := strings.TrimSuffix(tr, string(filepath.Separator)+filepath.FromSlash(taskhead.TaskRunRel))
	// Отображаемое имя головы это ID и роль словом («DK-1120 работа», «DK-1120
	// проверка»): предмет сессии известен зовущему до первого токена, и
	// заказывать заголовок у модели тут незачем (DK-879). Пустая роль значит,
	// что имя не называется вовсе (предполёт wake.go не поднимает голову).
	chatName := ""
	if role != "" {
		chatName = strings.TrimSpace(id) + " " + role
	}
	return taskhead.Request{ID: id, Root: proj.Path, Project: proj.Name, Home: home, Devkit: dk,
		Harness: taskhead.HarnessName(name), Model: model, Order: order, Again: again,
		Hidden: hidden, Adopt: adopt,
		Prefix: s.headlessEnv(id, sess, hidden) + effortPair(effort), Name: chatName}, nil
}

// startTaskSession использует лестницу и замок taskhead.Raise, как taskctl run.
// Вызывающий передаёт роль для имени головы и заказы текущего и следующего хода.
// При CodeBusy причина из Raise попадает в headBusy. Подъём откладывается
// при занятом замке, закреплённом запуске Codex или сверке прежнего запуска.
func (s *server) startTaskSession(proj *Project, id, sess string, h *Harness, model, order, again, role string, hidden bool, effort string, automaticContinuation bool) (taskhead.Result, error) {
	q, err := s.headRequest(proj, id, sess, h, model, order, again, role, hidden, effort)
	if err != nil {
		return taskhead.Result{}, err
	}
	q.AutomaticContinuation = automaticContinuation
	return s.raiseTaskSession(q, sess)
}

func (s *server) raiseTaskSession(q taskhead.Request, sess string) (taskhead.Result, error) {
	id := q.ID
	res, err := taskhead.Raise(q)
	if err != nil {
		return res, err
	}
	s.logf("подъём головы %s в %s: ступень %s, %s", id, q.Project, res.Rung, strings.Join(res.Lines, "; "))
	switch res.Code {
	case taskhead.CodeBusy:
		where := ""
		if len(res.Lines) > 0 {
			where = strings.TrimPrefix(res.Lines[0], id+": ")
		}
		return res, &headBusy{id: id, where: where}
	case taskhead.CodeCalled:
		return res, errors.New(strings.Join(res.Lines, "; "))
	}
	// Сторож получает отметку только при создании окна (DK-660).
	if res.Rung == taskhead.RungWindow {
		s.chatRaised(sess, "", id, q.Project)
	}
	return res, nil
}

// startGoalChat это ступень чата лестницы носителей цели: tmux-сессия
// goal-<ID> с живым клиентом и заказом «Продолжай цель <ID>». Оболочки над ней
// нет нарочно. Виток остаётся понятием одной goal-run, а живая сессия ведёт
// цель до стоп-маркера сама, и ход ей держит hooks/goal-hold.py (DK-971).
// Поэтому клиент тут поднимается тем же кодом, что и разговор с кнопки
// «Продолжить», а не оболочкой проходов task-run.py: та разводит конвейер
// задачи по статусу строки, а у цели статус один на весь цикл.
//
// Возврат это причина словами, пустая значит, что сессия встала. Причину
// зовущий кладёт в журнал и уходит ступенью ниже, к headless-оболочке.
//
// effort это ручной уровень глубины из меню запуска (DK-1570): он едет парой
// окружения в сессию цикла, и вердикты pick внутри цикла держат его один подъём.
func (s *server) startGoalChat(proj *Project, id, sess, model string, h *Harness, effort string) string {
	if err := s.chatStoreWrite("tmux-"+sess, chatStore{Model: model}); err != nil {
		s.logf("модель сессии цели %s не записалась: %v", sess, err)
	}
	// Имя головы это ID и роль словом, как у кнопки «Продолжить» (DK-879):
	// предмет известен до первого токена, и заказывать заголовок у модели
	// незачем.
	if err := startManaged(proj.Path, chatTree(proj.Path, id), id, sess, func(ack string) string {
		return chatCmd(s.launchEnv(id, sess, "")+effortPair(effort)+"DEVKIT_CLOUD_ACK="+shQuote(ack)+" ", model, "", goalContinuePrompt(id, ""), id+" цель", h, binPath(agentctlBin))
	}); err != nil {
		return fmt.Sprintf("tmux не поднял сессию %s: %s", sess, procErr(err))
	}
	// Сессия встаёт под того же сторожа, что и разговор (chatwatch.go): без
	// отметки её смерть не заметил бы никто, и цель стояла бы в работе с
	// мёртвым окном.
	s.chatRaised(sess, "", id, proj.Name)
	// Ступень чата назвала носителем живую сессию цели, и строка назначения
	// ложится той же правкой, что у конвейера задачи (LLD DK-1422): адрес
	// цели постоянный, а отрезок ленты открывает переписку этой сессии.
	// Виток headless-оболочки кладёт свою строку сам при подъёме (DK-1431).
	s.mainChatAssign(id, "tmux-"+sess, proj.Name, "работа")
	return ""
}

// headBusy хранит причину, по которой подъём отложен.
type headBusy struct{ id, where string }

func (e *headBusy) Error() string { return runBusy(e.id, e.where) }

// runBusy сообщает, почему второй запуск сейчас невозможен.
func runBusy(id, where string) string {
	return fmt.Sprintf("работа %s уже идёт (%s): запускать поверх живой сессии нельзя, сначала стоп", id, where)
}

// headWhere называет словами ступень, на которой встала голова, для ответа
// ручки и строки отчёта.
func headWhere(res taskhead.Result, sess string) string {
	switch res.Rung {
	case taskhead.RungLive:
		return "репликой в живое окно задачи"
	case taskhead.RungHeadless:
		return "без окна, headless"
	}
	return "в tmux-сессии " + sess
}

type runStartRequest struct {
	ID string `json:"id"`
	// Пустой Harness оставляет выбор вердикту запуска. Если вердикт
	// не назвал подписку, используется подписка по умолчанию.
	Harness string `json:"harness"`
	// Пустой Tier оставляет выбор вердикту задачи. Если вердикт не
	// назначил ярус, берётся pro. У цели pro действует по умолчанию.
	Tier string `json:"tier"`
	// Effort это ручной уровень глубины размышления из ползунка меню
	// (DK-1570). Пусто значит «как назначено»: уровень называет вердикт
	// agentctl pick с учётом строки «Эффорт:» файла задачи.
	Effort string `json:"effort"`
	Text   string `json:"text"`
	// "chat" начинает разговор, "check" подтверждает смешанную приёмку.
	// Пустое намерение сохраняет обычный запуск и пользовательскую приёмку.
	Intent      string `json:"intent"`
	MsgID       string `json:"msg_id"`
	ReceiptOnly bool   `json:"receipt_only"`
}

func (s *server) handleRunStart(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		s.logf("запуск отклонён: чужой Origin 403")
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "чужой Origin"})
		return
	}
	found := s.findProject(w, r, "запуск")
	if found == nil {
		return
	}
	var body runStartRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&body); err != nil || body.ID == "" {
		s.logf("запуск отклонён: битое тело запроса 400")
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "жду JSON {\"id\": \"DK-NNN\"}"})
		return
	}
	if body.Intent != "" && body.Intent != "chat" && body.Intent != "check" {
		s.logf("запуск %s отклонён: неизвестное намерение %q", body.ID, body.Intent)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неизвестное действие запуска"})
		return
	}
	if (body.MsgID != "" || body.ReceiptOnly) && (body.Intent != "chat" || body.MsgID == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "для квитанции запуска нужны intent=chat и допустимый msg_id"})
		return
	}
	if body.MsgID != "" {
		s.runStartWithReceipt(w, found, body)
		return
	}
	s.runStart(w, found, body)
}

func (s *server) runStart(w http.ResponseWriter, found *Project, body runStartRequest) {
	if msg := effortBad(body.Effort); msg != "" {
		s.logf("запуск %s отклонён: %s", body.ID, msg)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	id := body.ID
	raw, err := s.projectBoard(found.Path)
	if err != nil {
		s.logf("запуск %s в %s не удался: доска не прочиталась 502: %v", id, found.Name, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	row, ok := findRow(raw, id)
	if !ok {
		s.logf("запуск %s в %s отклонён: нет строки на доске 404", id, found.Name)
		writeJSON(w, http.StatusNotFound, map[string]string{"error": s.rowGone(found, id)})
		return
	}
	// Нажатие на карточке подтверждает приёмку человеком. Для mixed
	// прямое закрытие доступно после smoke последнего выката. Запрос
	// из чата сохраняет сценарий разговора со смешанной задачей.
	closeFromCard := row.Sect == "check" && row.Accept == acceptUser
	if body.Intent == "check" {
		if row.Sect != "check" || row.Accept != "mixed" || body.Text != "" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "подтверждение доступно для смешанной приёмки в Check без реплики"})
			return
		}
		doc, err := os.ReadFile(filepath.Join(found.Path, taskFileRel(row.ID)))
		if err != nil {
			s.logf("приёмка %s в %s: %v", id, found.Name, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{
				"error": fmt.Sprintf("не удалось прочитать файл задачи %s для проверки отметки smoke", id)})
			return
		}
		closeFromCard = taskform.SmokeCovers(string(doc))
	}
	if closeFromCard {
		if body.Intent == "chat" {
			msg := "Задачу с пользовательской приёмкой принимают с карточки задачи"
			s.logf("запуск из чата %s в %s отклонён: %s", id, found.Name, msg)
			writeJSON(w, http.StatusConflict, map[string]string{"error": msg})
			return
		}
		if body.Harness != "" {
			// Закрытие идёт через taskctl без сессии принимаемой задачи.
			// Записываем выбранную подписку в журнал, чтобы было видно,
			// почему для этого закрытия она не понадобилась.
			s.logf("закрытие %s в %s: выбранная подписка %s не понадобилась, сессии агента тут нет", id, found.Name, body.Harness)
		}
		s.closeFromCheck(w, found, id, body.Intent == "check")
		return
	}
	// Разбор ленты читает вложения в начале реплики. Заказ конвейера
	// добавляется после их префиксов, а слова человека остаются в заказе.
	var clips wraps
	text := cutClipWraps(body.Text, &clips)
	order := body.Text[:len(body.Text)-len(text)] + runPrompt(row.Sect, id)
	if strings.TrimSpace(text) != "" {
		order += "\n\nРеплика человека:\n" + text
	}
	if !markRunStart(w, runStartBeforeDispatch) || !s.setRecoveryStopped(w, found.Path, id, false) {
		return
	}
	allowUIPreparation := body.Intent == "" && (row.Sect == "backlog" || row.Sect == "in-progress")
	kind := "task"
	if isGoalTitle(row.Title) {
		kind = "goal"
	}
	sess := kind + "-" + id
	talk := s.tmuxTalk(found.Path)
	for _, name := range tmuxSessions() {
		if name != "goal-"+id && name != "task-"+id {
			continue
		}
		if !talk[name] {
			s.logf("запуск %s в %s отклонён: tmux-сессия %s уже идёт", id, found.Name, name)
			writeJSON(w, http.StatusConflict, map[string]string{"error": runBusy(id, "tmux-сессия "+name)})
			return
		}
		// Если свободное окно цели ждёт ввода, продолжаем в нём, чтобы
		// сохранить контекст цикла (DK-1009). При сбое подачи пытаемся
		// снять остаток окна и возвращаемся к обычному запуску.
		if kind == "goal" && name == sess {
			if !markRunStart(w, runStartDispatching) {
				return
			}
			if err := chatSend(name, goalContinuePrompt(id, "")); err != nil {
				s.logf("ступень живого окна цели %s в %s не сработала, остаток снят: %v",
					id, found.Name, err)
				s.chatWatchOff(name)
				runProc("tmux", "kill-session", "-t", name)
				continue
			}
			s.logf("цель %s в %s продолжена репликой в живую tmux-сессию %s", id, found.Name, name)
			writeJSON(w, http.StatusOK, map[string]string{
				"id": id, "kind": kind, "session": name,
				"message": fmt.Sprintf("цель %s продолжена репликой в tmux-сессию %s", id, name),
			})
			return
		}
		// Окно разговора без активного хода можно освободить для нового
		// запуска. Пытаемся сообщить о снятии в ленте (DK-1292).
		s.logf("запуск %s в %s: остаток разговора в tmux-сессии %s снят", id, found.Name, name)
		s.chatWatchOff(name)
		runProc("tmux", "kill-session", "-t", name)
		if note := s.saySweep(found.Path, found.Name, id, name); note != "" {
			s.logf("%s", note)
		}
	}
	// Явный выбор имеет приоритет над вердиктом. Подписка должна быть в
	// раскладке машины. Ручной ярус сверяем со списком ступеней, если
	// подписка его объявляет.
	harness, tier, tierWhy, tierBad := s.runAssign(found.Path, id, body.Tier, body.Harness, kind == "goal")
	if tierBad != "" {
		s.logf("запуск %s в %s отклонён: %s", id, found.Name, tierBad)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": tierBad})
		return
	}
	own := harness
	if own == nil {
		own = s.harnesses().byDefault()
	}
	if own == nil || kind != "task" || !own.foreign() {
		if m := tmuxMissingCheck(); m != "" {
			s.logf("запуск %s в %s отклонён: tmux не нашёлся 502", id, found.Name)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": m})
			return
		}
	}
	if own == nil {
		gap := "подписка не определилась: agentctl harness --json не назвал её, " +
			"а чат мимо обвязки не идёт; разложить слой: devkitctl doctor --fix"
		s.logf("запуск %s в %s отклонён: %s", id, found.Name, gap)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": gap})
		return
	}

	if gap := hooksGapNote(own); gap != "" {
		s.logf("запуск %s в %s отклонён: %s", id, found.Name, gap)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": gap})
		return
	}
	// Вход проверяется до подъёма клиента, чтобы отказ сразу дошёл до
	// человека в ответе, а не остался за поднятой сессией.
	if m := s.loginProbe(own); m != "" {
		s.logf("запуск %s в %s отклонён: %s", id, found.Name, m)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": m})
		return
	}
	if kind == "task" && own.foreign() {
		view, err := parseBoardView(raw)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if len(rowWorks(s.liveWorks(found.Path, view.Prefix, raw), id)) > 0 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": runBusy(id, "живой исполнитель задачи")})
			return
		}
		if !markRunStart(w, runStartDispatching) {
			return
		}
		s.startAppTask(w, found, id, own, tier, body.Effort, order, allowUIPreparation)
		return
	}
	// Лестница носителей цели, как у задачи (DK-1009). Ступень чата поднимает
	// живую сессию с заказом «Продолжай цель <ID>»: цикл она ведёт сама по
	// скиллу goal-loop до стоп-маркера, и оболочки над ней нет (DK-971).
	// Headless-ступень ниже это goal-run: она берётся, когда клиента в PATH нет
	// либо окно не встало. Заказ у цели один на все статусы, и «выполнить», и
	// «продолжить» это та же работа.
	if kind == "goal" {
		// Замок оболочки спрашивается до подъёма чата или goal-run: пока цикл
		// цели идёт, новая сессия не должна запускаться рядом с ним.
		// Занятый замок возвращаем человеку как конфликт.
		if lockAlive(found.Path, id) {
			where := "цикл цели уже идёт, замок .devkit/goal-" + id + ".lock"
			s.logf("запуск цели %s в %s отклонён: %s", id, found.Name, where)
			writeJSON(w, http.StatusConflict, map[string]string{"error": runBusy(id, where)})
			return
		}
		client := defaultClient
		if own != nil {
			client = own.Bin
		}
		model := chatModelDefault
		if own != nil {
			if m := own.tierModel(tier); m != "" {
				model = m
			}
		}
		rung := clientMissing(client)
		if rung == "" {
			if !markRunStart(w, runStartDispatching) {
				return
			}
			rung = s.startGoalChat(found, id, sess, model, own, body.Effort)
		}
		if rung == "" {
			s.logf("цель %s поднята в %s ступенью чата (tmux-сессия %s%s), %s",
				id, found.Name, sess, harnessTail(harness), tierWhy)
			chatOut := map[string]string{
				"id": id, "kind": kind, "session": sess, "tier": tier, "model": model,
				"message": fmt.Sprintf("цель %s поднята сессией в tmux-сессии %s", id, sess),
			}
			if harness != nil {
				chatOut["harness"] = harness.Name
				chatOut["message"] = fmt.Sprintf("цель %s поднята сессией на подписке %s (tmux-сессия %s)",
					id, harness.Name, sess)
			}
			if body.Effort != "" {
				chatOut["message"] += ", effort " + body.Effort + " выбран рукой"
			}
			chatOut["message"] += ", " + tierWhy
			writeJSON(w, http.StatusOK, chatOut)
			return
		}
		s.logf("ступень чата цели %s в %s не сработала, иду headless-оболочкой: %s", id, found.Name, rung)
		gr := goalRunPath(s.cfg.Roots)
		if gr == "" {
			// Обе ступени провалились, и человеку надо видеть обе причины:
			// одна пропавшая оболочка тут только половина ответа.
			why := rung + "; " + goalRunMissing
			s.logf("запуск цели %s в %s не удался: %s", id, found.Name, why)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": why})
			return
		}
		args := []string{gr, id, "-C", found.Path}
		if harness != nil {
			args = append(args, "--harness", harness.Name)
		}
		// Оболочка получает ярус. Для клиента по умолчанию она разрешает его
		// в модель перед первым витком. Клиент явно выбранной подписки
		// использует свою настройку.
		if tier != "" {
			args = append(args, "--tier", tier)
		}
		// Ручной уровень глубины едет оболочке цели тем же флагом, что и ярус:
		// подъёмов у цикла много, и уровень обязан дожить до каждого витка,
		// а пары окружения tmux-сервер не наследует.
		if body.Effort != "" {
			args = append(args, "--effort", body.Effort)
		}
		if !markRunStart(w, runStartDispatching) {
			return
		}
		out, err := runProc("python3", args...)
		if err != nil {
			text := procErr(err)
			code := http.StatusBadGateway
			var ee *exec.ExitError
			// Код 3 у оболочки это занятый замок или живая сессия: цикл уже
			// идёт, и это конфликт, а не поломка.
			if errors.As(err, &ee) && ee.ExitCode() == 3 {
				code = http.StatusConflict
			} else if goalRunUnknownFlag(err, text) {
				// Справку человеку не показываем: от неё ни причины, ни что
				// делать, а сказать надо ровно одно, и с путём.
				text = goalRunFlagSaid(gr)
			}
			s.logf("запуск цели %s в %s не удался: %s", id, found.Name, text)
			writeJSON(w, code, map[string]string{"error": text})
			return
		}
		s.logf("цель %s поднята в %s (tmux-сессия %s%s), %s", id, found.Name, sess, harnessTail(harness), tierWhy)
		goalOut := map[string]string{
			"id": id, "kind": kind, "session": sess, "tier": tier,
			"message": strings.TrimSpace(string(out)),
		}
		if harness != nil {
			goalOut["harness"] = harness.Name
			goalOut["message"] = fmt.Sprintf("цикл цели %s поднят на подписке %s (tmux-сессия %s)", id, harness.Name, sess)
		}
		if body.Effort != "" {
			goalOut["message"] += ", effort " + body.Effort + " выбран рукой"
		}
		goalOut["message"] = strings.TrimSpace(goalOut["message"]) + ", " + tierWhy
		writeJSON(w, http.StatusOK, goalOut)
		return
	}
	client := defaultClient
	if own != nil {
		client = own.Bin
	}
	if m := clientMissing(client); m != "" {
		s.logf("запуск задачи %s в %s не удался: %s", id, found.Name, m)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": m})
		return
	}
	// Модель конвейера чужой подписки пишется в память диалога, чтобы
	// селектор показывал модель запущенной работы. Пишется модель того
	// же яруса, которым идёт работа, и он же уезжает в заказ клиенту.
	if own != nil {
		if m := own.tierModel(tier); m != "" {
			if err := s.chatStoreWrite("tmux-"+sess, chatStore{Model: m}); err != nil {
				s.logf("модель конвейера %s не записалась: %v", sess, err)
			}
		}
	}
	// Для tmux-конвейера берём модель яруса из раскладки подписки.
	// Без явной модели клиент выбирает своё умолчание.
	model := ""
	if own != nil {
		model = own.tierModel(tier)
	}
	if !markRunStart(w, runStartDispatching) {
		return
	}
	q, err := s.headRequest(found, id, sess, own, model,
		order, runPrompt("in-progress", id), "работа", false, body.Effort)
	var res taskhead.Result
	if err == nil {
		q.AllowUIPreparation = allowUIPreparation
		res, err = s.raiseTaskSession(q, sess)
	}
	if err != nil {
		// Замок держит голова, поднятая мимо кнопки (тик командой `taskctl
		// run`, человек из терминала). Для экрана это та же живая работа, что
		// и tmux-сессия выше, и отказ у неё тот же, 409 теми же словами.
		var busy *headBusy
		if uigate.IsWaitingForUI(err) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		if errors.As(err, &busy) {
			s.logf("запуск %s в %s отклонён: замок головы занят 409", id, found.Name)
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		s.logf("запуск задачи %s в %s не удался: %s", id, found.Name, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	// Подъём назвал разговор записи основным: адрес записи постоянный, и панель
	// ищет разговор по журналу назначений, а не по живым признакам работы
	// (LLD DK-1422). До этих строк цель уже вернулась своим ответом, и
	// носителем у неё становится виток, чью строку положит свой писатель
	// (DK-1431).
	s.mainChatAssign(id, "tmux-"+sess, found.Name, "работа")
	// Если подписка задана явно или вердиктом, ответ называет её,
	// чтобы было видно, чья квота пошла на запуск.
	where := headWhere(res, sess)
	resp := map[string]string{"id": id, "kind": kind, "session": sess, "tier": tier, "wire": order,
		"message": fmt.Sprintf("конвейер задачи %s поднят %s", id, where)}
	if harness != nil {
		resp["harness"] = harness.Name
		resp["message"] = fmt.Sprintf("конвейер задачи %s поднят на подписке %s %s", id, harness.Name, where)
	}
	if model != "" {
		resp["model"] = model
	}
	// Источник яруса указывается в ответе и журнале, чтобы было видно
	// назначение. Ручной уровень глубины добавляется к ответу: ползунок
	// в меню сам об этом не сообщает.
	if body.Effort != "" {
		resp["message"] += ", effort " + body.Effort + " выбран рукой"
	}
	resp["message"] += ", " + tierWhy
	s.logf("задача %s поднята в %s (%s%s), %s", id, found.Name, where, harnessTail(harness), tierWhy)
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleRunStop(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		s.logf("стоп отклонён: чужой Origin 403")
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "чужой Origin"})
		return
	}
	found := s.findProject(w, r, "стоп")
	if found == nil {
		return
	}
	id := r.PathValue("id")
	if !s.setRecoveryStopped(w, found.Path, id, true) {
		return
	}
	if a := s.appTaskFind("", found.Path, id); a != nil {
		s.appTaskClose(a)
		writeJSON(w, http.StatusOK, map[string]string{"id": id, "state": "стоп", "session": a.sid})
		return
	}
	stopped, err := stopCodexChecker(s.cfg.Home, found.Path, id)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "проверяющий не остановлен: " + err.Error()})
		return
	}
	if stopped {
		writeJSON(w, http.StatusOK, map[string]string{"id": id, "state": "стоп"})
		return
	}
	if m := tmuxMissingCheck(); m != "" {
		s.logf("стоп %s отклонён: tmux не нашёлся 502", id)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": m})
		return
	}
	raw, err := s.projectBoard(found.Path)
	if err != nil {
		s.logf("стоп %s не удался: доска не прочиталась 502: %v", id, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	view, err := parseBoardView(raw)
	if err != nil {
		s.logf("стоп %s не удался: ответ taskctl не разобрался 502: %v", id, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("ответ taskctl не разобрался: %v", err)})
		return
	}
	// Стоп симметричен запуску: работа ищется среди живых работ этого
	// проекта, где tmux-сессии привязаны префиксом его доски (liveWorks,
	// правило DK-217), а не в общем списке сессий машины. Иначе стоп на
	// доске demo снимал бы чужую goal-DK-777 и заводил через --say журнал
	// в чужом корне.

	// Работы строки ищутся по её признаку, а не по одному полю ID: рабочих
	// сессий у задачи бывает несколько, и стоп обязан видеть их все (DK-716).
	rowed := rowWorks(s.liveWorks(found.Path, view.Prefix, raw), id)
	var work *Work
	for i := range rowed {
		if rowed[i].Via == workViaTmux {
			work = &rowed[i]
			break
		}
	}
	if work == nil {
		s.stopWithoutPipeline(w, r, found, id, rowed)
		return
	}
	kind := work.Kind
	sess := kind + "-" + id
	resp := map[string]string{"id": id, "kind": kind, "session": sess, "state": "стоп"}
	if kind == "goal" {
		// Строка про стоп идёт в журнал цикла до убийства сессии: стоп виден
		// там же, где виден ход. Провал записи стоп не отменяет, но называется.
		if gr := goalRunPath(s.cfg.Roots); gr == "" {
			resp["note"] = goalRunMissing
		} else if _, err := runProc("python3", gr, id, "-C", found.Path, "--say", "стоп из дашборда"); err != nil {
			resp["note"] = fmt.Sprintf("строка про стоп в журнал цикла не записалась: %s", procErr(err))
		}
		if resp["note"] != "" {
			s.logf("стоп %s в %s: %s", id, found.Name, resp["note"])
		}
	}
	// Имя сессии задачи одно на конвейер и на разбор черновика, и разбор ходит
	// под присмотром: снятое кнопкой стопа смертью не считается.
	s.chatWatchOff(sess)
	if _, err := runProc("tmux", "kill-session", "-t", "="+sess); err != nil {
		text := fmt.Sprintf("tmux не снял сессию %s: %s", sess, procErr(err))
		s.logf("стоп %s в %s не удался: %s", id, found.Name, text)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": text})
		return
	}
	// Стоп говорит о себе тем же уведомителем, что виток и taskctl move:
	// снятая сессия иначе видна только тому, кто нажал кнопку, а лента для
	// того и заведена, чтобы стоп доехал до второго устройства.
	if note := s.sayStop(found.Path, found.Name, id, kind); note != "" {
		resp["note"] = strings.TrimPrefix(resp["note"]+"; "+note, "; ")
		s.logf("стоп %s в %s: %s", id, found.Name, note)
	}
	if kind == "goal" {
		resp["message"] = fmt.Sprintf("стоп: tmux-сессия %s снята, замок оболочки отпадёт сам по мёртвому pid; возобновление это новый запуск, виток прочтёт состояние с диска", sess)
	} else {
		resp["message"] = fmt.Sprintf("стоп: tmux-сессия %s снята; возобновление это новый запуск, конвейер прочтёт состояние с диска", sess)
	}
	s.logf("стоп %s в %s: tmux-сессия %s снята", id, found.Name, sess)
	writeJSON(w, http.StatusOK, resp)
}
