package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/trace"
)

// План работ сессии живёт файлом ~/.devkit/plans/<ID сессии>.json, и читает
// его дашборд: кольцо в шапке разговора и блок «План агента» на экране задачи.
// До DK-613 формат держался текстом правила в пяти копиях, каждая сессия
// собирала JSON руками, и файлы расходились видом. Здесь формат держит
// утилита: агент называет пункты словами, а имя файла, состояния и запись
// целиком считает команда.

// planItem это пункт плана в том виде, в каком он лежит в файле. У пункта,
// собранного из шаблона, есть этап (ключ секции шаблона) и слово следа, свои
// пункты агента наследуют оба у этапа-слота, куда легли (LLD DK-972, решение
// 5). Пункты «без шаблона» и файлы прежнего формата живут без этапа и следа.
type planItem struct {
	Text       string `json:"text"`
	State      string `json:"state"`
	Stage      string `json:"stage,omitempty"`
	Trace      string `json:"trace,omitempty"`
	StageProof string `json:"stage_proof,omitempty"`
}

// planFile это файл плана с шапкой: имя шаблона, из которого план собран, либо
// слово «без шаблона» (LLD DK-972, решение 4). Файлы прежнего формата, массив
// пунктов без шапки, читаются как есть: шапки у них нет, и о шаблоне они
// молчат.
type planFile struct {
	// Только set открывает новый план. Поздние step и done старого плана
	// не должны вытеснять из кольца работающую задачу.
	SetAt    int64      `json:"set_at,omitempty"`
	Template string     `json:"template,omitempty"`
	Items    []planItem `json:"items"`
}

// planEnvSession, planEnvTmux и planEnvLabel это окружение, из которого
// считается адрес файла. Своё имя сессия Claude Code кладёт сама, имя
// tmux-сессии это заказ поднявшего (в контуре второй подписки
// CLAUDE_CODE_SESSION_ID пуст, и без запасного адреса план такой сессии писать
// некуда, DK-269), а метку кладёт поднявший субагента.
//
// Отрицательного признака субагента тут больше нет. До DK-852 запись без метки
// отбивалась при CLAUDE_CODE_CHILD_SESSION=1, и ворота эти держались на том,
// что метку харнес ставит одному субагенту. Клиент 2.1.261 ставит её в
// окружение каждого вызова Bash, у головы разговора и у субагента одинаково, и
// различителя в окружении не осталось. Планы пачки держит теперь только
// положительная метка, а требовать её умеет тот, кто субагента поднимает.
const (
	planEnvSession  = "CLAUDE_CODE_SESSION_ID"
	planEnvTmux     = "DEVKIT_TMUX"
	planEnvLabel    = "DEVKIT_PLAN_LABEL"
	delegatePlanSID = "DEVKIT_DELEGATE_PLAN_SID"
)

// planAddr это адрес файла плана: чей план и как называется файл.
type planAddr struct {
	sid   string
	label string
	file  string
	tmux  bool // sid взят из DEVKIT_TMUX, а не из ID сессии
}

// planDir это каталог планов машины.
func planDir(home string) string {
	return filepath.Join(home, ".devkit", "plans")
}

// planLabelOK бережёт имя файла от метки, которая уедет за пределы каталога
// или расклеит маску дашборда (<sid>-sub-<метка>.json).
func planLabelOK(label string) bool {
	if label == "" || len(label) > 40 {
		return false
	}
	for _, r := range label {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
		default:
			return false
		}
	}
	return !strings.HasPrefix(label, ".")
}

