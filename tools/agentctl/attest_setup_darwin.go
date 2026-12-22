package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func setupRuntimeServicePaths(s *runtimeService, project string) (string, string) {
	const root = "/private/var/db/devkit-style"
	s.State = filepath.Join(root, project)
	socketDir := filepath.Join(root, "s-"+project[:16])
	s.Socket = filepath.Join(socketDir, "review.sock")
	return "/Library/LaunchDaemons", socketDir
}

func darwinRuntimeLabel(s runtimeService) string { return "ru.devkit." + s.Runner }

func setupRuntimeFiles(s runtimeService, binary, account, conf, _, manager string) []runtimeSetupFile {
	var args bytes.Buffer
	for _, arg := range []string{binary, "attest-serve", conf} {
		args.WriteString("<string>")
		_ = xml.EscapeText(&args, []byte(arg))
		args.WriteString("</string>")
	}
	label := darwinRuntimeLabel(s)
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key><string>%s</string>
    <key>ProgramArguments</key><array>%s</array>
    <key>UserName</key><string>%s</string>
    <key>GroupName</key><string>%s</string>
    <key>KeepAlive</key><true/>
    <key>HardResourceLimits</key>
    <dict>
        <key>Core</key><integer>0</integer>
        <key>FileSize</key><integer>134217728</integer>
    </dict>
</dict>
</plist>
`, label, args.String(), account, account)
	return []runtimeSetupFile{{filepath.Join(manager, label+".plist"), []byte(body)}}
}

func setupRuntimeStart(ctx context.Context, s runtimeService, manager string) error {
	const launchctl = "/bin/launchctl"
	label := darwinRuntimeLabel(s)
	target := "system/" + label
	plist := filepath.Join(manager, label+".plist")
	if _, err := setupRuntimeCommand(ctx, launchctl, "print", target); err != nil {
		if _, err := setupRuntimeCommand(ctx, launchctl, "bootstrap", "system", plist); err != nil {
			return fmt.Errorf("не удалось загрузить %s из %s, проверьте состояние службы: %w", target, plist, err)
		}
	}
	// The installer will verify a fresh signed probe before trusting the job.
	return waitRuntimeSocket(ctx, s.Socket)
}

func checkRuntimeRepairService(ctx context.Context, s runtimeService) error {
	const launchctl = "/bin/launchctl"
	label := darwinRuntimeLabel(s)
	states, err := setupRuntimeCommand(ctx, launchctl, "print-disabled", "system")
	if err != nil {
		return fmt.Errorf("не удалось подтвердить состояние %s в launchd", label)
	}
	for _, line := range strings.Split(string(states), "\n") {
		name, state, found := strings.Cut(strings.TrimSpace(line), " => ")
		if found && name == strconv.Quote(label) && state != "enabled" && state != "false" {
			return fmt.Errorf("служба %s отключена, проверьте настройку launchd", label)
		}
	}
	status, err := setupRuntimeCommand(ctx, launchctl, "print", "system/"+label)
	if err != nil || !strings.Contains(string(status), "\n\tstate = running\n") {
		return fmt.Errorf("служба %s не работает, проверьте состояние launchd", label)
	}
	return nil
}

func waitRuntimeSocket(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	dialer := net.Dialer{Timeout: time.Second}
	for {
		conn, err := dialer.DialContext(ctx, "unix", path)
		if err == nil {
			return conn.Close()
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("служба launchd не открыла сокет %s: %w", path, err)
		case <-tick.C:
		}
	}
}

func setupRuntimeAs(ctx context.Context, login, binary string, args ...string) ([]byte, error) {
	return setupRuntimeCommand(ctx, "/usr/bin/sudo", append([]string{"-n", "-H", "-u", login, "--", binary}, args...)...)
}

func validRuntimeSetupExecutable(binary string) bool { return !strings.ContainsAny(binary, "\r\n") }

type darwinRuntimeDirectory func(context.Context, ...string) ([]byte, error)

func setupRuntimeAccount(ctx context.Context, name, project, serviceDir string) (int, int, error) {
	lock, err := os.OpenFile(filepath.Join(serviceDir, ".accounts.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return 0, 0, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return 0, 0, errors.New("другая установка создаёт системную учётную запись, повторите попытку")
	}
	dscl := func(ctx context.Context, args ...string) ([]byte, error) {
		return setupRuntimeCommand(ctx, "/usr/bin/dscl", append([]string{"-plist", "."}, args...)...)
	}
	list := func(ctx context.Context, args ...string) ([]byte, error) {
		return setupRuntimeCommand(ctx, "/usr/bin/dscl", append([]string{"."}, args...)...)
	}
	id, err := setupDarwinRuntimeAccount(ctx, dscl, list, name, project)
	return id, id, err
}

type darwinRuntimeRecord struct {
	path       string
	idProperty string
	values     map[string]string
}

func setupDarwinRuntimeAccount(ctx context.Context, dscl, list darwinRuntimeDirectory, name, project string) (int, error) {
	marker := "Devkit STYLE-001 " + project
	var records []darwinRuntimeRecord
	occupied := make(map[int]bool)
	accountID := 0
	for _, record := range []darwinRuntimeRecord{
		{path: "/Groups/" + name, idProperty: "PrimaryGroupID"},
		{path: "/Users/" + name, idProperty: "UniqueID"},
	} {
		collection := filepath.Dir(record.path)
		names, err := list(ctx, "-list", collection)
		if err != nil {
			return 0, err
		}
		for _, candidate := range strings.Fields(string(names)) {
			if candidate != name {
				continue
			}
			data, err := dscl(ctx, "-read", record.path)
			if err != nil {
				return 0, err
			}
			record.values, err = readDarwinRuntimeRecord(data)
			if err != nil {
				return 0, err
			}
			if record.values["RealName"] != marker {
				return 0, fmt.Errorf("имя системной записи %s уже занято", record.path)
			}
			if value := record.values[record.idProperty]; value != "" {
				id, err := strconv.Atoi(value)
				if err != nil || id < 300 || id >= 500 || (accountID != 0 && accountID != id) {
					return 0, fmt.Errorf("системная запись %s содержит чужой идентификатор", record.path)
				}
				accountID = id
			}
			break
		}
		ids, err := list(ctx, "-list", collection, record.idProperty)
		if err != nil {
			return 0, err
		}
		for _, line := range strings.Split(string(ids), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] != name {
				if id, err := strconv.Atoi(fields[1]); err == nil {
					occupied[id] = true
				}
			}
		}
		records = append(records, record)
	}
	if accountID != 0 && occupied[accountID] {
		return 0, errors.New("идентификатор служебной записи уже используется другой учётной записью")
	}
	if accountID == 0 {
		for id := 300; id < 500; id++ {
			if !occupied[id] {
				accountID = id
				break
			}
		}
		if accountID == 0 {
			return 0, errors.New("нет свободного идентификатора системной учётной записи")
		}
	}
	id := strconv.Itoa(accountID)
	attributes := [][][2]string{
		{{"RealName", marker}, {"PrimaryGroupID", id}},
		{{"RealName", marker}, {"Password", "*"}, {"UserShell", "/usr/bin/false"},
			{"NFSHomeDirectory", "/var/empty"}, {"IsHidden", "1"}, {"PrimaryGroupID", id}, {"UniqueID", id}},
	}
	for i, record := range records {
		for _, attribute := range attributes[i] {
			if value := record.values[attribute[0]]; value != "" && value != attribute[1] {
				return 0, fmt.Errorf("системная запись %s содержит чужое значение %s", record.path, attribute[0])
			}
		}
	}
	for i, record := range records {
		for _, attribute := range attributes[i] {
			if record.values[attribute[0]] == "" {
				if _, err := list(ctx, "-create", record.path, attribute[0], attribute[1]); err != nil {
					return 0, err
				}
			}
		}
	}
	return accountID, nil
}

func readDarwinRuntimeRecord(body []byte) (map[string]string, error) {
	var plist struct {
		Keys   []string `xml:"dict>key"`
		Arrays []struct {
			Values []string `xml:"string"`
		} `xml:"dict>array"`
	}
	if err := xml.Unmarshal(body, &plist); err != nil {
		return nil, err
	}
	if len(plist.Keys) != len(plist.Arrays) {
		return nil, errors.New("не удалось прочитать свойства системной записи macOS")
	}
	values := make(map[string]string)
	for i, key := range plist.Keys {
		if strings.HasPrefix(key, "dsAttrTypeStandard:") && len(plist.Arrays[i].Values) != 0 {
			values[strings.TrimPrefix(key, "dsAttrTypeStandard:")] = strings.Join(plist.Arrays[i].Values, "\n")
		}
	}
	return values, nil
}
