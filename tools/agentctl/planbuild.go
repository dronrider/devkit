package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dronrider/devkit/internal/accept"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/sessions"
	"github.com/dronrider/devkit/internal/trace"
)

// Сборка плана из шаблона (LLD DK-972, решения 4, 5 и 8): три пути к шаблону,
// слот для своих пунктов агента и след, который спрашивает done. Формат файла
// и адресация плана лежат в plan.go, набор шаблонов печатает plantpl.go.

// planNoTemplate это шапка плана, собранного из одних своих пунктов: шаблон не
// выбран ни флагом, ни задачей, и слово в шапке честнее пустого, его же
// печатает дашборд рядом с кольцом.
const planNoTemplate = "без шаблона"

// planSufRe разбирает суффикс заголовка строки «[план: <имя>]»: он называет
// шаблон плана явно, минуя выбор по типу. Разбор тот же, что у planSufRe в
// taskctl dep.go, ставит и снимает суффикс taskctl plan.
var planSufRe = regexp.MustCompile(`\s*\[план: ([^\]]+)\]\s*$`)

// planTailRe снимает хвосты «[провал: ...]» и «[блок: ...]», стоящие в
// заголовке позже плана и не пускающие якорную регулярку к суффиксу.
var planTailRe = regexp.MustCompile(`\s*\[(?:провал|блок): [^|\[]*\]\s*$`)

