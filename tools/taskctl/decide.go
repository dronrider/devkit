package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/taskform"
)

// Команда `taskctl decide` пишет перечень развилок записи (LLD DK-552,
// решение 1). Форму строк и разбор держит internal/taskform, здесь остаётся
// поиск записи по ID, штампы даты и автора и печать состояний. Ручная правка
// раздела при этом законна: команда страхует случаи, которые знает, а
// остальное человек дописывает сам по форме из TASKFORM.md.

// DecideParams это разобранные аргументы команды.
type DecideParams struct {
	UI                  uiDecisionParams
	SelectionReply      string
	SelectionRepeatOnly bool
	Selection           string
	Scenarios           bool
	Snapshot            string
	Given               string
	Said                string
	AnswerSet           bool
	ID                  string
	Name                string   // имя развилки, «ёлочки» вокруг него необязательны
	Ask                 string   // вопрос заведения
	Who                 string   // значение поля «решает» при заведении
	Hint                string   // рекомендация
	Tie                 string   // довод равенства вариантов вместо рекомендации
	Opts                []string // варианты ответа, кроме рекомендованного
	By                  string   // автор решения или передачи
	Text                string   // ответ с доводом либо причина передачи
	Leave               bool     // передать развилку исполнителю
	Open                bool     // печатать только открытые
	Chat                bool     // напечатать блок вопроса для реплики в чат
	Answer              string   // ответ человека на блок вопроса
	Now                 time.Time
	Commit              CommitOpts
}

// decideAuthors переводит значение --by в слово строки записи.
var decideAuthors = map[string]string{
	"человек":     taskform.ByHuman,
	"агент":       taskform.ByAgent,
	"исполнитель": taskform.ByExecutor,
}

// decideRecord ищет запись по ID так же, как её ищет `taskctl ask`: черновик
// накопителя, файл задачи или файл цели. Закрытая задача отказывает: её файл
// уехал в архив, и дописанная там развилка не встретит ни ворот, ни читателя.
func decideRecord(root, id string) (path, kind string, err error) {
	if !idRe.MatchString(id) {
		return "", "", fmt.Errorf("%q не похож на ID задачи", id)
	}
	if p := filepath.Join(root, draftRel(id)); exists(p) {
		return p, "черновик", nil
	}
	if p := taskFilePath(root, id); exists(p) {
		return p, "файл записи", nil
	}
	if got, _ := filepath.Glob(filepath.Join(root, "docs", "tasks", "archive", "*", id+".md")); len(got) > 0 {
		return "", "", fmt.Errorf("%s закрыта, её файл лежит в %s: развилки закрытой записи не правят, вопрос заводится новой строкой",
			id, filepath.Join("docs", "tasks", "archive"))
	}
	return "", "", fmt.Errorf("записи %s нет: жду черновик docs/tasks/drafts/%s.md либо файл docs/tasks/%s.md", id, id, id)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// decideName снимает с имени «ёлочки»: команду зовут и так, и так, а в файл
// имя едет одной формой.
func decideName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "«")
	s = strings.TrimSuffix(s, "»")
	return strings.TrimSpace(s)
}

// cmdDecide это боевой вход команды. Внешний мир писателя признака собирается
// лениво. Заводить его на каждую печать перечня значило бы звать git ради
// команды, которая только читает файл.
func cmdDecide(root string, p DecideParams) (string, error) {
	return runDecide(root, p, nil, os.Getenv)
}

