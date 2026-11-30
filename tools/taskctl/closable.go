package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/trace"
)

// Вопрос «кого из Check вправе закрыть автоматика» задаёт тик сторожка
// (tools/devkitctl/watch.py): сессия, слившая и прогнавшая задачу, кончается
// раньше закрытия, и агентская строка стоит в Check до следующей живой сессии,
// хотя человеку в ней делать нечего. Ответ считается тут, а не в самом тике:
// вид приёмки, форма файла задачи и ворота закрытия живут у taskctl, и вторая
// копия этих правил в питоне разошлась бы с первой на первой же правке, а
// разошедшаяся копия закрывает чужую строку и пушит это в origin.

// closableRow это строка Check, готовая к закрытию автоматикой, вместе с
// причиной отказа для остальных: список печатается машине, причины человеку,
// который спросил «а почему моя строка стоит».
type closableRow struct {
	ID     string
	Reason string // пусто значит «закрывать можно»
}

// closable отбирает строки Check по четырём условиям: секция, вид приёмки
// agent, отсутствие непроверенного выката (та же сверка, что у ворот close,
// и слияние одной документации выкатом не считается) и непустой раздел
// «Проверка» в файле задачи. Три последних условия это уже стоящие рубежи
// (LLD DK-292, решение 4 и LLD DK-400, решение 7), собранные в один вердикт.
//
// Файла задачи нет значит закрывать нельзя, и тут вердикт строже ворот close:
// те пропускают безфайловую задачу молча (сценарий живёт в другом документе),
// а автоматике нечего читать, и молчаливое закрытие вслепую хуже строки,
// дождавшейся живой сессии.
func closable(root string, b *Board) ([]closableRow, error) {
	var out []closableRow
	for _, r := range b.Sects[SectCheck].Rows {
		if kind := acceptOf(r.Title); kind != acceptAgent {
			out = append(out, closableRow{r.ID, "вид приёмки " + kind + ": приёмка за человеком"})
			continue
		}
		if _, _, _, _, _, _, _, _, _, failSuf, _ := splitTitle(r.Title); failSuf != "" {
			out = append(out, closableRow{r.ID, "непогашенный провал проверки: сначала чинится прод"})
			continue
		}
		data, err := os.ReadFile(taskFilePath(root, r.ID))
		if err != nil {
			out = append(out, closableRow{r.ID, "файла задачи нет: закрывать вслепую нечем"})
			continue
		}
		var unchecked bool
		if err := cliReadOutside(root, func() error { unchecked = uncheckedDeploy(root, data); return nil }); err != nil {
			return nil, err
		}
		if unchecked {
			out = append(out, closableRow{r.ID, "отметки smoke на последний выкат нет: сценарий после выката не прогнан"})
			continue
		}
		if text, found, _ := verificationSection(root, r.ID); !found || strings.TrimSpace(text) == "" {
			out = append(out, closableRow{r.ID, "раздел «Проверка» пуст: вывода прогона в файле задачи нет"})
			continue
		}
		if taskform.DebtHeld(string(data)) {
			out = append(out, closableRow{r.ID, "после сдачи в Check остался разбор долга по board-debt"})
			continue
		}
		var verifyErr error
		if err := cliReadOutside(root, func() error {
			verifyErr = trace.VerifyCloseRun(root, r.ID, acceptAgent, string(data))
			return nil
		}); err != nil {
			return nil, err
		}
		if verifyErr != nil {
			out = append(out, closableRow{r.ID, strings.TrimPrefix(verifyErr.Error(), r.ID+": ")})
			continue
		}
		// Этапы закрытия сверх встроенных троих держат автозакрытие тем же
		// воротом, что и ручной close: добавленный организацией этап с
		// gate = close не обходится тиком стороной (DK-1144).
		if reason := closeTemplateLack(root, r); reason != "" {
			out = append(out, closableRow{r.ID, reason})
			continue
		}
		out = append(out, closableRow{ID: r.ID})
	}
	return out, nil
}

// closeTemplateLack спрашивает этапы шаблона закрытия сверх встроенных троих:
// сценарий, обкатка и проверка уже спросили своё выше, а след этапа с другой
// работой (trace вне словаря троих) здесь неоткуда взять, и ворота считают
// его непройденным тем же обходом, что у ручного close (DK-1144). Пустая
// строка значит, держать нечего.
func closeTemplateLack(root string, r *Row) string {
	tpl, ok := templateOf(root, r)
	if !ok {
		return ""
	}
	lack := ""
	if err := cliReadOutside(root, func() error {
		c := gateCtx(root, r, taskDocOf(root, r.ID), trace.GateClose, "закрытие")
		for _, st := range gateStages(tpl, trace.GateClose, r, c) {
			switch st.Trace {
			case "", trace.WordScenario, trace.WordRehearsal, trace.WordVerify:
				continue
			}
			if v, why := trace.Check(st.Trace, c); v == trace.Lack {
				lack = fmt.Sprintf("этап «%s» без следа (шаблон %s): %s", st.Title, tpl.Name, why)
				return nil
			}
		}
		return nil
	}); err != nil {
		return err.Error()
	}
	return lack
}

// cmdClosable печатает готовых к закрытию по одному ID в строке, а отказы
// уводит под строку «отказано:». Формат тут контракт с тиком сторожка: тот
// берёт строки до первого отказа и зовёт по каждой `taskctl close`, поэтому
// голый ID в начале вывода значит «закрывать можно», и никакой прозы над ним
// не встаёт.
func cmdClosable(root string) (string, error) {
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	rows, err := closable(root, b)
	if err != nil {
		return "", err
	}
	var ready, refused []string
	for _, r := range rows {
		if r.Reason == "" {
			ready = append(ready, r.ID)
		} else {
			refused = append(refused, "  "+r.ID+": "+r.Reason)
		}
	}
	var out []string
	out = append(out, ready...)
	if len(ready) == 0 {
		out = append(out, "закрывать автоматике нечего")
	}
	if len(refused) > 0 {
		out = append(out, "отказано:")
		out = append(out, refused...)
	}
	return strings.Join(out, "\n"), nil
}