// planSuffix читает имя шаблона из заголовка строки. Хвосты снимаются с конца
// тем же порядком, что и в splitTitle taskctl, чтобы суффикс, стоящий перед
// приёмкой и провалом, находился при любом наборе хвостов.
func planSuffix(title string) string {
	rest := title
	for {
		m := planTailRe.FindString(rest)
		if m == "" {
			break
		}
		rest = rest[:len(rest)-len(m)]
	}
	if m := accept.SufRe.FindString(rest); m != "" {
		rest = rest[:len(rest)-len(m)]
	}
	if m := planSufRe.FindStringSubmatch(rest); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// planTask называет задачу доски, к которой относится план: её несёт метка
// субагента (<ID>-<роль>) либо запись реестра чатов самой сессии (DK-430).
// Пустая строка значит сессию без задачи. Задачу из метки узнаёт строка доски:
// метка начинается с ID задачи, и перебор строк надёжнее разбора метки на
// части. Имени tmux-сессии реестр хозяина тоже знает: план по нему пишут
// сессии без собственного ID (DK-269).
func planTask(start, home string, a planAddr) string {
	if a.label != "" {
		if root, err := findRoot(start); err == nil {
			if rows, err := loadRows(plans.BoardRoot(root)); err == nil {
				for _, r := range rows {
					if a.label == r.ID || strings.HasPrefix(a.label, r.ID+"-") {
						return r.ID
					}
				}
			}
		}
	}
	if a.sid == "" {
		return ""
	}
	binds := sessions.Load(home)
	if rec, ok := binds[a.sid]; ok {
		return rec.Task
	}
	if a.tmux {
		if sid := sessions.TmuxOwnerSince(sessions.LoadAll(home), a.sid, ""); sid != "" {
			return binds[sid].Task
		}
	}
	return ""
}

// planChoose uses the saved task plan first. Before capture, --template takes
// precedence over the task's suffix and type. A session can also work without
// a template.
func planChoose(start, tplName, task string) (string, *plans.Template, error) {
	if task != "" {
		if root, err := findRoot(start); err == nil {
			snapshot, err := plans.ReadTask(root, task)
			if err != nil {
				return "", nil, err
			}
			if snapshot != nil {
				tpl := snapshot.Current().Template
				if tplName != "" && tplName != tpl.Name {
					return "", nil, fmt.Errorf("%s: сохранён шаблон %q; поправка пишется командой taskctl plan %s %s --revise \"<причина>\"", task, tpl.Name, task, tplName)
				}
				return tpl.Name, &tpl, nil
			}
		}
	}
	if tplName != "" {
		set, err := planLoadSet(start)
		if err != nil {
			return "", nil, err
		}
		tpl, err := set.Select("", tplName)
		return tplName, tpl, err
	}
	if task == "" {
		return planNoTemplate, nil, nil
	}
	root, err := findRoot(start)
	if err != nil {
		return planNoTemplate, nil, nil
	}
	rows, err := loadRows(root)
	if err != nil {
		return planNoTemplate, nil, nil
	}
	row := rowOf(rows, task)
	if row == nil {
		return planNoTemplate, nil, nil
	}
	set, err := planLoadSet(start)
	if err != nil {
		return "", nil, err
	}
	name := planSuffix(row.Title)
	tpl, err := set.Select(row.Type, name)
	if err != nil {
		return "", nil, fmt.Errorf("у %s стоит суффикс [план: %s]: %w; снять суффикс командой taskctl plan %s --off либо добавить шаблон в набор", task, name, err, task)
	}
	if tpl == nil {
		return planNoTemplate, nil, nil
	}
	return tpl.Name, tpl, nil
}

// planAssemble собирает план из шаблона (решение 5): этапы стоят порядком
// файла, свои пункты агента ложатся на место этапа-слота и наследуют его след.
// Строка, совпавшая с именем этапа, считается этим этапом и не удваивается:
// агент, печатающий план целиком, не плодит дубли. Этап с условием по путям
// стоит с хвостом «при правке <маска>» (решение 8). Пустой набор своих
// пунктов оставляет слот одним пунктом с именем этапа.
func planAssemble(t *plans.Template, own []planItem) []planItem {
	stageText := func(s plans.Stage) string {
		if len(s.Paths) > 0 {
			return s.Title + " при правке " + strings.Join(s.Paths, ", ")
		}
		return s.Title
	}
	dup := make([]bool, len(own))
	for i, o := range own {
		for _, s := range t.Stages {
			if planSame(o.Text, s.Title) || planSame(o.Text, stageText(s)) {
				dup[i] = true
				break
			}
		}
	}
	var out []planItem
	for _, s := range t.Stages {
		item := planItem{Text: stageText(s), State: "pending", Stage: s.Key, Trace: s.Trace, StageProof: stageProof(s)}
		if !s.Slot {
			out = append(out, item)
			continue
		}
		placed := false
		for i := range own {
			if dup[i] {
				continue
			}
			placed = true
			placedItem := item
			placedItem.Text = own[i].Text
			out = append(out, placedItem)
		}
		if !placed {
			out = append(out, item)
		}
	}
	return out
}

func stageProof(stage plans.Stage) string {
	data, _ := json.Marshal(stage)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// planDoneTrace закрывает пункт плана по следу: этап со следом проходит done
// только при следе, след, живущий в файле задачи, у сессии без задачи
// закрывается словом с печатью об этом, а этап без следа называется «на слове
// агента» (решения 4 и 6). Этап с условием по путям, которого дифф ветки не
// задел, закрывается словами «не потребовался» (решение 8). Если условия
// сохранённого этапа изменились, сначала нужно обновить план сессии.
func planDoneTrace(plan *planFile, idx int, start, home string, a planAddr) (string, error) {
	it := plan.Items[idx]
	if it.Trace == "" && it.Stage == "" {
		plan.Items[idx].State = "completed"
		return "", nil
	}
	var c trace.Ctx
	var paths []string
	var saved bool
	if err := planBoardRead(start, func() error {
		var snapshot *plans.Snapshot
		var err error
		c, snapshot, err = planTraceCtx(start, home, a)
		if err != nil || it.Stage == "" {
			return err
		}
		if snapshot != nil {
			st, ok := snapshot.Current().Template.Stage(it.Stage)
			if !ok || it.Trace != st.Trace || it.StageProof != stageProof(st) {
				return fmt.Errorf("%s: этап [%s] изменился; обновите план сессии командой agentctl plan set", c.ID, it.Stage)
			}
			saved = true
			return nil
		}
		_, tpl, err := planChoose(start, "", c.ID)
		if err != nil {
			return err
		}
		if tpl != nil {
			if st, ok := tpl.Stage(it.Stage); ok {
				paths = st.Paths
			}
		}
		return nil
	}); err != nil {
		return "", err
	}
	if saved {
		note, err := savedStepNote(c.Root, c.ID, it.Stage)
		if err != nil {
			return "", err
		}
		plan.Items[idx].State = "completed"
		return note, nil
	}
	note := ""
	if len(paths) > 0 {
		if touched, known := trace.PathsTouched(c.Root, c.Main, c.Branch, paths); known && !touched {
			note = fmt.Sprintf("%s: не потребовался, дифф ветки маску %s не задел", it.Text, strings.Join(paths, ", "))
		}
	}
	if note == "" {
		switch v, why := trace.Check(it.Trace, c); v {
		case trace.Have:
		case trace.ByWord:
			note = it.Text + ": " + why
		default:
			return "", fmt.Errorf("этап «%s» не закрыт: %s", it.Text, why)
		}
	}
	plan.Items[idx].State = "completed"
	return note, nil
}

func planBoardRead(start string, read func() error) error {
	root, err := findRoot(start)
	if err != nil {
		return read()
	}
	lock, err := drafttx.AcquireRead(plans.BoardRoot(root))
	if err != nil {
		return err
	}
	defer lock.Close()
	return read()
}

// planTraceCtx собирает контекст следов для done: дерево, где идёт работа,
// задача сессии, если она есть, и её строка доски. Ворота доски собирают тот
// же контекст своим кодом (DK-1144), плану хватает лёгкой сборки: без дерева
// и без git проверяющие читаются так же, как у ворот вне git, а не молчат.
func planTraceCtx(start, home string, a planAddr) (trace.Ctx, *plans.Snapshot, error) {
	c := trace.Ctx{Again: "этап"}
	root, err := planTraceRoot(start)
	if err != nil {
		return c, nil, nil
	}
	c.Root, c.LogRoot = root, root
	c.Main = trace.GitMainBranch(root)
	id := planTask(start, home, a)
	if id == "" {
		// Без задачи следы читаются по дереву, как у задачи (решение 6):
		// веткой работы считается ветка текущего дерева, а review проверяется
		// git-заметкой на HEAD.
		if br := trace.CurrentBranch(root); br != "" {
			c.Branch = br
			c.DocsBranch = planDocsOnly(root, c.Main, c.Branch)
		}
		return c, nil, nil
	}
	c.ID = id
	if data, err := os.ReadFile(filepath.Join(root, "docs", "tasks", id+".md")); err == nil {
		c.Doc = string(data)
	}
	c.Branch, _ = trace.UnmergedTaskBranch(root, id)
	c.DocsBranch = planDocsOnly(root, c.Main, c.Branch)
	if rows, err := loadRows(plans.BoardRoot(root)); err == nil {
		if r := rowOf(rows, id); r != nil {
			c.TaskType = r.Type
			c.Accept = accept.KindOf(r.Title)
		}
	}
	snapshot, err := plans.ReadTask(root, id)
	if err != nil {
		return c, nil, err
	}
	if snapshot != nil {
		c.TaskType = snapshot.TaskType
		if c.Accept == "" {
			c.Accept = snapshot.Accept
		}
	}
	return c, snapshot, nil
}

// planTraceRoot называет дерево, по которому plan done спрашивает следы.
// Первым делом это доска, как у остальных команд, а без доски вверх берётся
// корень git: беззадачная сессия живёт и в репозитории без доски (решение 6),
// и следы там читаются по дереву, а не по каталогу, откуда позвали команду.
func planTraceRoot(start string) (string, error) {
	root, err := findRoot(start)
	if err == nil {
		return root, nil
	}
	cmd := exec.Command("git", "-C", start, "rev-parse", "--show-toplevel")
	cmd.Dir = start
	out, gerr := cmd.Output()
	if gerr != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// planDocsOnly говорит, трогает ли дифф ветки одни тексты docs/: бескодовая
// правка не просит тестов, и проверяющий tests это знает.
func planDocsOnly(root, main, branch string) bool {
	if main == "" || branch == "" {
		return false
	}
	cmd := exec.Command("git", "-C", root, "diff", "--name-only", main+"..."+branch)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f = strings.TrimSpace(f)
		if f != "" && !strings.HasPrefix(f, "docs/") {
			return false
		}
	}
	return true
}