func runDecide(root string, p DecideParams, d *askDeps, env func(string) string) (string, error) {
	if err := p.Commit.validate(); err != nil {
		return "", err
	}
	if p.Now.IsZero() {
		p.Now = time.Now()
	}
	if p.UI.active() {
		return runUIDecide(root, p)
	}
	path, kind, err := decideRecord(root, p.ID)
	if err != nil && p.SelectionRepeatOnly && p.Selection != "" && idRe.MatchString(p.ID) {
		archived, globErr := filepath.Glob(filepath.Join(root, "docs", "tasks", "archive", "*", p.ID+".md"))
		if globErr == nil && len(archived) == 1 {
			path, kind, err = archived[0], "архивная квитанция", nil
		}
	}
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	doc := string(data)
	orig := doc
	name := decideName(p.Name)
	note := ""
	// answered ставят только ветки ответа человека: --answer и решение
	// «--by человек». Снятие признака после разбора без этого признака
	// срабатывало и на --leave с --by человек, где развилка оставлена
	// исполнителю и вопрос человеку не отвечен (ревью DK-1204).
	answered := false
	scenarioAnswer := false
	if p.By == "человек" && !p.Leave {
		if f, ok := taskform.FindFork(doc, name); ok && f.Mode != "" {
			p.Answer = p.Text
			p.AnswerSet = true
			p.By = ""
		}
	}
	if (p.Given != "" || p.Said != "") && (!p.Scenarios || p.Ask == "") {
		return "", fmt.Errorf("--given и --said применяются при создании --scenarios --ask")
	}
	if p.Scenarios && p.Ask == "" {
		return "", fmt.Errorf("--scenarios применяется при создании --ask")
	}
	switch {
	case p.Selection != "":
		doc, note, err = decideSelection(doc, p)
		scenarioAnswer = true
		answered = doc != orig
	case p.Chat:
		doc, err = prepareScenarioChat(doc, p)
		if err != nil {
			return "", err
		}
		if doc != orig {
			if err := decideWrite(path, orig, doc); err != nil {
				return "", err
			}
		}
		if d == nil {
			live := liveDeps(root)
			d = &live
		}
		return decideChat(root, doc, p, *d, env)
	case p.AnswerSet || p.Answer != "":
		f, isScenario, ferr := scenarioAnswerFork(doc, p)
		if ferr != nil {
			return "", ferr
		}
		scenarioAnswer = isScenario
		if isScenario {
			doc, note, err = decideScenarioAnswer(doc, f, p)
		} else {
			doc, note, err = decideAnswer(doc, p)
		}
		answered = doc != orig
	case p.Ask != "":
		doc, err = decideAsk(doc, p)
	case len(p.Opts) > 0:
		doc, note, err = decideOption(doc, name, p)
	case p.Leave:
		doc, err = decideLeave(doc, name, p)
	case p.By != "":
		doc, err = decideClose(doc, name, p)
		answered = decideAuthors[p.By] == taskform.ByHuman
	default:
		if p.Snapshot != "" {
			return decideScenarioShow(doc, p)
		}
		if name != "" {
			if _, ok := taskform.FindFork(doc, name); !ok {
				return "", fmt.Errorf("развилки «%s» нет", name)
			}
		}
		return decideShow(doc, p), nil
	}
	if err != nil {
		return "", err
	}
	// Дописывание, где все варианты оказались дублями, файла не трогает.
	// Записать его тем же текстом мало: следом идёт коммит, а git на пустом
	// диффе падает вместо внятного «новых вариантов нет» (ревью DK-882).
	if scenarioAnswer && doc == orig {
		return note, nil
	}
	if len(p.Opts) > 0 && doc == orig {
		return fmt.Sprintf("%s (%s): %s", p.ID, kind, note), nil
	}
	var asks []wakeAskSnapshot
	if answered {
		asks, err = captureWakeAsks(root, p.ID)
		if err != nil {
			return "", fmt.Errorf("вопрос не прочитан: %w", err)
		}
	}
	if err := decideWrite(path, orig, doc); err != nil {
		return "", err
	}
	carrier := ""
	if p.Ask != "" && kind == "черновик" {
		carrier = decideDraftCarrier(root, p, doc, env)
	}
	// Ответ человека снимает признак ожидания того же захода, и снимает уже
	// после записи ответа в файл: снятый раньше записи признак будил бы
	// строку без ответа. Прежде признак снимали только панель и wake, а ответ
	// из окна или головой сессии оставлял его на месте, и плашка «Заход ждёт
	// ответа» стояла на решённой развилке до перезапуска захода (DK-1204).
	if answered {
		if err := dropWakeAsks(p.ID, asks); err != nil {
			note += "\nответ сохранён, изменившийся вопрос не снят: " + err.Error()
		} else if !scenarioAnswer {
			for _, ask := range asks {
				if ask.raw != nil {
					note += "\n" + askDroppedNote
					break
				}
			}
		}
	}
	rel, rerr := filepath.Rel(root, path)
	if rerr != nil {
		rel = path
	}
	tail, err := p.Commit.apply(root, []string{rel})
	if err != nil {
		return "", err
	}
	head := fmt.Sprintf("%s (%s): ", p.ID, kind)
	switch {
	case p.Selection != "", p.AnswerSet || p.Answer != "":
		if scenarioAnswer {
			return note + tail, nil
		}
		head = note + "\n"
		return head + decideShow(doc, DecideParams{ID: p.ID}) + tail, nil
	case p.Ask != "":
		head += fmt.Sprintf("развилка «%s» заведена, %s", decideName(p.Ask), decideWho(p.Who))
		if carrier != "" {
			head += "\n" + carrier
		}
	case len(p.Opts) > 0:
		head += note
	case p.Leave:
		head += fmt.Sprintf("развилка «%s» оставлена исполнителю", name)
	default:
		head += fmt.Sprintf("развилка «%s» решена", name) + note
	}
	return head + "\n" + decideShow(doc, DecideParams{ID: p.ID}) + tail, nil
}

