package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttestDarwinLaunchDaemonUsesDedicatedIdentity(t *testing.T) {
	s := runtimeService{Runner: "devkit-rt-fixture"}
	manager, socketDir := setupRuntimeServicePaths(&s, strings.Repeat("a", 64))
	if manager != "/Library/LaunchDaemons" || socketDir != filepath.Dir(s.Socket) ||
		len(s.Socket) >= 104 || strings.HasPrefix(s.Socket, s.State+"/") {
		t.Fatalf("каталоги службы: %+v, %s, %s", s, manager, socketDir)
	}
	files := runtimeSetupFiles(s, "/path/with & spaces/agentctl", "dkrt-fixture", "/etc/devkit/project.json", "developer", manager)
	if len(files) != 1 || filepath.Base(files[0].path) != "ru.devkit.devkit-rt-fixture.plist" {
		t.Fatalf("plist службы: %+v", files)
	}
	cmd := exec.Command("/usr/bin/plutil", "-lint", "-")
	cmd.Stdin = strings.NewReader(string(files[0].body))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("plist не читается: %v\n%s", err, output)
	}
	plist := string(files[0].body)
	for _, expected := range []string{
		"<key>UserName</key><string>dkrt-fixture</string>",
		"<key>GroupName</key><string>dkrt-fixture</string>",
		"<string>/path/with &amp; spaces/agentctl</string><string>attest-serve</string>",
		"<key>KeepAlive</key><true/>",
	} {
		if !strings.Contains(plist, expected) {
			t.Fatalf("plist не содержит %s", expected)
		}
	}
}

func TestAttestDarwinAccountResumesAndKeepsUID(t *testing.T) {
	const account, project = "dkrt-fixture", "fixture"
	records := map[string]map[string]string{}
	writes := 0
	interrupted := true
	list := func(_ context.Context, args ...string) ([]byte, error) {
		switch args[0] {
		case "-list":
			result := "system\nother\n"
			if len(args) == 3 {
				result = "system 0\nother 300\n"
			}
			if record := records[args[1]+"/"+account]; record != nil {
				if len(args) == 2 {
					result += account + "\n"
				} else if id := record[args[2]]; id != "" {
					result += account + " " + id + "\n"
				}
			}
			return []byte(result), nil
		case "-create":
			if records[args[1]] == nil {
				records[args[1]] = make(map[string]string)
			}
			if args[2] == "UniqueID" && interrupted {
				interrupted = false
				return nil, errors.New("прерывание до назначения UID")
			}
			records[args[1]][args[2]] = args[3]
			writes++
			return nil, nil
		default:
			return nil, fmt.Errorf("неизвестное действие %s", args[0])
		}
	}
	dscl := func(_ context.Context, args ...string) ([]byte, error) {
		var body strings.Builder
		body.WriteString("<plist><dict>")
		for key, value := range records[args[1]] {
			fmt.Fprintf(&body, "<key>dsAttrTypeStandard:%s</key><array><string>%s</string></array>", key, value)
		}
		body.WriteString("</dict></plist>")
		return []byte(body.String()), nil
	}
	ctx := context.Background()
	if _, err := setupDarwinRuntimeAccount(ctx, dscl, list, account, project); err == nil {
		t.Fatal("прерванная настройка вернула успех")
	}
	id, err := setupDarwinRuntimeAccount(ctx, dscl, list, account, project)
	if err != nil || id != 301 {
		t.Fatalf("выделение отдельного UID: %d, %v", id, err)
	}
	const userPath = "/Users/" + account
	previousWrites := writes
	if again, err := setupDarwinRuntimeAccount(ctx, dscl, list, account, project); err != nil || again != id || writes != previousWrites {
		t.Fatalf("повтор внёс изменение: %d, %v, записей %d", again, err, writes-previousWrites)
	}
	records[userPath]["UserShell"] = "/bin/sh"
	if _, err := setupDarwinRuntimeAccount(ctx, dscl, list, account, project); err == nil || writes != previousWrites {
		t.Fatal("установка приняла или изменила чужое свойство учётной записи")
	}
}
