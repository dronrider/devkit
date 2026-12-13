package main

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/uigate"
)

const fixtureRankReasons = "- Серьёзность 0: работа продолжается.\n- Ценность 1: касается одного сценария.\n- Неопределённость 1: место правки известно.\n- Поправка на баг 0: новая работа.\n- Рычаг 1: убирает повторный разбор.\n"
const fixtureTaskBody = "\n## Что происходит\n\nТестовый запуск обнаружил пропуск проверки.\n\n## Чего хотим\n\nПроверка выполняется до записи.\n\n## DoD\n\n- Неполная запись отклоняется.\n\n## Ранг\n\n`0+1+1+0+1 = 3`, P3.\n\n" + fixtureRankReasons
const fixtureNoUI = "\n## Проектирование UI\n\n```json\n{\"version\":1,\"role\":\"none\",\"reason\":\"Меняется журнал\",\"verification\":\"Сравнить журнал\"}\n```\n"

func fixtureUIConsent(id string) string {
	const section = "\n## Проектирование UI\n\n```json\n{\"version\":1,\"role\":\"implementation\",\"basis\":\"design\",\"consent_task\":\"TASK\",\"subject\":{\"summary\":\"Меню\",\"scenarios\":{\"s\":\"открытие меню\"},\"elements\":{\"e\":\"пункт меню\"},\"constraints\":{\"c\":\"сохранить остальные пункты\"},\"consumers\":{\"c\":\"пользователь\"},\"changes\":{\"c\":\"добавить пункт\"}}}\n```\n"
	return strings.Replace(section, "TASK", id, 1)
}

