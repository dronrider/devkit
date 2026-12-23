package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/plans"
)

// Суффикс заголовка «[план: <имя>]» называет шаблон плана строки явно, минуя
// выбор по типу (LLD DK-972, решение 4): режим POC стоит суффиксом у строки
// любого типа. Ставит и снимает его команда plan, разбор живёт в dep.go рядом
// с остальными хвостами заголовка.

// PlanParams это аргументы команды plan.
type PlanParams struct {
	Name    string
	Off     bool
	Revise  string
	Restore string
	Commit  CommitOpts
}

// planSetLoad читает набор шаблонов обоих слоёв от корня доски.
func planSetLoad(root string) (*plans.Set, error) {
	home, _ := os.UserHomeDir()
	return plans.Load(plans.KitDir(root, home), plans.ProjectDir(root))
}

// planNameOf достаёт имя из разобранного хвоста « [план: имя]».
func planNameOf(planSuf string) string {
	m := planSufRe.FindStringSubmatch(planSuf)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func selectTaskTemplate(root string, row *Row, name string) (*plans.Template, error) {
	set, err := planSetLoad(root)
	if err != nil {
		return nil, err
	}
	tpl, err := set.Select(row.Type, name)
	if err != nil {
		return nil, err
	}
	if tpl == nil {
		return nil, fmt.Errorf("%s: нет шаблона плана для типа %s; проверьте набор командой agentctl plan templates", row.ID, row.Type)
	}
	return tpl, nil
}

func taskPlanName(row *Row) string {
	_, _, _, _, planSuf, _, _, _, _, _, _ := splitTitle(row.Title)
	return planNameOf(planSuf)
}

func templateOf(root string, row *Row) (*plans.Template, *plans.Snapshot, error) {
	snapshot, err := plans.ReadTask(root, row.ID)
	if err != nil {
		return nil, nil, err
	}
	if snapshot != nil {
		tpl := snapshot.Current().Template
		return &tpl, snapshot, nil
	}
	set, err := planSetLoad(root)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: шаблон плана не прочитан: %w", row.ID, err)
	}
	tpl, err := set.Select(row.Type, taskPlanName(row))
	return tpl, nil, err
}

// cmdPlan меняет выбор шаблона до старта и записывает явные поправки к
// сохранённому плану. Имя шаблона проверяется при записи, иначе исполнитель
// обнаружит неверное имя уже при сборке плана сессии.
func cmdPlan(root, id string, p PlanParams) (string, error) {
	if err := p.Commit.validate(); err != nil {
		return "", err
	}
	if err := boardGuard(root, "plan"); err != nil {
		return "", err
	}
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	row := b.find(id)
	if row == nil {
		return "", fmt.Errorf("%s нет на доске", id)
	}
	if p.Revise != "" && p.Restore != "" {
		return "", fmt.Errorf("--restore нельзя сочетать с --revise")
	}
	if p.Revise != "" || p.Restore != "" {
		return reviseTaskPlan(root, row, p)
	}
	snapshot, err := plans.ReadTask(root, id)
	if err != nil {
		return "", err
	}
	if snapshot != nil {
		return "", fmt.Errorf("%s: план уже сохранён; поправка пишется командой taskctl plan %s [<имя>] --revise \"<причина>\"", id, id)
	}
	base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf := splitTitle(row.Title)
	if p.Off {
		if planSuf == "" {
			return "", fmt.Errorf("%s и так без шаблона плана", id)
		}
		planSuf = ""
	} else {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return "", fmt.Errorf("имя шаблона обязательно: plan %s <имя> из agentctl plan templates либо --off", id)
		}
		if strings.ContainsAny(name, "[]") {
			return "", fmt.Errorf("имя шаблона %q не годится: скобок в нём быть не должно", name)
		}
		set, err := planSetLoad(root)
		if err != nil {
			return "", err
		}
		if _, ok := set.Get(name); !ok {
			return "", fmt.Errorf("шаблона %q в наборе нет, есть %s", name, strings.Join(set.Names, ", "))
		}
		if planNameOf(planSuf) == name {
			return fmt.Sprintf("%s: уже собирает план из шаблона %s", id, name), nil
		}
		planSuf = " [план: " + name + "]"
	}
	row.Title = joinTitle(base, deps, debtSuf, armSuf, planSuf, assignSuf, dueSuf, controlSuf, acceptSuf, failSuf, blockSuf)
	b.updateLine(row.LineIdx, formatRow(row))
	if err := b.Save(); err != nil {
		return "", err
	}
	tail, err := p.Commit.apply(root, []string{filepath.Join("docs", "TASKS.md")})
	if err != nil {
		return "", err
	}
	if p.Off {
		return fmt.Sprintf("%s: шаблон плана снят, план собирается по типу строки%s", id, tail), nil
	}
	return fmt.Sprintf("%s: план собирается из шаблона %s%s", id, planNameOf(planSuf), tail), nil
}

// lintPlanNames ловит суффикс с именем, которого в наборе нет: шаблон могли
// переименовать или убрать, а строка продолжает называть его, и исполнитель
// узнаёт об этом отказом plan set вместо находки линта.
func lintPlanNames(root string, b *Board, bp string) []string {
	var withSuffix []*Row
	for _, r := range b.Rows {
		if _, _, _, _, planSuf, _, _, _, _, _, _ := splitTitle(r.Title); planSuf != "" {
			withSuffix = append(withSuffix, r)
		}
	}
	if len(withSuffix) == 0 {
		return nil
	}
	set, err := planSetLoad(root)
	if err != nil || len(set.Names) == 0 {
		// Набора не видно вовсе: сверять нечем, и шуметь на каждую строку
		// линт не будет.
		return nil
	}
	var finds []string
	for _, r := range withSuffix {
		snapshot, err := plans.ReadTask(root, r.ID)
		if err != nil {
			finds = append(finds, err.Error())
			continue
		}
		if snapshot != nil {
			continue
		}
		_, _, _, _, planSuf, _, _, _, _, _, _ := splitTitle(r.Title)
		name := planNameOf(planSuf)
		if _, ok := set.Get(name); ok {
			continue
		}
		finds = append(finds, fmt.Sprintf("%s:%d: %s: суффикс [план: %s] называет шаблон, которого в наборе нет (есть %s): поправить taskctl plan %s <имя> либо снять --off",
			bp, r.LineIdx+1, r.ID, name, strings.Join(set.Names, ", "), r.ID))
	}
	return finds
}