// planResolve считает адрес плана по окружению и флагам. Субагент пишет свой
// файл с меткой: CLAUDE_CODE_SESSION_ID у субагентов одной пачки общий, своего
// признака окружение им не даёт, и без метки они писали план поверх соседского
// (DK-527). Метка приезжает флагом либо парой окружения, а безымянный план это
// план самой сессии.
func planResolve(home, sid, label string, env func(string) string) (planAddr, error) {
	var a planAddr
	a.sid = sid
	if a.sid == "" {
		a.sid = strings.TrimSpace(env(delegatePlanSID))
	}
	if a.sid == "" {
		a.sid = strings.TrimSpace(env("DEVKIT_CHAT_SESSION_ID"))
	}
	if a.sid == "" {
		a.sid = strings.TrimSpace(env(planEnvSession))
	}
	if a.sid == "" {
		a.sid = strings.TrimSpace(env(planEnvTmux))
		a.tmux = a.sid != ""
	}
	if a.sid == "" {
		a.sid = strings.TrimSpace(env("CODEX_THREAD_ID"))
	}
	if a.sid == "" {
		return a, fmt.Errorf("не видно, чей это план: пусты DEVKIT_CHAT_SESSION_ID, %s, CODEX_THREAD_ID и %s, назови сессию флагом --sid",
			planEnvSession, planEnvTmux)
	}
	if strings.ContainsAny(a.sid, `/\`) || a.sid == "." || a.sid == ".." {
		return a, fmt.Errorf("неверный адрес плана %q", a.sid)
	}
	a.label = label
	if a.label == "" {
		a.label = strings.TrimSpace(env(planEnvLabel))
	}
	name := a.sid
	if a.label != "" {
		if !planLabelOK(a.label) {
			return a, fmt.Errorf("метка %q не годится в имя файла: жду буквы, цифры, дефис, подчёркивание и точку, до сорока знаков", a.label)
		}
		name = a.sid + "-sub-" + a.label
	}
	a.file = filepath.Join(planDir(home), name+".json")
	return a, nil
}

// planRead читает план из файла. Пропавший файл это пустой план, а не ошибка:
// первая команда сессии кладёт план на пустое место. Массив пунктов без шапки
// это прежний формат, он читается как план без шаблона.
func planRead(file string) (planFile, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return planFile{}, nil
		}
		return planFile{}, err
	}
	var p planFile
	if err := json.Unmarshal(data, &p); err != nil {
		var arr []planItem
		if err2 := json.Unmarshal(data, &arr); err2 != nil {
			return planFile{}, fmt.Errorf("файл плана %s не разобран: %v", file, err)
		}
		p = planFile{Items: arr}
	}
	for i := range p.Items {
		if p.Items[i].State == "" {
			p.Items[i].State = "pending"
		}
	}
	return p, nil
}

// planWrite кладёт план целиком. Запись идёт через временный файл: дашборд
// читает каталог каждым тиком, и половина записи попадалась бы ему нечитаемым
// файлом.
func planWrite(file string, p planFile) error {
	if p.Items == nil {
		p.Items = []planItem{}
	}
	data, err := json.MarshalIndent(p, "", " ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// planPick находит пункт по номеру (с единицы) или по куску текста. Номер
// удобен команде, текст живой сессии: она держит в голове слова, а не счёт.
func planPick(plan []planItem, arg string) (int, error) {
	if n, err := strconv.Atoi(arg); err == nil {
		if n < 1 || n > len(plan) {
			return 0, fmt.Errorf("пункта %d в плане нет, их %d", n, len(plan))
		}
		return n - 1, nil
	}
	needle := strings.ToLower(strings.TrimSpace(arg))
	hit := -1
	for i, it := range plan {
		if strings.Contains(strings.ToLower(it.Text), needle) {
			if hit >= 0 {
				return 0, fmt.Errorf("под %q подходит и пункт %d, и пункт %d: назови номером", arg, hit+1, i+1)
			}
			hit = i
		}
	}
	if hit < 0 {
		return 0, fmt.Errorf("пункта по %q в плане нет", arg)
	}
	return hit, nil
}

// planItems режет позиционные аргументы на пункты: строка с переносами это
// список, а не один пункт длиной в экран.
func planItems(args []string) []planItem {
	var out []planItem
	for _, a := range args {
		for _, line := range strings.Split(a, "\n") {
			line = strings.TrimSpace(line)
			line = strings.TrimPrefix(line, "- ")
			if line == "" {
				continue
			}
			out = append(out, planItem{Text: line, State: "pending"})
		}
	}
	return out
}

// planSame сводит пункт прежнего плана с пунктом нового: сессия перекладывает
// план своими словами, и разница в отступе или в регистре первой буквы не
// делает пункт другим.
func planSame(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// planCarry переносит состояние пункта, если совпадают текст, ключ этапа,
// след и отпечаток этапа. После новой редакции этапа пункт снова ждёт
// проверки. Снятый пункт исчезает из плана.
// До DK-609 set заново создавал весь список в pending. Когда сессия убирала
// один отменённый пункт, сбрасывались и остальные. Прогресс видимой работы
// в шапке разговора терялся до следующей отметки.
func planCarry(old, fresh []planItem) []planItem {
	taken := make([]bool, len(old))
	for i := range fresh {
		for j := range old {
			if taken[j] || !planSame(old[j].Text, fresh[i].Text) ||
				old[j].Stage != fresh[i].Stage || old[j].Trace != fresh[i].Trace ||
				old[j].StageProof != fresh[i].StageProof {
				continue
			}
			taken[j] = true
			if old[j].State != "" {
				fresh[i].State = old[j].State
			}
			break
		}
	}
	return fresh
}

// planForeign отбивает запись поверх чужого плана. Сессия перекладывает свой
// план своими словами, и хоть один пункт в новом наборе совпадает со старым.
// Набор без единого совпадения кладёт другой заход: субагент с меткой задачи
// поверх плана исполнителя (DK-888), субагент без метки по унаследованному ID
// сессии (DK-936), вычитка внутри исполнителя (DK-1012). Различителя заходов
// в окружении нет (DK-852), и чужой план узнаётся по тексту: одного совпавшего
// пункта хватает, чтобы набор считался перекладкой своего плана. Изъятие одно,
// и оно у адреса из DEVKIT_TMUX: имя tmux-сессии переживает сессию, новая
// сессия под тем же именем (DK-269) кладёт свой план на место доделанного, и
// терять там нечего. У адреса из ID сессии доделанный план бережётся так же:
// диспетчер, закрывший все пункты, иначе терял бы запись о сделанном под
// безымянным планом субагента.
func planForeign(a planAddr, old, fresh []planItem) error {
	if len(old) == 0 {
		return nil
	}
	done := 0
	for _, o := range old {
		if o.State == "completed" {
			done++
		}
		for _, f := range fresh {
			if planSame(o.Text, f.Text) {
				return nil
			}
		}
	}
	if a.tmux && done == len(old) {
		return nil
	}
	whose := "сессии " + a.sid
	if a.label != "" {
		whose = "с меткой " + a.label
	}
	return fmt.Errorf("в файле %s уже лежит план %s (пунктов %d, первый %q), и новый набор не совпал с ним ни одним пунктом: это чужой заход. Свой план веди под своей меткой (%s), а этот план перекладывай с --force",
		a.file, whose, len(old), old[0].Text, planLabelHint(a.label))
}

// planLabelHint подсказывает метку с хвостом захода: у пачки одной задачи метка
// без хвоста общая, и различает заходы только роль в её конце.
func planLabelHint(label string) string {
	if label == "" {
		return "--label <ID задачи>-<роль>"
	}
	return "--label " + label + "-<роль>, скажем " + label + "-review"
}

// planMark это значок состояния в печати плана.
func planMark(state string) string {
	switch state {
	case "completed":
		return "[x]"
	case "in_progress":
		return "[>]"
	}
	return "[ ]"
}

// planPrint печатает план человеку: тем же видом, что и файл, но читаемым.
// Шапка называет шаблон, из которого план собран, этап на слове агента помечен
// честной надписью, а не тишиной (LLD DK-972, решение 6).
func planPrint(head string, p planFile) string {
	var b strings.Builder
	running := 0
	done := 0
	for i, it := range p.Items {
		if it.State == "in_progress" {
			running = i + 1
		}
		if it.State == "completed" {
			done++
		}
	}
	from := ""
	switch {
	case p.Template == planNoTemplate:
		from = ", без шаблона"
	case p.Template != "":
		from = ", шаблон " + p.Template
	}
	fmt.Fprintf(&b, "%s: пунктов %d, закрыто %d%s", head, len(p.Items), done, from)
	if running > 0 {
		fmt.Fprintf(&b, ", идёт %d", running)
	}
	for i, it := range p.Items {
		fmt.Fprintf(&b, "\n %2d %s %s", i+1, planMark(it.State), it.Text)
		if it.Trace == trace.WordWord {
			b.WriteString(" (на слове агента)")
		}
	}
	return b.String()
}

// planSubFiles это планы субагентов сессии: их пишут делегаты, и человеку в
// терминале они нужны рядом с планом самой сессии, как в кольце дашборда.
func planSubFiles(home, sid string) []string {
	ents, err := os.ReadDir(planDir(home))
	if err != nil {
		return nil
	}
	pre := sid + "-sub"
	var out []string
	for _, e := range ents {
		name := e.Name()
		if !strings.HasPrefix(name, pre) || !strings.HasSuffix(name, ".json") {
			continue
		}
		rest := strings.TrimSuffix(name[len(pre):], ".json")
		if rest != "" && !strings.HasPrefix(rest, "-") {
			continue
		}
		out = append(out, filepath.Join(planDir(home), name))
	}
	sort.Strings(out)
	return out
}

// cmdPlan это все четыре действия над планом одной командой: положить, начать
// пункт, закрыть пункт, показать. Ключи --force и --template со стартовой
// точкой живут у planRun: без них команда работает планом «без шаблона» там,
// где ни доски, ни набора шаблонов не видно.
func cmdPlan(home, op string, args []string, sid, label string, env func(string) string) (string, error) {
	return planRun(home, op, args, sid, label, false, "", "", env)
}

// planRun это cmdPlan с ключом force, точкой старта (от неё ищутся доска и
// набор шаблонов) и именем шаблона из флага --template. set поверх плана, с
// которым новый набор не совпал ни одним пунктом, без force отказывает.
func planRun(home, op string, args []string, sid, label string, force bool, start, tplName string, env func(string) string) (string, error) {
	a, err := planResolve(home, sid, label, env)
	if err != nil {
		return "", err
	}
	plan, err := planRead(a.file)
	if err != nil {
		return "", err
	}
	head := "план сессии " + a.sid
	if a.label != "" {
		head = "план субагента " + a.label + " (сессия " + a.sid + ")"
	}
	switch op {
	case "show":
		out := planPrint(head, plan)
		if a.label == "" {
			for _, f := range planSubFiles(home, a.sid) {
				sub, err := planRead(f)
				if err != nil || len(sub.Items) == 0 {
					continue
				}
				mark := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), a.sid+"-sub-"), ".json")
				out += "\n" + planPrint("план субагента "+mark, sub)
			}
		}
		if len(plan.Items) == 0 {
			out += "\nплана нет, положи его командой agentctl plan set"
		}
		return out, nil
	case "set":
		own := planItems(args)
		var name string
		var tpl *plans.Template
		if err := planBoardRead(start, func() error {
			task := planTask(start, home, a)
			var err error
			name, tpl, err = planChoose(start, tplName, task)
			return err
		}); err != nil {
			return "", err
		}
		if tpl == nil && len(own) == 0 {
			return "", fmt.Errorf("жду пункты плана: plan set <пункт> [<пункт>...] либо шаблон флагом --template, набор печатает agentctl plan templates")
		}
		items := own
		if tpl != nil {
			items = planAssemble(tpl, own)
		}
		if !force {
			if err := planForeign(a, plan.Items, items); err != nil {
				return "", err
			}
		}
		fresh := planFile{SetAt: time.Now().UnixNano(), Template: name, Items: planCarry(plan.Items, items)}
		if err := planWrite(a.file, fresh); err != nil {
			return "", err
		}
		return planPrint(head, fresh), nil
	case "step", "done":
		if len(plan.Items) == 0 {
			return "", fmt.Errorf("плана нет, класть его команде нечем: сперва plan set")
		}
		idx, err := planStep(plan.Items, op, args)
		if err != nil {
			return "", err
		}
		note := ""
		if op == "done" {
			note, err = planDoneTrace(&plan, idx, start, home, a)
			if err != nil {
				return "", err
			}
		} else {
			plan.Items[idx].State = "in_progress"
		}
		if err := planWrite(a.file, plan); err != nil {
			return "", err
		}
		out := planPrint(head, plan)
		if note != "" {
			out += "\n" + note
		}
		return out, nil
	}
	return "", fmt.Errorf("неизвестное действие %q, жду set, step, done или show", op)
}

// planStep выбирает один пункт сессии. При смене текущего этап шаблона
// остаётся открытым, а свободный пункт сохраняет прежний порядок закрытия.
func planStep(plan []planItem, op string, args []string) (int, error) {
	idx := -1
	switch {
	case len(args) > 0:
		n, err := planPick(plan, args[0])
		if err != nil {
			return 0, err
		}
		idx = n
	case op == "done":
		for i, it := range plan {
			if it.State == "in_progress" {
				idx = i
			}
		}
		if idx < 0 {
			return 0, fmt.Errorf("идущего пункта в плане нет, назови номером или текстом")
		}
	default:
		for i, it := range plan {
			if it.State == "pending" {
				idx = i
				break
			}
		}
		if idx < 0 {
			return 0, fmt.Errorf("ждущих пунктов в плане не осталось")
		}
	}
	if op == "done" {
		return idx, nil
	}
	for i := range plan {
		if plan[i].State == "in_progress" {
			if plan[i].Trace != "" || plan[i].Stage != "" {
				plan[i].State = "pending"
			} else {
				plan[i].State = "completed"
			}
		}
	}
	return idx, nil
}