// askDroppedNote это хвост ответа decide, когда ответ человека снял признак
// ожидания: без него снятие невидимо, и человек не отличил бы его от прежней
// дыры, где признак переживал ответ.
const askDroppedNote = "признак ожидания снят, плашка вопроса уйдёт на ближайшем круге опроса"

// decideWho поясняет в ответе, держит ли заведённая развилка старт: забытый
// ключ иначе виден только отказом ворот, а до него ещё надо дойти.
func decideWho(who string) string {
	if who == taskform.ForkExecutor {
		return "решает исполнитель, старта не держит"
	}
	return "решает человек, держит старт задачи"
}

// decideAsk заводит развилку. Вопрос без рекомендации отказывает (DK-974):
// первая голова DK-941 спросила человека тремя вариантами без рекомендации,
// верного среди них не было, и цель простояла ночь. Рекомендация с доводом
// это итог обхода развилки до вопроса, и заводить вопрос раньше него нечем.
// Честное равенство двух вариантов называется ключом --tie с доводом.
func decideAsk(doc string, p DecideParams) (string, error) {
	who := p.Who
	if who == "" {
		who = taskform.ForkHuman
	}
	if strings.TrimSpace(p.Text) == "" {
		return "", fmt.Errorf("у развилки нет вопроса: taskctl decide %s --ask «имя» \"вопрос\"", p.ID)
	}
	if strings.TrimSpace(p.Hint) == "" && strings.TrimSpace(p.Tie) == "" {
		return "", fmt.Errorf("у развилки «%s» нет рекомендации: сначала обход развилки (interview, «Обход до первого вопроса»), потом taskctl decide %s --ask «%s» --hint \"ответ, довод\" \"вопрос\"; равный счёт двух вариантов называется --tie \"довод равенства\" с двумя --option",
			decideName(p.Ask), p.ID, decideName(p.Ask))
	}
	spec := taskform.Fork{Name: decideName(p.Ask), Question: p.Text, Who: who, Hint: p.Hint, Tie: p.Tie, Options: p.Opts}
	if p.Scenarios {
		spec.Mode = taskform.ScenarioMode
		spec.NextID = 1
		for _, o := range p.Opts {
			sc, err := taskform.ParseScenario(o)
			if err != nil {
				return "", err
			}
			n, _ := taskform.ScenarioNumber(sc.ID)
			if n >= spec.NextID {
				next, err := taskform.NextScenarioNumber(n)
				if err != nil {
					return "", err
				}
				spec.NextID = next
			}
		}
	}
	updated, err := taskform.AddForkSpec(doc, spec)
	if err != nil {
		return "", err
	}
	if p.Given != "" {
		return decideScenarioGiven(updated, p)
	}
	return updated, nil
}

