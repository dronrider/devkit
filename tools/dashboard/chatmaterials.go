package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

type chatMaterial struct {
	Title string `json:"title"`
	Kind  string `json:"kind"`
	path  string
}

const (
	visualizeOpen  = "\ue200visualize\ue202"
	visualizeClose = "\ue201"
	visualizeLimit = 1 << 20
)

func materialKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return "image"
	case ".html", ".htm":
		return "preview"
	}
	return ""
}

func newChatMaterial(path, title string) chatMaterial {
	if !filepath.IsAbs(path) || strings.IndexByte(path, 0) >= 0 {
		return chatMaterial{}
	}
	path = filepath.Clean(path)
	title = strings.TrimSpace(title)
	if title == "" {
		title = filepath.Base(path)
	}
	return chatMaterial{Title: title, Kind: materialKind(path), path: path}
}

func visualizeMaterial(line string) (chatMaterial, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(line), visualizeOpen)
	if !ok {
		return chatMaterial{}, false
	}
	raw, ok = strings.CutSuffix(raw, visualizeClose)
	if !ok {
		return chatMaterial{}, false
	}
	var ref struct{ Path, Title string }
	if json.Unmarshal([]byte(raw), &ref) != nil {
		return chatMaterial{}, false
	}
	material := newChatMaterial(ref.Path, ref.Title)
	return material, material.Kind != ""
}

// Markdown-ссылка на локальную картинку приходит от Codex рядом с обычным
// текстом. Строчный код пропускается, как и целый блок кода ниже.
var appImageLink = regexp.MustCompile("\x60[^\x60]*\x60|!?\\[([^\\]\\n]*)\\]\\((<[^>\\n]+>|[^)\\n]+)\\)")

func appMaterials(text string) (string, []chatMaterial) {
	if !strings.Contains(text, visualizeOpen) && !strings.Contains(text, "](") {
		return text, nil
	}
	var materials []chatMaterial
	lines := strings.Split(text, "\n")
	code := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "\x60\x60\x60") {
			code = !code
			continue
		}
		if code {
			continue
		}
		if material, ok := visualizeMaterial(line); ok {
			materials = append(materials, material)
			lines[i] = ""
			continue
		}
		var cleaned strings.Builder
		from := 0
		for _, match := range appImageLink.FindAllStringSubmatchIndex(line, -1) {
			if match[4] < 0 {
				continue
			}
			label, rawPath := line[match[2]:match[3]], line[match[4]:match[5]]
			path := strings.TrimSuffix(strings.TrimPrefix(rawPath, "<"), ">")
			path, err := url.PathUnescape(strings.TrimPrefix(path, "sandbox:"))
			if err != nil {
				continue
			}
			if material := newChatMaterial(path, label); material.Kind == "image" {
				materials = append(materials, material)
				if line[match[0]] == '!' {
					cleaned.WriteString(line[from:match[0]])
					from = match[0] + 1
				}
			}
		}
		if from > 0 {
			cleaned.WriteString(line[from:])
			lines[i] = cleaned.String()
		}
	}
	return strings.Join(lines, "\n"), materials
}

// Адрес материала указывает на запись ленты и номер вложения в ней. Путь
// читается из самой реплики, поэтому браузер не может подставить свой файл.
func (s *server) appMaterial(sid string, seq, index int) chatMaterial {
	file, err := os.Open(s.appFeedFile(sid))
	if err != nil {
		return chatMaterial{}
	}
	defer file.Close()
	offset, ok := s.appFeedIndex(sid).lineOffset(file, seq)
	if !ok {
		return chatMaterial{}
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return chatMaterial{}
	}
	line, err := bufio.NewReader(file).ReadBytes('\n')
	if err != nil && err != io.EOF {
		return chatMaterial{}
	}
	var item reply
	if json.Unmarshal(line, &item) != nil || item.Role != "assistant" {
		return chatMaterial{}
	}
	_, materials := appMaterials(item.Text)
	if index >= len(materials) {
		return chatMaterial{}
	}
	return materials[index]
}

