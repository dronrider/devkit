package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var unitPath = regexp.MustCompile(`^/[A-Za-z0-9/_.-]+$`)

func setupRuntimeServicePaths(s *runtimeService, project string) (string, string) {
	s.State = filepath.Join("/var/lib/devkit-style", project)
	s.Socket = filepath.Join("/run", s.Runner+".sock")
	const managerDir, socketDir = "/etc/systemd/system", ""
	return managerDir, socketDir
}

func runtimeSetupFiles(s runtimeService, binary, account, conf, requester, manager string) []runtimeSetupFile {
	service, socket := runtimeLocalUnits(s, binary, account, conf, requester)
	return []runtimeSetupFile{
		{filepath.Join(manager, s.Runner+".service"), []byte(service)},
		{filepath.Join(manager, s.Runner+".socket"), []byte(socket)},
	}
}

func setupRuntimeStart(ctx context.Context, s runtimeService, _ string) error {
	if _, err := setupRuntimeCommand(ctx, "/usr/bin/systemctl", "daemon-reload"); err != nil {
		return err
	}
	_, err := setupRuntimeCommand(ctx, "/usr/bin/systemctl", "enable", "--now", s.Runner+".socket")
	return err
}

func checkRuntimeRepairService(ctx context.Context, s runtimeService) error {
	const systemctl = "/usr/bin/systemctl"
	socket := s.Runner + ".socket"
	state, err := setupRuntimeCommand(ctx, systemctl, "is-enabled", socket)
	if err != nil || strings.TrimSpace(string(state)) != "enabled" {
		return fmt.Errorf("сокет службы %s отключён или не зарегистрирован, проверьте настройку systemd", s.Runner)
	}
	if _, err := setupRuntimeCommand(ctx, systemctl, "is-active", "--quiet", socket); err != nil {
		return fmt.Errorf("%s не работает, проверьте состояние сокета systemd", socket)
	}
	// An enabled and listening socket starts its service on the first request.
	service := s.Runner + ".service"
	state, err = setupRuntimeCommand(ctx, systemctl, "show", "--property=LoadState", "--value", service)
	if err != nil || strings.TrimSpace(string(state)) != "loaded" {
		return fmt.Errorf("%s недоступна, проверьте регистрацию и маску службы systemd", service)
	}
	return nil
}

func setupRuntimeAs(ctx context.Context, login, binary string, args ...string) ([]byte, error) {
	return setupRuntimeCommand(ctx, "/usr/sbin/runuser", append([]string{"-u", login, "--", binary}, args...)...)
}

func validRuntimeSetupExecutable(binary string) bool { return unitPath.MatchString(binary) }

func setupRuntimeAccount(ctx context.Context, name, project, _ string) (int, int, error) {
	comment := "Devkit STYLE-001 " + project
	record, err := setupRuntimeCommand(ctx, "/usr/bin/getent", "passwd", name)
	if err != nil {
		if _, err := setupRuntimeCommand(ctx, "/usr/sbin/useradd", "--system", "--user-group", "--no-create-home",
			"--comment", comment, "--shell", "/usr/sbin/nologin", name); err != nil {
			return 0, 0, err
		}
		record, err = setupRuntimeCommand(ctx, "/usr/bin/getent", "passwd", name)
		if err != nil {
			return 0, 0, err
		}
	}
	fields := strings.Split(strings.TrimSpace(string(record)), ":")
	if len(fields) != 7 || fields[0] != name || fields[4] != comment || fields[6] != "/usr/sbin/nologin" {
		return 0, 0, errors.New("имя служебной учётной записи уже занято")
	}
	uid, uidErr := strconv.Atoi(fields[2])
	gid, gidErr := strconv.Atoi(fields[3])
	if uidErr != nil || gidErr != nil || uid <= 0 || gid <= 0 {
		return 0, 0, errors.New("службе нужны отдельные непривилегированные UID и GID")
	}
	return uid, gid, nil
}

func runtimeLocalUnits(s runtimeService, binary, account, conf, requester string) (string, string) {
	service := fmt.Sprintf(`[Unit]
Description=Devkit STYLE-001 observer

[Service]
User=%s
Group=%s
ExecStart=%s attest-serve %s
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ReadWritePaths=%s
MemoryMax=768M
TasksMax=64
LimitFSIZE=134217728
`, account, account, binary, conf, s.State)
	socket := fmt.Sprintf(`[Unit]
Description=Devkit STYLE-001 observer socket

[Socket]
ListenStream=%s
SocketUser=%s
SocketMode=0600
RemoveOnStop=yes

[Install]
WantedBy=sockets.target
`, s.Socket, requester)
	return service, socket
}
