package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/modelcatalog"
)

// Подписки машины: GET /api/harnesses отдаёт список, из которого человек
// выбирает, на чьей квоте поднять работу (LLD DK-328, решение 3). Ручка
// машинная, а не проектная: харнесы принадлежат машине, как и снимки квоты.
//
// Список берётся подпроцессом `agentctl harness --json`, а не чтением
// ~/.devkit/harness.local: слоёв конфигурации три (профиль, машинный,
// проектный), и проектное сужение при прямом чтении потерялось бы, а дашборд
// начал бы вычислять то, что уже вычисляет agentctl. Человеческий вывод той же
// команды разбирать нельзя, он живой текст и меняется от правки формулировки, и
// ровно для этого у неё заведён машинный вид.
//
// Имён харнесов в этом файле нет ни одного, как и во всём коде дашборда
// (рубеж TestQuotaNoHarnessNamesInCode): что показывать, целиком решает ответ
// утилиты, и третья подписка появится на экране сама.

// agentctlBin подменяется тестами.
var agentctlBin = "agentctl"

// Harness это одна подписка в ответе ручки. Поля повторяют машинный вид
// agentctl: значений окружения тут нет никогда, только имена, и дальше клиента
// они не едут вовсе.
type Harness struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	// Auto это допуск подписки к автоматическим назначениям (ключ auto
	// машинного конфига, DK-1453). Ручной выбор строки подписки признак не
	// ограничивает: по нему отбираются только подъёмы без человека, созванные
	// самим конвейером.
	Auto bool   `json:"auto"`
	Bin  string `json:"bin,omitempty"`
	// Home это каталог хозяйства подписки. По нему ищутся транскрипты её
	// разговоров: клиент второй подписки поднимается со своим каталогом
	// конфигурации, и журнал он пишет туда, а не в ~/.claude (DK-362).
	Home string   `json:"home,omitempty"`
	Env  []string `json:"env,omitempty"`
	// Models это лестница ярусов подписки моделями: из неё панель разговора
	// собирает выбор модели. Имён тут дашборд не сочиняет, всё приезжает
	// ответом agentctl.
	Models []HarnessModel `json:"models,omitempty"`
	// Chat это модели чата сверх лестницы (ключ chat машинного слоя): те же
	// строки выбора, но без яруса, и дефолтом они не становятся.
	Chat []string `json:"chat,omitempty"`
	// HooksGap это находка agentctl, когда в настройках подписки нет хуков
	// devkit (DK-1286). Сессия, поднятая на такой подписке, не пишет журнал и идёт
	// мимо сторожей, поэтому подъём отказывает ей до запуска клиента.
	HooksGap string `json:"hooks_gap,omitempty"`
	// Protocol это протокол клиента подписки: пустое значение и claude-code
	// значит семейство claude-code с дорогой чата через tmux, чужой протокол
	// идёт своей дорогой адаптера. Называет его раскладка agentctl,
	// имён протоколов дашборд не сочиняет.
	Protocol string `json:"protocol,omitempty"`
}

// protocolClaude это протокол семейства claude-code. Пустое поле Protocol
// значит то же семейство: подписки, раскладываемые до появления ключа, читаются
// без переучивания.
const protocolClaude = "claude-code"

// foreign отвечает, чужой ли это протокол: у такой подписки другая дорога чата
// (сервер приложения вместо tmux), и спрос с неё как с claude-code несправедлив.
func (h *Harness) foreign() bool {
	return h != nil && h.Protocol != "" && h.Protocol != protocolClaude
}

// HarnessModel это ступень лестницы: ярус и модель, в которую он развёрнут.
// Via это харнес-владелец, когда ступень уехала ссылкой на чужую подписку;
// пусто у домашней ступени. Формат Model не меняется (голое имя модели), поле
// повторяет via из ответа agentctl (DK-1177).
type HarnessModel struct {
	Tier  string `json:"tier"`
	Model string `json:"model"`
	Via   string `json:"via,omitempty"`
	// Levels это набор ступеней глубины, который клиент подписки принимает на
	// этом ярусе (DK-1570, макет шкалы v4). Панель рисует шкалу меню по нему.
	// Пусто у строки, которой подписка набора не назвала.
	Levels []string `json:"levels,omitempty"`
}

