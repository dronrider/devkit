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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

type localRuntimeSetup struct {
	Origin         string `json:"origin"`
	Source         string `json:"source"`
	Standards      string `json:"standards"`
	TaskPrefix     string `json:"task_prefix"`
	User           string `json:"user"`
	Checkout       string `json:"checkout"`
	MaxAssignments int    `json:"max_assignments,omitempty"`
}

type runtimeSetupFile struct {
	path string
	body []byte
}

func setupLocalRuntime(body []byte) error {
	if os.Geteuid() != 0 {
		return errors.New("права администратора нужны для выделенной учётной записи, системной службы и открытого профиля в /etc/devkit")
	}
	// This is a dedicated installer process. Public service paths must be
	// traversable by the new account even when sudo inherited a stricter mask.
	mask := syscall.Umask(0022)
	defer syscall.Umask(mask)
	var setup localRuntimeSetup
	if err := decodeRuntimeJSON(body, &setup); err != nil {
		return err
	}
	limit, err := runtimeAssignmentLimit(setup.MaxAssignments)
	if err != nil {
		return err
	}
	if limit < 3 {
		return errors.New("для локальной установки max_assignments должен быть не меньше 3: две пробы и первое назначение")
	}
	requester, err := user.Lookup(setup.User)
	if err != nil || requester.Uid == "0" || !servicePrincipal.MatchString(setup.User) {
		return errors.New("user: укажите существующую непривилегированную учётную запись разработчика")
	}
	requesterUID, err := strconv.ParseUint(requester.Uid, 10, 32)
	if err != nil || requesterUID == 0 {
		return errors.New("user: учётной записи разработчика нужен непривилегированный UID")
	}
	allowedUID := uint32(requesterUID)
	if !filepath.IsAbs(setup.Checkout) {
		return errors.New("checkout: укажите абсолютный путь к рабочему клону")
	}
	if !serviceTaskPrefix.MatchString(setup.TaskPrefix) {
		return errors.New("task_prefix: начните префикс с заглавной латинской буквы, затем используйте до 15 таких букв или цифр")
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil || !validRuntimeSetupExecutable(binary) || checkProtectedRuntimePath(binary, runtimeRegularFile) != nil {
		return errors.New("для установки используйте релизный agentctl из каталога администратора")
	}
	if err := checkRuntimeStandards(setup.Standards); err != nil {
		return err
	}
	if err := checkRuntimeSource(setup.Source); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	origin, err := reviewaudit.ReadRuntimeOrigin(ctx, setup.Checkout, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		return setupRuntimeAs(ctx, setup.User, binary, args...)
	})
	if err != nil || origin != setup.Origin {
		return errors.New("origin: укажите единственный origin рабочего клона")
	}
	project := reviewaudit.RuntimeProjectID(origin)
	name := "devkit-rt-" + project[:16]
	account := "dkrt-" + project[:16]
	s := runtimeService{
		Origin: setup.Origin, Source: setup.Source, Standards: setup.Standards, TaskPrefix: setup.TaskPrefix, Runner: name,
		RequesterUID:   &allowedUID,
		MaxAssignments: setup.MaxAssignments,
	}
	manager, socketDir := setupRuntimeServicePaths(&s, project)
	if err := checkProtectedRuntimePath(manager, runtimeDirectory); err != nil {
		return fmt.Errorf("установка требует защищённого каталога системных служб: %w", err)
	}
	etc, err := filepath.EvalSymlinks("/etc")
	if err != nil {
		return err
	}
	systemDevkit := filepath.Join(etc, "devkit")
	serviceDir := filepath.Join(systemDevkit, "style-services")
	for _, dir := range []string{systemDevkit, serviceDir, filepath.Dir(s.State)} {
		if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := checkProtectedRuntimePath(dir, runtimeDirectory); err != nil {
			return err
		}
	}
	configPath := filepath.Join(serviceDir, project+".json")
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
	files := append([]runtimeSetupFile{{configPath, config}}, runtimeSetupFiles(s, binary, account, configPath, setup.User, manager)...)
	for _, file := range files {
		if _, err := checkRuntimeSetupFile(file.path, file.body); err != nil {
			return err
		}
	}
	uid, gid, err := setupRuntimeAccount(ctx, account, project, serviceDir)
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
	if err := setupRuntimeOwnedDir(s.State, 0700, uid, gid); err != nil {
		return err
	}
	if socketDir != "" {
		if err := setupRuntimeOwnedDir(socketDir, 0755, uid, gid); err != nil {
			return err
		}
	}
	signers, err := setupRuntimeAs(ctx, account, binary, "attest-init", configPath)
	if err != nil {
		return fmt.Errorf("подготовка ключа службы: %w", err)
	}
	key := strings.Fields(string(signers))
	if len(key) != 4 || key[0] != name || key[2] != "ssh-ed25519" {
		return errors.New("служба не вернула открытый ключ Ed25519")
	}
	profile := reviewaudit.RuntimeClient{Mode: "local", Runner: name, Socket: s.Socket, ProjectID: project}
	bundle, err := json.Marshal(struct {
		Origin    string                    `json:"origin"`
		Profile   reviewaudit.RuntimeClient `json:"profile"`
		PublicKey string                    `json:"public_key"`
	}{s.Origin, profile, strings.Join(key[2:], " ")})
	if err != nil {
		return err
	}
	if err := setupRuntimeStart(ctx, s, manager); err != nil {
		return err
	}
	if err := verifyRuntimeSetup(profile, signers); err != nil {
		return fmt.Errorf("подготовленная служба %s не прошла пробу: %w", name, err)
	}
	status, err := reviewaudit.InstallRuntimeProfile(bundle)
	if err != nil {
		return err
	}
	reply, err := setupRuntimeAs(ctx, setup.User, binary, "-C", setup.Checkout, "attest-status", "--probe")
	if err != nil {
		return fmt.Errorf("служба установлена, проба готовности завершилась отказом: %w", err)
	}
	fmt.Println(status)
	fmt.Print(string(reply))
	return nil
}

func setupRuntimeOwnedDir(path string, mode os.FileMode, uid, gid int) error {
	if err := os.Mkdir(path, mode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != mode {
		return fmt.Errorf("каталог %s должен иметь права %04o", path, mode)
	}
	owner := info.Sys().(*syscall.Stat_t)
	if owner.Uid == 0 {
		return os.Chown(path, uid, gid)
	}
	if owner.Uid != uint32(uid) || owner.Gid != uint32(gid) {
		return fmt.Errorf("каталог %s уже принадлежит другой службе", path)
	}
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

func checkRuntimeSetupFile(path string, data []byte) (bool, error) {
	if _, err := os.Lstat(path); err == nil {
		if err := checkProtectedRuntimePath(path, runtimeRegularFile); err != nil {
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
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	out, err := cmd.Output()
	var status *exec.ExitError
	if errors.As(err, &status) {
		return nil, fmt.Errorf("%s: %w, %s", filepath.Base(binary), err, strings.TrimSpace(string(status.Stderr)))
	}
	return out, err
}
