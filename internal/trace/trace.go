// Package trace держит словарь следов этапа (LLD DK-972, решение 6). Слово
// называет материал, который остаётся после этапа, и у каждого слова один
// проверяющий: он читает то же, что читали ворота до словаря, и печатает,
// чего не хватает. Проверяющие переехали сюда из кода ворот taskctl и
// shipctl, ворота зовут их отсюда, а этап плана спрашивает след словом из
// шаблона.
package trace

import (
	"strings"

	"github.com/dronrider/devkit/internal/trace/words"
)

// Имена следов сохраняем для потребителей пакета trace.
const (
	StagePrefix   = words.StagePrefix
	WordTests     = words.WordTests
	WordRegcheck  = words.WordRegcheck
	WordStand     = words.WordStand
	WordScenario  = words.WordScenario
	WordRehearsal = words.WordRehearsal
	WordReview    = words.WordReview
	WordMerged    = words.WordMerged
	WordPush      = words.WordPush
	WordDeploy    = words.WordDeploy
	WordVerify    = words.WordVerify
	WordWord      = words.WordWord
)

// Words перечисляет слова словаря для отказа с перечнем.
func Words() []string { return words.Words() }

// Known проверяет слово по тому же словарю, что и шаблоны плана.
func Known(word string) bool { return words.Known(word) }

// StageWord собирает слово семейства stage по виду этапа.
func StageWord(kind string) string { return StagePrefix + kind }

// StageKind достаёт вид этапа из слова семейства stage, пустая строка у
// остальных слов.
func StageKind(word string) string {
	return strings.TrimPrefix(word, StagePrefix)
}

// TaskBound отвечает, живёт ли след в файле задачи или её записи этапов: у
// сессии без задачи его неоткуда читать, и plan done закрывает такой этап
// словом. Дерево и git проверяются как у задачи.
func TaskBound(word string) bool {
	switch word {
	case WordStand, WordScenario, WordRehearsal, WordVerify:
		return true
	}
	return strings.HasPrefix(word, StagePrefix)
}
