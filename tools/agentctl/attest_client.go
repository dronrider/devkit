package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
)

const maxRuntimeResponse = 2 << 20

var errRuntimeSocketNoResponse = errors.New("локальная служба закрыла подключение без ответа")

func runtimeStatus(root string, optional bool) (string, error) {
	profile, err := reviewaudit.ManagedRuntimeClient(root)
	if optional && err == nil && profile == nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if profile == nil {
		return "", errors.New("независимая проверка: системный профиль проекта не настроен")
	}
	if profile.Mode == "local" {
		info, err := os.Lstat(profile.Socket)
		if err != nil || info.Mode()&os.ModeSocket == 0 {
			return "", fmt.Errorf("независимая проверка local: сокет %s недоступен, проверьте запуск службы", profile.Socket)
		}
		conn, err := net.DialTimeout("unix", profile.Socket, time.Second)
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
			return "", errors.New("независимая проверка local: нет права на подключение к сокету")
		}
		if err != nil {
			return "", errors.New("независимая проверка local: служба не принимает подключения, проверьте её запуск")
		}
		_ = conn.Close()
		return fmt.Sprintf("независимая проверка local: сокет %s доступен, подписант %s", profile.Socket, profile.Runner), nil
	}
	return fmt.Sprintf("независимая проверка team: профиль службы %s:%d и ключ узла найдены, подписант %s", profile.Host, profile.Port, profile.Runner), nil
}

func requestManagedRuntime(ctx context.Context, profile reviewaudit.RuntimeClient, identitySocket string, req runtimeRequest, authors []stage.Author) (json.RawMessage, error) {
	reply, err := managedRuntimeExchange(ctx, profile, identitySocket, req)
	if err != nil {
		return nil, err
	}
	response, err := checkedRuntimeResponse(req, reply, authors)
	if err != nil {
		return nil, err
	}
	if err := reviewaudit.CheckRuntimeAttestation(response.Evidence, reviewaudit.RuntimeAttestation{
		ProjectID: req.ProjectID, Assignment: req.Assignment, Session: response.Session,
	}); err != nil {
		return nil, err
	}
	return response.Evidence, nil
}

func probeRuntime(root, identitySocket string) (string, error) {
	profile, err := reviewaudit.ManagedRuntimeClient(root)
	if err != nil {
		return "", err
	}
	if profile == nil {
		return "", errors.New("независимая проверка: системный профиль проекта не настроен")
	}
	packet, binding, err := runtimeProbeExchange(*profile, identitySocket)
	if err != nil {
		return "", err
	}
	if err := reviewaudit.VerifyManagedRuntimeProbe(root, profile.Runner, packet, binding); err != nil {
		return "", fmt.Errorf("квитанции проверки готовности отклонены: %w", err)
	}
	return fmt.Sprintf("независимая проверка %s: %s подтвердил запись и результат с отрицательными контролями", profile.Mode, profile.Runner), nil
}