func openChatMaterial(root, path string, expected os.FileInfo) (*os.File, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, os.ErrNotExist
	}
	dir, name, found := strings.Cut(rel, string(filepath.Separator))
	if !found || (dir != ".devkit" && dir != "work") {
		return nil, os.ErrNotExist
	}
	if expected == nil {
		expected, err = os.Lstat(root)
		if err != nil || !expected.IsDir() {
			return nil, os.ErrNotExist
		}
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	openedTreeInfo, err := tree.Stat(".")
	if err != nil || !os.SameFile(expected, openedTreeInfo) {
		return nil, os.ErrNotExist
	}
	dirInfo, err := tree.Lstat(dir)
	if err != nil || !dirInfo.IsDir() {
		return nil, os.ErrNotExist
	}
	materials, err := tree.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer materials.Close()
	openedDirInfo, err := materials.Stat(".")
	if err != nil || !os.SameFile(dirInfo, openedDirInfo) {
		return nil, os.ErrNotExist
	}
	// Имя артефакта должно принадлежать самому файлу. Символьная ссылка
	// с окончанием .html могла бы указывать на конфигурацию в том же каталоге.
	info, err := materials.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	// O_NONBLOCK позволяет проверить тип, если файл успели заменить каналом.
	file, err := materials.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	openedInfo, err := file.Stat()
	if err != nil || !os.SameFile(info, openedInfo) {
		file.Close()
		return nil, os.ErrNotExist
	}
	return file, nil
}

func sameMaterialFile(first, second string) bool {
	if !filepath.IsAbs(first) || !filepath.IsAbs(second) {
		return false
	}
	a, err := os.Stat(first)
	if err != nil {
		return false
	}
	b, err := os.Stat(second)
	return err == nil && os.SameFile(a, b)
}

func materialWorktree(root, task, path string) (string, os.FileInfo) {
	if !taskParamRe.MatchString(task) {
		return "", nil
	}
	tree := chatTree(root, task)
	if tree == root {
		return "", nil
	}
	rel, err := filepath.Rel(tree, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", nil
	}
	info, err := os.Lstat(tree)
	if err != nil || !info.IsDir() {
		return "", nil
	}
	scope, err := gitLine(tree, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	parts := strings.Split(scope, "\n")
	if err != nil || len(parts) != 3 || !sameMaterialFile(tree, parts[0]) {
		return "", nil
	}
	gitDir, commonDir := parts[1], parts[2]
	if !sameMaterialFile(filepath.Dir(gitDir), filepath.Join(commonDir, "worktrees")) {
		return "", nil
	}
	// Регистрация указывает обратно на .git именно этого дерева.
	link, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
	if err != nil {
		return "", nil
	}
	target := strings.TrimSpace(string(link))
	if !filepath.IsAbs(target) {
		target = filepath.Join(gitDir, target)
	}
	if !sameMaterialFile(filepath.Join(tree, ".git"), target) {
		return "", nil
	}
	owner, err := gitLine(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || !sameMaterialFile(owner, commonDir) {
		return "", nil
	}
	return tree, info
}

func (s *server) handleChatMaterial(w http.ResponseWriter, r *http.Request) {
	project := s.findProject(w, r, "материал разговора")
	if project == nil {
		return
	}
	missing := func() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Материал недоступен"})
	}
	sid := r.PathValue("sid")
	seq, seqErr := strconv.Atoi(r.PathValue("seq"))
	index, indexErr := strconv.Atoi(r.PathValue("index"))
	if !sessionIDRe.MatchString(sid) || seqErr != nil || indexErr != nil || seq < 0 || index < 0 {
		missing()
		return
	}
	st := s.chatStoreRead(sid)
	if st.Protocol == "" || st.Project != project.Name {
		missing()
		return
	}
	material := s.appMaterial(sid, seq, index)
	if material.Kind == "" {
		missing()
		return
	}
	file, err := openChatMaterial(project.Path, material.path, nil)
	if err != nil {
		if tree, info := materialWorktree(project.Path, st.Task, material.path); info != nil {
			file, err = openChatMaterial(tree, material.path, info)
		}
	}
	if err != nil {
		missing()
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > shotLimit {
		missing()
		return
	}
	headers := w.Header()
	content := io.NewSectionReader(file, 0, info.Size())
	if material.Kind == "image" {
		var sig [12]byte
		n, _ := io.ReadFull(content, sig[:])
		switch shotExt(sig[:n]) {
		case ".png":
			headers.Set("Content-Type", "image/png")
		case ".jpg":
			headers.Set("Content-Type", "image/jpeg")
		case ".gif":
			headers.Set("Content-Type", "image/gif")
		case ".webp":
			headers.Set("Content-Type", "image/webp")
		default:
			missing()
			return
		}
	} else {
		if info.Size() > visualizeLimit {
			missing()
			return
		}
		headers.Set("Content-Type", "text/html; charset=utf-8")
		// CSP действует и при открытии URL напрямую: скрипты макета работают
		// в непрозрачном origin без доступа к сети, хранилищу и API дашборда.
		headers.Set("Content-Security-Policy", "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		headers.Set("Referrer-Policy", "no-referrer")
	}
	headers.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filepath.Base(material.path), info.ModTime(), content)
}
