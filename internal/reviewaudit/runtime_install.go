package reviewaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type runtimeProfileBundle struct {
	Origin     string        `json:"origin"`
	Profile    RuntimeClient `json:"profile"`
	PublicKey  string        `json:"public_key"`
	KnownHosts string        `json:"known_hosts,omitempty"`
}

// InstallRuntimeProfile installs public client configuration supplied by the
// service owner. Replacement of trust requires a separate administrator action.
func InstallRuntimeProfile(data []byte) (string, error) {
	if os.Geteuid() != 0 {
		return "", errors.New("установка системного профиля в /etc/devkit требует прав администратора")
	}
	return installRuntimeProfile("/etc", 0, data)
}

func installRuntimeProfile(system string, owner uint32, data []byte) (string, error) {
	if err := CheckRuntimeJSON(data); err != nil {
		return "", err
	}
	var bundle runtimeProfileBundle
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&bundle); err != nil {
		return "", err
	}
	if bundle.Origin == "" || strings.TrimSpace(bundle.Origin) != bundle.Origin || strings.ContainsAny(bundle.Origin, "\x00\r\n") {
		return "", errors.New("origin: укажите точное значение origin проекта")
	}
	if err := bundle.Profile.validate(); err != nil {
		return "", err
	}
	key := strings.Fields(bundle.PublicKey)
	if len(key) != 2 || key[0] != "ssh-ed25519" || strings.ContainsAny(bundle.PublicKey, "\x00\r\n") {
		return "", errors.New("public_key: укажите один открытый ключ Ed25519 без комментария")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-l", "-f", "-")
	cmd.Stdin = strings.NewReader(bundle.PublicKey + "\n")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	if err := cmd.Run(); err != nil {
		return "", errors.New("public_key: укажите действительный открытый ключ Ed25519 подписанта")
	}
	if bundle.Profile.Mode == "team" && strings.TrimSpace(bundle.KnownHosts) == "" {
		return "", errors.New("known_hosts: в режиме team укажите закреплённый ключ узла")
	}
	if bundle.Profile.Mode == "local" && bundle.KnownHosts != "" {
		return "", errors.New("known_hosts: удалите ключ узла из комплекта local")
	}
	if len(bundle.KnownHosts) > 64<<10 || strings.ContainsRune(bundle.KnownHosts, '\x00') {
		return "", errors.New("known_hosts: укажите список ключей до 65536 байт без нулевых байтов")
	}
	if bundle.Profile.Mode == "team" {
		if err := bundle.checkKnownHost(ctx); err != nil {
			return "", err
		}
	}
	root := filepath.Join(system, managedTrustDir)
	for _, dir := range []string{filepath.Dir(root), root} {
		if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || !hasProtectedRuntimeOwnership(info, owner) {
			return "", fmt.Errorf("каталог %s должен принадлежать администратору", dir)
		}
	}
	lock, err := os.Open(root)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", fmt.Errorf("другая установка профиля ещё выполняется: %w", err)
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer base.Close()
	project := RuntimeProjectID(bundle.Origin)
	profile, err := json.Marshal(bundle.Profile)
	if err != nil {
		return "", err
	}
	list := bundle.Profile.Runner + " namespaces=\"devkit-style-001\" " + strings.Join(key, " ") + "\n"
	type profileFile struct {
		name string
		body []byte
	}
	files := []profileFile{
		{project + ".managed", []byte("managed\n")},
		{project + ".json", append(profile, '\n')},
	}
	if bundle.Profile.Mode == "team" {
		files = append(files, profileFile{project + ".known_hosts", []byte(strings.TrimSpace(bundle.KnownHosts) + "\n")})
	}
	// Publish trust after its client settings have been placed.
	files = append(files, profileFile{project + ".allowed_signers", []byte(list)})
	var missing []int
	for i, file := range files {
		if _, err := base.Lstat(file.name); errors.Is(err, os.ErrNotExist) {
			missing = append(missing, i)
			continue
		} else if err != nil {
			return "", err
		}
		old, err := readRuntimeClientFile(base, file.name, owner)
		if err != nil {
			return "", err
		}
		if !bytes.Equal(old, file.body) {
			return "", fmt.Errorf("профиль %s уже отличается, обратитесь к владельцу выпуска", file.name)
		}
	}
	for _, i := range missing {
		file := files[i]
		f, err := os.CreateTemp(root, ".profile-")
		if err != nil {
			return "", err
		}
		tmp := f.Name()
		defer os.Remove(tmp)
		_, writeErr := f.Write(file.body)
		modeErr := f.Chmod(0644)
		closeErr := f.Close()
		if err := errors.Join(writeErr, modeErr, closeErr); err != nil {
			return "", err
		}
		if err := os.Link(tmp, filepath.Join(root, file.name)); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("независимая проверка %s: профиль %s установлен, подписант %s",
		bundle.Profile.Mode, project, bundle.Profile.Runner), nil
}

func (bundle runtimeProfileBundle) checkKnownHost(ctx context.Context) error {
	host := strings.ToLower(bundle.Profile.Host)
	if bundle.Profile.Port != 22 {
		host = fmt.Sprintf("[%s]:%d", host, bundle.Profile.Port)
	}
	// A revoked entry can match the host but cannot supply its trusted key.
	var pinned strings.Builder
	for line := range strings.SplitSeq(bundle.KnownHosts, "\n") {
		if fields := strings.Fields(line); len(fields) != 0 && fields[0] != "@revoked" {
			pinned.WriteString(line)
			pinned.WriteByte('\n')
		}
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-F", host, "-l", "-f", "/dev/stdin")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.Stdin = strings.NewReader(pinned.String())
	if err := cmd.Run(); err != nil {
		return errors.New("known_hosts: укажите подтверждённый ключ для host и port профиля team")
	}
	return nil
}
