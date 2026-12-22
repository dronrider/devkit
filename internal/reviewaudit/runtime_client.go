package reviewaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type RuntimeClient struct {
	Project    string `json:"-"`
	KnownHosts string `json:"-"`
	Mode       string `json:"mode"`
	Runner     string `json:"runner"`
	Socket     string `json:"socket,omitempty"`
	Host       string `json:"host,omitempty"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
}

// ManagedRuntimeClient returns nil without error if the project has no system profile.
func ManagedRuntimeClient(root string) (*RuntimeClient, error) {
	return loadRuntimeClient("/etc", 0, root)
}

func loadRuntimeClient(system string, owner uint32, root string) (*RuntimeClient, error) {
	trust, err := managedRuntimeTrust(system, owner, root)
	if err != nil || !trust.managed {
		return nil, err
	}
	project := strings.TrimSuffix(filepath.Base(trust.allowed), ".allowed_signers")
	base, err := os.OpenRoot(filepath.Dir(trust.allowed))
	if err != nil {
		return nil, err
	}
	defer base.Close()
	body, err := readRuntimeClientFile(base, project+".json", owner)
	if err != nil {
		return nil, fmt.Errorf("профиль независимой проверки: %w", err)
	}
	var p RuntimeClient
	if err := CheckRuntimeJSON(body); err != nil {
		return nil, errors.New("профиль независимой проверки должен содержать один JSON-объект без повторных полей")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return nil, errors.New("профиль независимой проверки содержит неизвестные поля или значения")
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	p.Project = project
	if p.Mode == "team" {
		name := project + ".known_hosts"
		if _, err := readRuntimeClientFile(base, name, owner); err != nil {
			return nil, fmt.Errorf("доверие к узлу службы: %w", err)
		}
		p.KnownHosts = filepath.Join(filepath.Dir(trust.allowed), name)
	}
	return &p, nil
}

func (p RuntimeClient) validate() error {
	if !runtimePrincipal.MatchString(p.Runner) {
		return errors.New("в runner укажите имя подписанта из списка доверия без пробелов")
	}
	switch p.Mode {
	case "local":
		if !filepath.IsAbs(p.Socket) || filepath.Clean(p.Socket) != p.Socket ||
			strings.ContainsAny(p.Socket, "\x00\r\n") {
			return errors.New("socket должен быть абсолютным нормализованным путём к сокету службы")
		}
		if p.Host != "" || p.User != "" || p.Port != 0 {
			return errors.New("в профиле local удалите поля host, user и port")
		}
	case "team":
		switch {
		case p.Socket != "":
			return errors.New("в профиле team удалите поле socket")
		case !validRuntimeHost(p.Host):
			return errors.New("в host укажите имя или IP-адрес службы")
		case !runtimePrincipal.MatchString(p.User):
			return errors.New("в user укажите учётную запись службы без пробелов")
		case p.Port < 1 || p.Port > 65535:
			return errors.New("в port укажите число от 1 до 65535")
		}
	default:
		return errors.New("в mode укажите local или team")
	}
	return nil
}

var (
	runtimePrincipal = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	runtimeHost      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
)

func validRuntimeHost(host string) bool {
	return runtimeHost.MatchString(host) || net.ParseIP(host) != nil
}

func readRuntimeClientFile(root *os.Root, name string, owner uint32) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("владелец проверки устанавливает %s", name)
		}
		return nil, err
	}
	const limit = 64 << 10
	if !info.Mode().IsRegular() || !hasProtectedRuntimeOwnership(info, owner) || info.Size() == 0 || info.Size() > limit {
		return nil, fmt.Errorf("нужен непустой защищённый файл %s размером до %d байт", name, limit)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || len(body) > limit {
		return nil, fmt.Errorf("нужен непустой файл %s размером до %d байт", name, limit)
	}
	return body, nil
}