func runtimeProbeExchange(profile reviewaudit.RuntimeClient, identitySocket string) (json.RawMessage, reviewaudit.RuntimeAttestation, error) {
	var binding reviewaudit.RuntimeAttestation
	assignment, err := newSessionID()
	if err != nil {
		return nil, binding, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	req := runtimeRequest{ProjectID: profile.ProjectID, Assignment: assignment, Role: roleReview, Probe: true}
	body, err := managedRuntimeExchange(ctx, profile, identitySocket, req)
	if err != nil {
		return nil, binding, err
	}
	var response runtimeResponse
	if err := decodeRuntimeJSON(body, &response); err != nil {
		return nil, binding, err
	}
	req.Task, req.Commit = reviewaudit.RuntimeProbeTask, response.Commit
	if err := checkRuntimeResponseBinding(req, response, nil); err != nil {
		return nil, binding, err
	}
	binding = reviewaudit.RuntimeAttestation{
		ProjectID: req.ProjectID, Assignment: req.Assignment, Session: response.Session, Probe: true,
	}
	return response.Evidence, binding, nil
}

func managedRuntimeExchange(ctx context.Context, profile reviewaudit.RuntimeClient, identitySocket string, req runtimeRequest) ([]byte, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	switch profile.Mode {
	case "local":
		return requestRuntimeSocket(ctx, profile.Socket, body)
	case "team":
		return requestRuntimeSSH(ctx, profile, identitySocket, body)
	default:
		return nil, errors.New("в профиле проверки задайте режим local или team")
	}
}

func requestRuntimeSocket(ctx context.Context, socket string, body []byte) ([]byte, error) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("локальная служба не завершила прогон: %w", ctx.Err())
	}
	if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return nil, errors.New("нет права на подключение к сокету локальной проверки")
	}
	if err != nil {
		return nil, errors.New("локальная служба проверки недоступна, проверьте запуск службы")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_, writeErr := conn.Write(body)
	if writeErr != nil && !errors.Is(writeErr, syscall.EPIPE) && !errors.Is(writeErr, syscall.ECONNRESET) {
		return nil, fmt.Errorf("не удалось передать назначение локальной службе: %w", writeErr)
	}
	closeErr := conn.(*net.UnixConn).CloseWrite()
	if closeErr != nil && !errors.Is(closeErr, syscall.ENOTCONN) && !errors.Is(closeErr, syscall.EPIPE) {
		return nil, fmt.Errorf("не удалось завершить ввод назначения: %w", closeErr)
	}
	response, err := io.ReadAll(io.LimitReader(conn, maxRuntimeResponse+1))
	if ctx.Err() != nil {
		return nil, fmt.Errorf("локальная служба не завершила прогон: %w", ctx.Err())
	}
	if err == nil && len(response) > maxRuntimeResponse {
		return nil, errors.New("ответ службы проверки слишком большой")
	}
	if err == nil && len(response) == 0 {
		return nil, errRuntimeSocketNoResponse
	}
	return response, err
}

func requestRuntimeSSH(ctx context.Context, profile reviewaudit.RuntimeClient, identitySocket string, body []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", "-F", "/dev/null", "-T",
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ClearAllForwardings=yes",
		"-o", "ForwardAgent=no", "-o", "StrictHostKeyChecking=yes", "-o", "UpdateHostKeys=no",
		"-o", "GlobalKnownHostsFile=/dev/null", "-o", "UserKnownHostsFile="+profile.KnownHosts,
		"-p", strconv.Itoa(profile.Port), "-l", profile.User, "--", profile.Host)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	if filepath.IsAbs(identitySocket) {
		cmd.Env = append(cmd.Env, "SSH_AUTH_SOCK="+identitySocket)
	}
	cmd.Stdin = bytes.NewReader(body)
	cmd.WaitDelay = 3 * time.Second
	var out runtimeResponseBuffer
	cmd.Stdout = &out
	var diagnostic runtimeResponseBuffer
	cmd.Stderr = &diagnostic
	err := cmd.Run()
	switch {
	case out.exceeded:
		return nil, errors.New("ответ службы проверки слишком большой")
	case ctx.Err() != nil:
		return nil, fmt.Errorf("командная служба не завершила прогон: %w", ctx.Err())
	case err != nil:
		return nil, runtimeSSHFailure(profile.Host, diagnostic.body.String())
	case out.body.Len() == 0:
		return nil, runtimeTeamNoResponse(profile.Host)
	default:
		return out.body.Bytes(), nil
	}
}

func runtimeSSHFailure(host, diagnostic string) error {
	switch {
	case strings.Contains(diagnostic, "Host key verification failed"), strings.Contains(diagnostic, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
		return fmt.Errorf("ключ узла службы %s не подтверждён, сверьте закреплённый ключ с владельцем", host)
	case strings.Contains(diagnostic, "Permission denied"):
		return fmt.Errorf("SSH-доступ к службе %s отклонён, проверьте ключ участника", host)
	case strings.Contains(diagnostic, errRuntimeSocketNoResponse.Error()):
		return runtimeTeamNoResponse(host)
	default:
		return fmt.Errorf("командная служба %s недоступна, проверьте соединение и запущенную службу", host)
	}
}

func runtimeTeamNoResponse(host string) error {
	return fmt.Errorf("командная служба %s закрыла подключение без ответа, проверьте службу и повторите прогон", host)
}

type runtimeResponseBuffer struct {
	body     bytes.Buffer
	exceeded bool
}

func (b *runtimeResponseBuffer) Write(p []byte) (int, error) {
	if len(p) > maxRuntimeResponse-b.body.Len() {
		b.exceeded = true
		return 0, errors.New("ответ службы проверки слишком большой")
	}
	return b.body.Write(p)
}
