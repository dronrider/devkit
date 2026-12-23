package main

import (
	"fmt"
	"time"

	"github.com/dronrider/devkit/internal/deployconf"
)

// deployConfigPath, deployConfig и loadDeployConfig это обвязка выката проекта.
// Разбор файла живёт в internal/deployconf: тот же флаг автономии читает
// дашборд, решая, поднимать ли прогон сценария после выката (DK-718).
const deployConfigPath = deployconf.Rel

type deployConfig = deployconf.Config

// deployComponent это одна боевая единица раскладки монорепозитория: разбор
// пары ключей deploy.<имя> и deploy.<имя>.paths живёт в internal/deployconf,
// здесь остаётся псевдоним, чтобы ops.go не тянул сам пакет.
type deployComponent = deployconf.Component

const defaultDeployTimeout = deployconf.DefaultTimeout

func loadDeployConfig(root string) (deployConfig, error) { return deployconf.Load(root) }

// deployPlan хранит настройки локального выката без origin и повторного
// выката при откате. run задаёт команду, которую запускает shipctl. Поле
// manual поясняет ручной выкат при выключенной автономии и настроенном
// deploy. Если оба поля пусты и компоненты не выбраны, локальный путь
// оставляет выкат плейбуку проекта. Обычный выпуск с origin идёт по
// подтверждённой публикации.
//
// autonomous определяет согласие на публикацию кода. При выключенной
// автономии требуется ответ «да», а уже открытый вопрос действует в обоих
// режимах. merge сливает локально. Откат невыпущенной задачи остаётся
// локальным, если его публикация увезла бы остальной поезд.
//
// warn сообщает об отсутствии команды при включённой автономии и без
// другого способа выката. timeout ограничивает время команды, по истечении
// которого shipctl останавливает её вместе с потомками.
type deployPlan struct {
	run        string
	manual     string
	autonomous bool
	warn       string
	timeout    time.Duration
}

// resolveDeploy выбирает команду выката. Явный --deploy меняет команду,
// а режим согласия на публикацию берётся из настроек проекта.
func resolveDeploy(root, flag string) (deployPlan, error) {
	cfg, err := loadDeployConfig(root)
	if err != nil {
		return deployPlan{}, err
	}
	// Предел времени берётся из конфига и при явном --deploy: команда с флага
	// виснет так же, как команда из конфига, а второго места, где предел
	// настраивают, заводить незачем.
	if flag != "" {
		return deployPlan{run: flag, timeout: cfg.Timeout, autonomous: cfg.Autonomous}, nil
	}
	plan := deployPlan{autonomous: cfg.Autonomous, timeout: cfg.Timeout}
	switch {
	case cfg.Deploy == "":
		if cfg.Autonomous && len(cfg.Components) == 0 && !releaseByPush(cfg) {
			plan.warn = "autonomous = true, но deploy пустой в " + deployConfigPath + ": выкат не запустится; вписать команду выката либо снять autonomous"
		}
	case cfg.Autonomous:
		plan.run = cfg.Deploy
	default:
		plan.manual = "команда в " + deployConfigPath + ", autonomous=false"
	}
	return plan, nil
}

// resolveTest решает, чем гонять тесты при слиянии. Явный --test это указание
// пользователя прямо сейчас и сильнее конфига; без флага команда берётся из
// ключа test, как берётся оттуда команда выката. Нет ни флага, ни ключа значит
// прежний отказ: ветка сливается только зелёной. Второе значение говорит, что
// команда пришла из конфига, и уходит в отчёт: прогон незнакомой командой
// иначе был бы неотличим от прогона своей.
// Ключ читает только merge. ship тестов не гоняет и так (код проверен при
// слиянии), а у revert пустой --test значит «без прогона»: откат чинит прод и
// должен быть быстрым, прогон на нём остаётся решением того, кто откатывает.
func resolveTest(root, flag string) (string, bool, error) {
	if flag != "" {
		return flag, false, nil
	}
	cfg, err := loadDeployConfig(root)
	if err != nil {
		return "", false, err
	}
	return cfg.Test, cfg.Test != "", nil
}

// unquote снимает окружающую пару кавычек значения. Разбор корп-конфига
// (corp.go) читает свои ключи тем же приёмом, что обвязка выката.
func unquote(s string) string { return deployconf.Unquote(s) }

// matchComponents сопоставляет пути диффа раскладке компонентов проекта.
// Файлы под docs/ (доска, файлы задач, LLD) не в счёт, они едут тем же
// коммитом, но прод не меняют (nonDocsPaths, тот же критерий, что у
// codeCommits). Пустой matched при пустой ошибке значит «раскладки нет», err
// называет путь, для которого не нашлось компонента, подсказкой, какой ключ
// завести: вызывающий решает сам, отказом это считать или информационной
// строкой (merge отказывает, status только печатает).
func matchComponents(root string, paths []string) (matched []deployComponent, err error) {
	cfg, cerr := loadDeployConfig(root)
	if cerr != nil {
		return nil, cerr
	}
	if len(cfg.Components) == 0 {
		return nil, nil
	}
	m, miss := cfg.Match(nonDocsPaths(paths))
	if miss != "" {
		return nil, fmt.Errorf("путь %s не задет ни одним компонентом из %s, завести deploy.<имя> и deploy.<имя>.paths", miss, deployConfigPath)
	}
	return m, nil
}