// decideOption дописывает варианты ответа к заведённой развилке. Вариантами
// перечень обзавёлся позже самой команды, и записи с вопросом, заведённым
// раньше, остались с одной рекомендацией: блок --chat печатал такой развилке
// один пункт, и выбирать человеку было не из чего. Повторное --ask тут не
// годится, занятое имя оно отбивает своим отказом. Дубль варианта не
// отбивает всю пачку, а называется в ответе: команду зовут списком ключей, и
// один повтор не повод терять остальные.
func decideOption(doc, name string, p DecideParams) (string, string, error) {
	f, ok := taskform.FindFork(doc, name)
	if !ok {
		return "", "", fmt.Errorf("развилки «%s» в перечне нет: завести её через --ask", name)
	}
	if f.Mode != "" {
		return decideScenarioOptions(doc, f, p)
	}
	if f.Decided() {
		return "", "", fmt.Errorf("развилка «%s» решена (%s %s), вариант ей уже не нужен: пересмотр это второе решение под той же головой", name, f.By, f.Date)
	}
	have := map[string]bool{}
	if h := strings.TrimSpace(f.Hint); h != "" {
		have[h] = true
	}
	for _, o := range f.Options {
		have[strings.TrimSpace(o)] = true
	}
	var added, skipped []string
	for _, o := range p.Opts {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if have[o] {
			skipped = append(skipped, o)
			continue
		}
		var err error
		if doc, err = taskform.AddForkOption(doc, name, o); err != nil {
			return "", "", err
		}
		have[o] = true
		added = append(added, o)
	}
	if len(added) == 0 && len(skipped) == 0 {
		return "", "", fmt.Errorf("у --option нет текста варианта: taskctl decide %s «%s» --option \"ответ\"", p.ID, name)
	}
	note := fmt.Sprintf("развилке «%s» дописано вариантов %d", name, len(added))
	if len(added) == 0 {
		note = fmt.Sprintf("развилке «%s» дописывать нечего", name)
	}
	if len(skipped) > 0 {
		note += fmt.Sprintf(", уже были в перечне %d (%s)", len(skipped), strings.Join(skipped, "; "))
	}
	return doc, note, nil
}

func decideClose(doc, name string, p DecideParams) (string, error) {
	by, ok := decideAuthors[p.By]
	if !ok {
		return "", fmt.Errorf("--by %q не из {человек, агент, исполнитель}", p.By)
	}
	if strings.TrimSpace(p.Text) == "" {
		return "", fmt.Errorf("у решения нет ответа: taskctl decide %s «%s» --by %s \"ответ и довод\"", p.ID, name, p.By)
	}
	if f, ok := taskform.FindFork(doc, name); ok && f.Mode != "" {
		return "", fmt.Errorf("список сценариев принимает человеческий ответ по --snapshot")
	}
	return taskform.AppendToFork(doc, name, taskform.ForkDecisionLine(by, p.Now.Format("2006-01-02"), p.Text))
}

// decideLeave передаёт развилку исполнителю: дописывает след и правит поле
// «решает». Одного следа мало, состояние читается полем, и запись без правки
// поля держала бы старт после передачи (LLD DK-552, решение 2).
func decideLeave(doc, name string, p DecideParams) (string, error) {
	by := taskform.ByAgent
	if p.By != "" {
		v, ok := decideAuthors[p.By]
		if !ok || v == taskform.ByExecutor {
			return "", fmt.Errorf("--by %q не из {человек, агент}: развилку оставляет тот, кто ставит задачу", p.By)
		}
		by = v
	}
	f, ok := taskform.FindFork(doc, name)
	if !ok {
		return "", fmt.Errorf("развилки «%s» в перечне нет: завести её через --ask", name)
	}
	if f.Mode != "" {
		return "", fmt.Errorf("список сценариев не передаётся исполнителю")
	}
	if f.Decided() {
		return "", fmt.Errorf("развилка «%s» уже решена (%s %s), оставлять нечего", name, f.By, f.Date)
	}
	doc = decideSetWho(doc, name, taskform.ForkExecutor)
	return taskform.AppendToFork(doc, name, taskform.ForkLeaveLine(by, p.Now.Format("2006-01-02"), p.Text))
}

// decideSetWho переписывает поле «решает» названной развилки. Строки нет,
// значит она встаёт первой подстрокой после целого вопроса: перенос вопроса
// отступом она не разрезает, а перечень, правленный руками, бывает и без
// поля, и передача обязана оставить его читаемым.
func decideSetWho(doc, name, who string) string {
	lines := strings.Split(doc, "\n")
	f, ok := taskform.FindFork(doc, name)
	if !ok {
		return doc
	}
	head := f.Line - 1
	for i := head + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "- решает:") {
			lines[i] = taskform.ForkWhoLine(who)
			return strings.Join(lines, "\n")
		}
		if t != "" && !strings.HasPrefix(lines[i], " ") {
			break
		}
	}
	end := head + 1
	for end < len(lines) && taskform.ForkContinuation(lines[end]) {
		end++
	}
	out := append([]string{}, lines[:end]...)
	out = append(out, taskform.ForkWhoLine(who))
	out = append(out, lines[end:]...)
	return strings.Join(out, "\n")
}

