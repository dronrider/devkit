package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

type localRuntimeSetup struct {
	Origin    string `json:"origin"`
	Source    string `json:"source"`
	Standards string `json:"standards"`
	Prefix    string `json:"task_prefix"`
	User      string `json:"user"`
	Checkout  string `json:"checkout"`
}

var unitPath = regexp.MustCompile(`^/[A-Za-z0-9/_.-]+$`)

func setupLocalRuntime(body []byte) error {
	if runtime.GOOS != "linux" {
		return errors.New("автоматическая установка личной службы требует Linux с systemd; см. «Служба независимой проверки» в README agentctl")
	}
	if os.Geteuid() != 0 {
		return errors.New("права администратора нужны для выделенной учётной записи, сокета systemd и открытого профиля в /etc/devkit")
	}
	var setup localRuntimeSetup
	if err := decodeRuntimeJSON(body, &setup); err != nil {
		return err
	}
	requester, err := user.Lookup(setup.User)
	if err != nil || requester.Uid == "0" || !servicePrincipal.MatchString(setup.User) {
		return errors.New("укажите существующую непривилегированную учётную запись разработчика")
	}
	requesterUID, err := strconv.ParseUint(requester.Uid, 10, 32)
	if err != nil || requesterUID == 0 {
		return errors.New("учётной записи разработчика нужен непривилегированный UID")
	}
	allowedUID := uint32(requesterUID)
	if !filepath.IsAbs(setup.Checkout) || !servicePrefix.MatchString(setup.Prefix) {
		return errors.New("укажите абсолютный путь checkout и префикс задач task_prefix")
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil || !unitPath.MatchString(binary) || protectedRuntimePath(binary, false) != nil {
		return errors.New("для установки используйте релизный agentctl из каталога администратора")
	}
	if err := checkRuntimeStandards(setup.Standards); err != nil {
		return err
	}
	if err := checkRuntimeSource(setup.Source); err != nil {
		return err
	}
	if err := protectedRuntimePath("/etc/systemd/system", true); err != nil {
		return fmt.Errorf("установка требует доступного каталога служб systemd: %w", err)
	}
	const runuser = "/usr/sbin/runuser"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	origin, err := setupRuntimeCommand(ctx, runuser, "-u", setup.User, "--", "/usr/bin/git", "-C", setup.Checkout,
		"config", "--local", "--no-includes", "--null", "--get-all", "remote.origin.url")
	if err != nil || setup.Origin == "" || string(origin) != setup.Origin+"\x00" {
		return errors.New("origin в комплекте должен совпасть с единственным origin рабочего клона")
	}
	project := reviewaudit.RuntimeProjectID(setup.Origin)
	name := "devkit-rt-" + project[:16]
	account := "dkrt-" + project[:16]
	s := runtimeService{
		Origin: setup.Origin, Source: setup.Source, Standards: setup.Standards, Prefix: setup.Prefix, Runner: name,
		State: filepath.Join("/var/lib/devkit-style", project), Socket: filepath.Join("/run", name+".sock"),
		RequesterUID: &allowedUID,
	}
	for _, dir := range []string{"/etc/devkit", "/etc/devkit/style-services", "/var/lib/devkit-style"} {
		if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := protectedRuntimePath(dir, true); err != nil {
			return err
		}
	}
	configPath := filepath.Join("/etc/devkit/style-services", project+".json")
	lock, err := os.OpenFile(configPath+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("другая установка этого проекта ещё выполняется")
	}
	config, err := json.Marshal(s)
	if err != nil {
		return err
	}
	service, socket := runtimeLocalUnits(s, binary, account, configPath, setup.User)
	files := []struct {
		path string
		body []byte
	}{
		{configPath, config},
		{filepath.Join("/etc/systemd/system", name+".service"), []byte(service)},
		{filepath.Join("/etc/systemd/system", name+".socket"), []byte(socket)},
	}
	for _, file := range files {
		if _, err := checkRuntimeSetupFile(file.path, file.body); err != nil {
			return err
		}
	}
	uid, gid, err := setupRuntimeAccount(ctx, account, project)
	if err != nil {
		return err
	}
	group, err := user.LookupGroup(account)
	if err != nil || group.Gid != strconv.Itoa(gid) || uint32(uid) == allowedUID {
		return errors.New("учётная запись и группа службы должны быть отделены от разработчика")
	}
	for _, file := range files {
		if err := writeRuntimeSetupFile(file.path, file.body); err != nil {
			return err
		}
	}
	if err := os.Mkdir(s.State, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(s.State)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("каталог состояния службы должен быть обычным каталогом с правами 0700")
	}
	owner := info.Sys().(*syscall.Stat_t).Uid
	if owner == 0 {
		if err := os.Chown(s.State, uid, gid); err != nil {
			return err
		}
	} else if owner != uint32(uid) {
		return errors.New("каталог состояния уже принадлежит другой службе")
	}
	signers, err := setupRuntimeCommand(ctx, runuser, "-u", account, "--", binary, "attest-init", configPath)
	if err != nil {
		return fmt.Errorf("подготовка ключа службы: %w", err)
	}
	key := strings.Fields(string(signers))
	if len(key) != 4 || key[0] != name || key[2] != "ssh-ed25519" {
		return errors.New("служба не вернула открытый ключ Ed25519")
	}
	profile := reviewaudit.RuntimeClient{Mode: "local", Runner: name, Socket: s.Socket, Project: project}
	bundle, err := json.Marshal(struct {
		Origin    string                    `json:"origin"`
		Profile   reviewaudit.RuntimeClient `json:"profile"`
		PublicKey string                    `json:"public_key"`
	}{s.Origin, profile, strings.Join(key[2:], " ")})
	if err != nil {
		return err
	}
	if _, err := setupRuntimeCommand(ctx, "/usr/bin/systemctl", "daemon-reload"); err != nil {
		return err
	}
	if _, err := setupRuntimeCommand(ctx, "/usr/bin/systemctl", "enable", "--now", name+".socket"); err != nil {
		return err
	}
	if err := verifyRuntimeSetup(profile, signers); err != nil {
		return fmt.Errorf("подготовленная служба не прошла пробу, проверьте журнал %s.service: %w", name, err)
	}
	status, err := reviewaudit.InstallRuntimeProfile(bundle)
	if err != nil {
		return err
	}
	reply, err := setupRuntimeCommand(ctx, runuser, "-u", setup.User, "--", binary, "-C", setup.Checkout, "attest-status", "--probe")
	if err != nil {
		return fmt.Errorf("служба установлена, проба готовности завершилась отказом: %w", err)
	}
	fmt.Println(status)
	fmt.Print(string(reply))
	return nil
}

func verifyRuntimeSetup(profile reviewaudit.RuntimeClient, signers []byte) error {
	temporary, err := os.MkdirTemp("", "devkit-runtime-setup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	allowed := filepath.Join(temporary, "allowed_signers")
	if err := os.WriteFile(allowed, signers, 0600); err != nil {
		return err
	}
	packet, binding, err := runtimeProbeExchange(profile, "")
	if err != nil {
		return err
	}
	return reviewaudit.VerifyRuntimeProbeWithSigners(allowed, profile.Runner, packet, binding)
}

func setupRuntimeAccount(ctx context.Context, name, project string) (int, int, error) {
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

func checkRuntimeSetupFile(path string, data []byte) (bool, error) {
	if _, err := os.Lstat(path); err == nil {
		if err := protectedRuntimePath(path, false); err != nil {
			return false, err
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(current, data) {
			return false, fmt.Errorf("системный файл %s отличается, проверьте прежнюю настройку службы", path)
		}
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return false, nil
}

func writeRuntimeSetupFile(path string, data []byte) error {
	if exists, err := checkRuntimeSetupFile(path, data); exists || err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".devkit-style-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	modeErr := f.Chmod(0644)
	closeErr := f.Close()
	if err := errors.Join(writeErr, modeErr, closeErr); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

func setupRuntimeCommand(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	out, err := cmd.Output()
	var status *exec.ExitError
	if errors.As(err, &status) {
		return nil, fmt.Errorf("%s: %w, %s", filepath.Base(binary), err, strings.TrimSpace(string(status.Stderr)))
	}
	return out, err
}