// HarnessView это ответ ручки. Пустой список это не поломка запуска: работа
// поднимется на подписке по умолчанию, как до этой задачи, а причина
// называется полем Note, чтобы отсутствие выбора не выглядело молчанием.
type HarnessView struct {
	ProfileDir string    `json:"-"`
	Harnesses  []Harness `json:"harnesses"`
	// quota_profiles равно null, когда чтение не дало раскладки для ответа.
	// Пустой список означает, что в прочитанной раскладке нет профилей
	// с известным состоянием.
	QuotaProfiles []quotaProfile `json:"quota_profiles"`
	// ExecRotateTokens это порог ротации исполнителя-субагента: суммарный
	// контекст, после которого диспетчер отдаёт следующее задание свежему
	// субагенту. Число целиком считает agentctl (ключ exec_rotate_tokens
	// машинного конфига либо его умолчание) и отдаёт полем в harness --json.
	// Своего умолчания дашборд не держит, execRotateFallback стоит только на
	// случай, когда agentctl не ответил вовсе; нуля в поле не бывает.
	ExecRotateTokens int      `json:"exec_rotate_tokens"`
	Note             string   `json:"note,omitempty"`
	Warns            []string `json:"warns,omitempty"`
}

type quotaProfile struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// agentctlHarnesses это машинный вид agentctl: разбирается ровно он, поле в
// поле.
type agentctlHarnesses struct {
	ProfileDir string `json:"profile_dir"`
	Harnesses  []struct {
		Name    string   `json:"name"`
		Enabled *bool    `json:"enabled"`
		Default bool     `json:"default"`
		Auto    *bool    `json:"auto"`
		Bin     string   `json:"bin"`
		Home    string   `json:"home"`
		Env     []string `json:"env"`
		// HooksGap приезжает готовой фразой с командой лечения.
		HooksGap string `json:"hooks_gap"`
		Protocol string `json:"protocol"`
		Models   []struct {
			Tier   string   `json:"tier"`
			Model  string   `json:"model"`
			Via    string   `json:"via"`
			Levels []string `json:"levels"`
		} `json:"models"`
		Chat []string `json:"chat"`
	} `json:"harnesses"`
	ExecRotateTokens int      `json:"exec_rotate_tokens"`
	Note             string   `json:"note"`
	Warns            []string `json:"warns"`
}

// autoAdmitted переносит допуск из машинного вида. Старый agentctl поля auto
// не печатает, и тогда допущена подписка по умолчанию, как велит политика без
// настройки: пара бинарей, обновившихся вразнобой, не должна вырубать подъём
// проверки целиком.
func autoAdmitted(flag *bool, def bool) bool {
	if flag == nil {
		return def
	}
	return *flag
}

// execRotateFallback это запасное число на случай, когда agentctl не нашёлся
// или не ответил. Источник истины тут agentctl (команда rotate и поле
// exec_rotate_tokens в harness --json), а запас держится ради одного: заказ
// подъёма чата собирается и без утилиты, и кнопка запуска не падает из-за
// недоступного порога. Значение то же, что у умолчания agentctl.
const execRotateFallback = 500000

const agentctlMissingNote = "agentctl не нашёлся ни рядом с бинарём дашборда, ни в PATH: " +
	"список подписок читать нечем, запуск идёт на подписке по умолчанию; поставить бинари: devkitctl update"

// readHarnesses спрашивает раскладку подписок у agentctl. Отказ утилиты это
// причина в Note, а не ошибка ручки: выбор подписки штука необязательная, и
// уронить из-за неё кнопку запуска было бы дороже, чем остаться без выбора.
func readHarnesses(ctx context.Context) HarnessView {
	view := HarnessView{Harnesses: []Harness{}, ExecRotateTokens: execRotateFallback}
	bin := binPath(agentctlBin)
	if bin == "" {
		view.Note = agentctlMissingNote
		return view
	}
	// Настоящий дом обязателен: под подложным HOME демона agentctl читал бы
	// машинный конфиг из каталога демона и разворачивал в нём тильду ключа
	// home, а CLAUDE_CONFIG_DIR второй подписки указывал бы в пустой каталог.
	out, err := runProcHomeContext(ctx, bin, "harness", "--json")
	if err != nil {
		view.Note = fmt.Sprintf("agentctl harness --json не ответил (%s): запуск идёт на подписке по умолчанию", procErr(err))
		return view
	}
	var raw agentctlHarnesses
	if err := json.Unmarshal(out, &raw); err != nil {
		view.Note = fmt.Sprintf("ответ agentctl harness --json не разобрался: %v", err)
		return view
	}
	view.ProfileDir = raw.ProfileDir
	view.Warns = raw.Warns
	if raw.ExecRotateTokens > 0 {
		view.ExecRotateTokens = raw.ExecRotateTokens
	}
	view.QuotaProfiles = make([]quotaProfile, 0, len(raw.Harnesses))
	for _, h := range raw.Harnesses {
		if h.Enabled == nil {
			continue
		}
		view.QuotaProfiles = append(view.QuotaProfiles, quotaProfile{Name: h.Name, Enabled: *h.Enabled})
		// Показываются только включённые: невключённому devkit не раскладывает
		// правила, хуки и скиллы, и поднимать на нём работу нечестно. Харнес без
		// клиента пропускается по той же причине: поднимать его нечем, и строка
		// списка обещала бы запуск, которого не будет.
		if !*h.Enabled || h.Bin == "" {
			continue
		}
		hh := Harness{Name: h.Name, Default: h.Default, Auto: autoAdmitted(h.Auto, h.Default), Bin: h.Bin, Home: h.Home, Env: h.Env, HooksGap: h.HooksGap, Protocol: h.Protocol}
		// Семейство claude-code это протокол по умолчанию, и его слово гасится
		// тут: ненулевое поле протокола в дашборде значит чужую дорогу чата, и
		// экрану довольно одного признака.
		if hh.Protocol == protocolClaude {
			hh.Protocol = ""
		}
		for _, m := range h.Models {
			if m.Model != "" {
				hh.Models = append(hh.Models, HarnessModel{Tier: m.Tier, Model: m.Model, Via: m.Via, Levels: m.Levels})
			}
		}
		for _, c := range h.Chat {
			if c != "" {
				hh.Chat = append(hh.Chat, c)
			}
		}
		view.Harnesses = append(view.Harnesses, hh)
	}
	if len(view.Harnesses) == 0 {
		view.Note = raw.Note
		if view.Note == "" {
			view.Note = "включённых подписок с клиентом agentctl не назвал: запуск идёт на подписке по умолчанию"
		}
	}
	return view
}