// decideShow печатает перечень с состояниями. Пустой перечень говорит об этом
// прямо: молчание неотличимо от «команда не нашла раздел».
func decideShow(doc string, p DecideParams) string {
	forks := taskform.ParseForks(doc)
	if p.Open {
		ordered := make([]taskform.Fork, 0, len(forks))
		for _, f := range forks {
			if f.Mode != "" {
				ordered = append(ordered, f)
			}
		}
		for _, f := range forks {
			if f.Mode == "" {
				ordered = append(ordered, f)
			}
		}
		forks = ordered
	}
	var out []string
	for _, f := range forks {
		if p.Name != "" && f.Name != decideName(p.Name) {
			continue
		}
		if p.Open && f.Decided() && f.Mode == "" {
			continue
		}
		line := fmt.Sprintf("- «%s» (%s): %s", f.Name, decideState(f), f.Question)
		if f.Hint != "" {
			line += "\n  рекомендация: " + f.Hint
		}
		if f.Tie != "" {
			line += "\n  равенство: " + f.Tie
		}
		for _, o := range f.Options {
			line += "\n  вариант: " + o
		}
		if f.Mode != "" {
			if f.Decided() {
				line += "\n  выбрано: " + f.Answer
			} else if f.Reconsidered {
				line += "\n  прежний состав отменён; требуется пересмотр границ"
			} else {
				line += "\n  выбор ещё не сделан"
			}
			line += "\n  " + scenarioRecheckNote
		}
		if f.Review != "" {
			line += "\n  " + f.Review
		}
		if f.By != "" && f.Answer != "" && !(f.Mode != "" && f.Reconsidered) {
			line += fmt.Sprintf("\n  решено %s %s: %s", f.By, f.Date, f.Answer)
		}
		if p.Name != "" {
			for _, sub := range f.Sub {
				if strings.HasPrefix(sub, "решено ") || strings.HasPrefix(sub, "пересмотр ") || strings.HasPrefix(sub, "снимок: ") || strings.HasPrefix(sub, "ответ: ") {
					line += "\n  история: " + sub
				}
			}
		}
		out = append(out, line)
	}
	if len(out) == 0 {
		if p.Open {
			return "открытых развилок нет"
		}
		return "перечень развилок пуст"
	}
	return strings.Join(out, "\n")
}

// decideState называет состояние словом, а у открытой человеческой добавляет,
// что она держит старт: ровно это увидит тот, кому откажут ворота.
func decideState(f taskform.Fork) string {
	switch f.State() {
	case taskform.StateReview:
		return taskform.StateReview
	case taskform.StateDecided:
		return taskform.StateDecided
	case taskform.StateLeft:
		return "оставлена исполнителю"
	default:
		return "открыта, держит старт"
	}
}

// decideGoalForks печатает открытые развилки файла цели, на который ссылается
// новая строка (LLD DK-552, решение 2): условие родителя доезжает до наследной
// строки руками того, кто её заводит, и молчать об этом нельзя. Ссылка едет из
// ячейки в виде «[tasks/DK-565.md](tasks/DK-565.md)», путь считается от docs/.
func decideGoalForks(root, link string) string {
	m := linkRe.FindStringSubmatch(link)
	if m == nil {
		return ""
	}
	target := strings.TrimSpace(m[1])
	if strings.Contains(target, "://") || !strings.HasSuffix(target, ".md") {
		return ""
	}
	if !strings.HasPrefix(target, "docs/") {
		target = filepath.Join("docs", target)
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(target)))
	if err != nil {
		return ""
	}
	var open []taskform.Fork
	for _, f := range taskform.ParseForks(string(data)) {
		if !f.Decided() {
			open = append(open, f)
		}
	}
	if len(open) == 0 {
		return ""
	}
	out := []string{fmt.Sprintf("\nоткрытые развилки цели (%s), перенести касающиеся новой строки командой decide --ask:", target)}
	for _, f := range open {
		out = append(out, fmt.Sprintf("- «%s» (%s): %s", f.Name, decideState(f), f.Question))
	}
	return strings.Join(out, "\n")
}
