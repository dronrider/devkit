// Package words задаёт общий словарь следов для чтения плана
// и проверки этапов. Чтение плана не зависит от самих проверок.
package words

import (
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/stage"
)

// Слова словаря. Семейство stage:<вид> берёт вид из словаря этапов
// internal/stage, отдельного перечня для него нет.
const (
	StagePrefix = "stage:"

	WordTests     = "tests"
	WordRegcheck  = "regcheck"
	WordStand     = "stand"
	WordScenario  = "scenario"
	WordRehearsal = "rehearsal"
	WordReview    = "review"
	WordMerged    = "merged"
	WordPush      = "pushed"
	WordDeploy    = "deployed"
	WordVerify    = "verify"
	// WordWord это этап без следа: он закрывается на слове агента, и «слово»
	// здесь не изъятие, а честная надпись о том, что проверить этап нечем.
	WordWord = "слово"
)

// words это слова словаря вне семейства stage.
var words = []string{WordTests, WordRegcheck, WordStand, WordScenario,
	WordRehearsal, WordReview, WordMerged, WordVerify, WordWord, WordPush, WordDeploy}

// Words перечисляет слова словаря для отказа с перечнем.
func Words() []string {
	return append([]string(nil), words...)
}

// Known отвечает, есть ли слово в словаре. Вид у stage:<вид> сверяется со
// словарём этапов: незнакомое слово в trace шаблона это опечатка, и этап с ней
// выглядел бы закрытым, хотя проверяющего у слова нет.
func Known(word string) bool {
	if strings.HasPrefix(word, StagePrefix) {
		return stage.Known(strings.TrimPrefix(word, StagePrefix))
	}
	return slices.Contains(words, word)
}