func fixtureAddBody(t *testing.T, root, id string) string {
	t.Helper()
	if id != "" {
		if _, err := os.Stat(draftPath(root, id)); err == nil {
			return ""
		}
	}
	if _, err := os.Stat(taskFileAbs(root, id)); id != "" && err == nil {
		return taskFileAbs(root, id)
	}
	p := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(p, []byte(fixtureTaskBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAddBodyFileKeepsDescription(t *testing.T) {
	for _, stdin := range []bool{false, true} {
		t.Run(map[bool]string{false: "файл", true: "stdin"}[stdin], func(t *testing.T) {
			root := setup(t)
			body := strings.Replace(fixtureTaskBody, "`0+1+1+0+1 = 3`, P3.\n\n", "", 1)
			body += "\n## Контекст\n\nУсловие: публикацию подтверждает человек.\n\n```markdown\n## DoD\nпример чужой карточки\n```\n"
			source := filepath.Join(t.TempDir(), "body.md")
			if err := os.WriteFile(source, []byte("# Старый заголовок\n"+body), 0o644); err != nil {
				t.Fatal(err)
			}
			if stdin {
				f, err := os.Open(source)
				if err != nil {
					t.Fatal(err)
				}
				original := os.Stdin
				os.Stdin = f
				t.Cleanup(func() { os.Stdin = original; f.Close() })
				source = "-"
			}
			_, err := cmdAdd(root, AddParams{Title: "Готовая постановка", Type: "task", Rank: "25+4+2+0+2", Accept: "agent", BodyFile: source})
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(taskFileAbs(root, "XR-008"))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"# XR-008: Готовая постановка", "`25+4+2+0+2 = 33`, P2.", "Условие: публикацию подтверждает человек.", "```markdown\n## DoD\nпример чужой карточки\n```"} {
				if !strings.Contains(string(data), want) {
					t.Errorf("нет %q: %s", want, data)
				}
			}
			if strings.Contains(string(data), "Старый заголовок") {
				t.Fatal("H1 не обновлён")
			}
		})
	}
}

func TestAddIgnoresCommentedSections(t *testing.T) {
	for _, promote := range []bool{false, true} {
		t.Run(map[bool]string{false: "прямо", true: "черновик"}[promote], func(t *testing.T) {
			root := setup(t)
			hidden := "<!--\n## Ранг\nПример ранга.\n## Приёмка\n\n- вид: mixed\n- барьер «доступ»:\n## Проверка\n-->\n"
			p := AddParams{Title: "Постановка с примером", Type: "task", Rank: "0+1+1+0+1", Accept: "mixed", Barrier: "глаза"}
			if promote {
				if _, err := cmdDraft(root, draftSCQA, "mid", CommitOpts{}); err != nil {
					t.Fatal(err)
				}
				giveDraftDoD(t, root, "XR-008")
				data, err := os.ReadFile(draftPath(root, "XR-008"))
				if err != nil {
					t.Fatal(err)
				}
				text := strings.Replace(string(data), "## Черновик\n", "## Черновик\n\n"+hidden, 1)
				if err := os.WriteFile(draftPath(root, "XR-008"), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				p.ID = "XR-008"
			} else {
				p.BodyFile = filepath.Join(t.TempDir(), "body.md")
				text := strings.Replace(fixtureTaskBody, "## Что происходит\n", "## Что происходит\n\n"+hidden, 1)
				if err := os.WriteFile(p.BodyFile, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := cmdAdd(root, p); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(taskFileAbs(root, "XR-008"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), hidden) {
				t.Fatal("скрытый пример потерян")
			}
			section, found, _ := readTaskSection(root, "XR-008", acceptanceHeading)
			if !found || !strings.Contains(section, "барьер «глаза»") || strings.Contains(section, "барьер «доступ»") {
				t.Fatalf("приёмка подменена скрытым примером: %s", section)
			}
		})
	}
}

func TestPromotedDraftPreservesProtection(t *testing.T) {
	root := setup(t)
	if _, err := cmdDraft(root, "материал", "mid", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	path := draftPath(root, "XR-008")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), "## ", "тип: task\nисточник: mail\nзамок: locked\n\n## ", 1) + fixtureTaskBody)
	if err = os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	body, _, err := prepareTaskBody(root, "XR-008", AddParams{Title: "Задача", Type: "task"}, "`0+1+1+0+1 = 3`, P3.")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "защита: locked") || !strings.Contains(body, "Тип task, источник mail") {
		t.Fatalf("provenance: %s", body)
	}
}

func TestAddRequiresUIClassificationUnderPolicy(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	enableUITestPolicy(t, root)
	p := AddParams{Title: "Проверка", Type: "bug", Rank: "25+4+2+5+2", Accept: "agent", BodyFile: fixtureAddBody(t, root, "")}
	before, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cmdAdd(root, p); err == nil || !strings.Contains(err.Error(), "Проектирование UI") {
		t.Fatalf("ожидался отказ с разделом UI: %v", err)
	}
	after, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("доска изменилась")
	}
	if _, err := os.Stat(taskFileAbs(root, "XR-008")); !os.IsNotExist(err) {
		t.Fatalf("карточка создана: %v", err)
	}
	body := fixtureTaskBody + "\n## Проектирование UI\n\n```json\n{\"version\":1,\"role\":\"none\",\"reason\":\"интерфейс не меняется\",\"verification\":\"проверить прежний сценарий\"}\n```\n"
	if err := os.WriteFile(p.BodyFile, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdAdd(root, p); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", ".")
	gitOut(t, root, "commit", "-qm", "новая задача")
	if result := uigate.LoadProject(root).LoadWorkAdmission(root, "XR-008").Result; result.Status != "ready" || result.Code != "no-ui" {
		t.Fatalf("допуск: %+v", result)
	}
}

func TestAddUIRejectsSelfConsentWithoutClaim(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	enableUITestPolicy(t, root)
	const id = "XR-008"
	path := fixtureAddBody(t, root, "")
	if err := os.WriteFile(path, []byte(fixtureTaskBody+fixtureUIConsent(id)), 0o644); err != nil {
		t.Fatal(err)
	}
	p := AddParams{Title: "Изменить меню", Type: "task", Rank: "0+1+1+0+1", Accept: "agent", BodyFile: path}
	if _, err := cmdAdd(root, p); err == nil || !strings.Contains(err.Error(), "на эту же задачу") {
		t.Fatalf("самоссылка в классификации: %v", err)
	}
	if err := os.WriteFile(path, []byte(fixtureTaskBody+fixtureUIConsent("XR-001")), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := cmdAdd(root, p)
	if err != nil || !strings.HasPrefix(msg, id+" заведена") {
		t.Fatalf("исправленная классификация: %s, %v", msg, err)
	}
}

func TestAddFromDraftRequiresUIClassification(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	enableUITestPolicy(t, root)
	const id = "XR-008"
	if _, err := cmdDraft(root, "Проверить журнал", "mid", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	path := draftPath(root, id)
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	source = append(source, fixtureTaskBody...)
	if err = os.WriteFile(path, source, 0o644); err != nil {
		t.Fatal(err)
	}
	p := AddParams{ID: id, Title: "Проверить журнал", Type: "task", Rank: "0+1+1+0+1", Accept: "agent", DeferUIClassification: true}
	before, err := collectDocs(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cmdAdd(root, p); err == nil || !strings.Contains(err.Error(), "Проектирование UI") {
		t.Fatalf("add --id: %v", err)
	}
	after, err := collectDocs(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("отказ изменил доску или черновик")
	}
	if err = os.WriteFile(path, append(source, fixtureNoUI...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = cmdAdd(root, p); err != nil {
		t.Fatal(err)
	}
	record, err := uigate.ReadRecord(readTask(t, root, id))
	if err != nil || record == nil || record.Role != uigate.None || record.Reason != "Меняется журнал" || record.Verification != "Сравнить журнал" {
		t.Fatalf("классификация после переноса: %+v, %v", record, err)
	}
}

func TestAddUIClassificationVariants(t *testing.T) {
	for _, tc := range []struct {
		name, section     string
		manual, wantError bool
	}{
		{"manual missing", "", true, false},
		{"manual invalid", "## Проектирование UI\n\n```json\n{\"version\":1,\"role\":\"none\"}\n```\n", true, true},
		{"invalid", "## Проектирование UI\n\n```json\n{\"version\":1,\"role\":\"none\"}\n```\n", false, true},
		{"design without material", "## Проектирование UI\n\n```json\n{\"version\":1,\"role\":\"implementation\",\"basis\":\"design\",\"subject\":{\"summary\":\"экран\",\"scenarios\":{\"s\":\"сценарий\"},\"elements\":{\"e\":\"элемент\"},\"constraints\":{\"c\":\"граница\"},\"consumers\":{\"c\":\"потребитель\"},\"changes\":{\"c\":\"изменение\"}}}\n```\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := setup(t)
			gitSetup(t, root)
			enableUITestPolicy(t, root)
			source := fixtureAddBody(t, root, "")
			if err := os.WriteFile(source, []byte(fixtureTaskBody+"\n"+tc.section), 0644); err != nil {
				t.Fatal(err)
			}
			p := AddParams{}
			if tc.manual {
				fs := flag.NewFlagSet("add", flag.ContinueOnError)
				addFlags(fs, &p)
				if err := fs.Parse([]string{"--defer-ui-classification"}); err != nil {
					t.Fatal(err)
				}
			}
			p.Title, p.Type, p.Rank, p.Accept, p.BodyFile = "Проверка", "task", "25+4+2+0+2", "agent", source
			_, err := cmdAdd(root, p)
			if (err != nil) != tc.wantError {
				t.Fatalf("ошибка: %v", err)
			}
		})
	}
}

func TestAddUIStagingBoardKeepsPreparedPath(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	enableUITestPolicy(t, root)
	stage, err := newStagingBoard(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	source := fixtureAddBody(t, stage.root, "")
	_, err = cmdAdd(stage.root, AddParams{Title: "Проверка", Type: "task", Rank: "25+4+2+0+2", Accept: "agent", BodyFile: source})
	if err != nil {
		t.Fatal(err)
	}
}