// hooksGapNote это отказ подъёма на подписке без хуков devkit; пусто, когда
// подписка не названа или обвязка на месте. Подписка чужого протокола не
// судится вовсе: настроек хуков формата claude-code у её клиента нет, и находка
// (если её прислал устаревший agentctl, ключа protocol ещё не знавший) здесь
// гасится, чтобы чужая дорога чата не завернулась до запуска.
func hooksGapNote(h *Harness) string {
	if h == nil || h.foreign() {
		return ""
	}
	return h.HooksGap
}

// chatHooksGap судит подписку, которой поднимется разговор выбранной парой
// «модель+подписка», и кладёт отказ в журнал дашборда: панель его показывает, а
// журнал хранит, чем был закрыт подъём. Подписка, что не определилась вовсе,
// тоже отказ: чат не идёт мимо обвязки, а получает внятный отказ с подсказкой
// доктора (DK-1271, кейс 3).
func (s *server) chatHooksGap(model, harness string) string {
	h := s.chatHarnessOf(model, harness)
	if h == nil {
		gap := "подписка не определилась: agentctl harness --json не назвал её, " +
			"а чат мимо обвязки не идёт; разложить слой: devkitctl doctor --fix"
		s.logf("подъём чата на модели %s отклонён: %s", chatModelName(model, harness), gap)
		return gap
	}
	gap := hooksGapNote(h)
	if gap != "" {
		s.logf("подъём чата на модели %s отклонён: %s", chatModelName(model, harness), gap)
	}
	return gap
}

// tierModel называет модель яруса подписки: ею подписка поднимает клиента,
// когда заказ модели не называет.
func (h *Harness) tierModel(tier string) string {
	for _, m := range h.Models {
		if m.Tier == tier {
			return m.Model
		}
	}
	return ""
}

// hasChat отвечает, названа ли модель в списке чата подписки. Строки этого
// списка домашние у неё всегда: на чужую подписку они не уезжают, у ярусной
// ступени для этого есть поле Via, а тут его нет.
func (h *Harness) hasChat(model string) bool {
	for _, c := range h.Chat {
		if modelcatalog.Current(c) == modelcatalog.Current(model) {
			return true
		}
	}
	return false
}

// pick находит подписку по имени. Второе возвращаемое значение это причина
// отказа словами: имя, которого нет в списке, это устаревший экран или опечатка
// в чужом запросе, и молча уехать на подписку по умолчанию тут нельзя.
func (v HarnessView) pick(name string) (*Harness, string) {
	for i := range v.Harnesses {
		if v.Harnesses[i].Name == name {
			return &v.Harnesses[i], ""
		}
	}
	var known []string
	for _, h := range v.Harnesses {
		known = append(known, h.Name)
	}
	if len(known) == 0 {
		return nil, fmt.Sprintf("подписки %s на машине нет: %s", name, v.Note)
	}
	return nil, fmt.Sprintf("подписки %s на машине нет, включены: %s", name, strings.Join(known, ", "))
}

// groomTier это ярус, которым идёт разбор черновика. Груминг это работа
// среднего веса, и верхний ярус ей не нужен: до этой правки разбор поднимался
// клиентом без модели вовсе, то есть шёл дефолтом самого клиента (у fable это
// самая дорогая подписка), которого человек не выбирал (замечание
// пользователя). Ярус тут это выбор дашборда, а модель под ним называет
// раскладка машины.
const groomTier = "pro"

// tierNames это ярусы подписки по порядку раскладки: ими выбор и ограничен, а
// в отказе они называются человеку списком.
func (h *Harness) tierNames() []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range h.Models {
		if m.Tier == "" || seen[m.Tier] {
			continue
		}
		seen[m.Tier] = true
		out = append(out, m.Tier)
	}
	return out
}

// byDefault находит подписку по умолчанию: широкая половина кнопки идёт на неё,
// и ярус разворачивается её же раскладкой. Признака в раскладке может и не
// быть, тогда берётся первая, как это делает и экран.
func (v HarnessView) byDefault() *Harness {
	for i := range v.Harnesses {
		if v.Harnesses[i].Default {
			return &v.Harnesses[i]
		}
	}
	if len(v.Harnesses) > 0 {
		return &v.Harnesses[0]
	}
	return nil
}

// harnessTTL это срок, в течение которого запросы могут взять из кеша
// раскладку с непустым списком запуска.
const harnessTTL = 30 * time.Second

type harnessFlight struct {
	done chan struct{}
	view HarnessView
}

// agentctl читает конфиг внутри подпроцесса. При промахе кеша все запросы
// ждут один вызов в пределах его срока, поэтому чтения не пересекаются.
func (s *server) harnesses() HarnessView {
	s.mu.Lock()
	now := s.now()
	if v := s.harn; v != nil && len(v.Harnesses) > 0 && now.Sub(s.harnBorn) < harnessTTL {
		s.mu.Unlock()
		return *v
	}
	if fl := s.harnFlight; fl != nil {
		s.mu.Unlock()
		<-fl.done
		return fl.view
	}
	fl := &harnessFlight{done: make(chan struct{})}
	s.harnFlight = fl
	s.mu.Unlock()
	s.refreshHarnesses(fl, now)
	return fl.view
}

func (s *server) refreshHarnesses(fl *harnessFlight, started time.Time) {
	defer func() {
		if v := recover(); v != nil {
			if s.logf != nil {
				s.notePanic("чтение раскладки подписок", &recovered{val: v, stack: debug.Stack()})
			}
			fl.view = HarnessView{
				Harnesses:        []Harness{},
				ExecRotateTokens: execRotateFallback,
				Note:             "чтение раскладки подписок прервалось",
			}
		}
		s.mu.Lock()
		if fl.view.QuotaProfiles != nil {
			s.harn, s.harnBorn = &fl.view, started
		}
		s.harnFlight = nil
		close(fl.done)
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), procTimeout)
	defer cancel()
	fl.view = readHarnesses(ctx)
}

func (s *server) handleHarnesses(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.harnesses())
}

// groomAssign используется предпросмотром и подъёмом разбора. Пустой выбор
// сохраняет прежнее назначение: подписка по умолчанию и ярус pro.
func (v HarnessView) groomAssign(want, wantTier string) (*Harness, string, string, string, int) {
	own := v.byDefault()
	if want != "" {
		var why string
		own, why = v.pick(want)
		if own == nil {
			return nil, "", "", why, http.StatusBadRequest
		}
	}
	if own == nil {
		return nil, "", "", "подписка не определилась: agentctl harness --json не назвал её, " +
			"а разбор мимо обвязки не идёт; разложить слой: devkitctl doctor --fix", http.StatusBadGateway
	}
	if gap := hooksGapNote(own); gap != "" {
		return nil, "", "", gap, http.StatusBadGateway
	}
	tier := wantTier
	if tier == "" {
		tier = groomTier
	}
	model := own.tierModel(tier)
	if model == "" && wantTier != "" {
		known := "у подписки нет ни одного яруса"
		if len(own.tierNames()) > 0 {
			known = "ярусы подписки: " + strings.Join(own.tierNames(), ", ")
		}
		return nil, "", "", fmt.Sprintf("яруса %s в раскладке машины нет, %s", wantTier, known), http.StatusBadRequest
	}
	return own, tier, model, "", http.StatusOK
}

func (s *server) handleHarnessPick(w http.ResponseWriter, r *http.Request) {
	tier := r.URL.Query().Get("tier")
	if tier == "" {
		tier = groomTier
	}
	own, tier, model, why, status := s.harnesses().groomAssign("", tier)
	if why != "" {
		writeJSON(w, status, map[string]string{"error": why})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"tier": tier, "via": own.Name, "model": model})
}
