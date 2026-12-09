package uigate

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
)

type gitSnapshot struct {
	root, ref, commit, prefix string
	limit                     time.Duration
}

func captureGit(root, ref string) (gitSnapshot, error) {
	if ref == "" {
		ref = "HEAD"
	}
	limit, err := gitrun.Timeout()
	if err != nil {
		return gitSnapshot{}, err
	}
	g := gitSnapshot{root: root, ref: ref, limit: limit}
	raw, err := g.run("rev-parse", "--show-prefix", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return g, err
	}
	prefix, oid, ok := strings.Cut(strings.TrimSuffix(raw, "\n"), "\n")
	if !ok || !commitID.MatchString(oid) {
		return g, fmt.Errorf("Git не вернул коммит для %s", ref)
	}
	g.prefix, g.commit = prefix, oid
	return g, nil
}

func (g gitSnapshot) run(args ...string) (string, error) {
	return gitrun.RunRaw(g.root, append([]string{"--no-replace-objects"}, args...), g.limit)
}

func (g gitSnapshot) confirm() error {
	head, err := g.run("rev-parse", "--verify", "--end-of-options", g.ref+"^{commit}")
	if err != nil {
		return err
	}
	if strings.TrimSpace(head) != g.commit {
		return fmt.Errorf("Git-вершина %s изменилась", g.ref)
	}
	return nil
}

func (g gitSnapshot) read(rel string) (string, bool, error) {
	out, err := g.catFiles([]string{g.commit + ":" + path.Join(g.prefix, rel)})
	if err != nil {
		return "", false, err
	}
	return out[0].data, out[0].found, nil
}

type gitBlob struct {
	data  string
	found bool
}

func (g gitSnapshot) catFiles(objects []string) ([]gitBlob, error) {
	out, err := gitrun.RunInput(g.root, []string{"--no-replace-objects", "cat-file", "--batch"}, strings.NewReader(strings.Join(objects, "\n")+"\n"), g.limit)
	if err != nil {
		return nil, err
	}
	blobs := make([]gitBlob, 0, len(objects))
	for _, object := range objects {
		header, remaining, ok := strings.Cut(out, "\n")
		if !ok {
			return nil, fmt.Errorf("неполный ответ Git для %s", object)
		}
		if header == object+" missing" {
			blobs = append(blobs, gitBlob{})
			out = remaining
			continue
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" {
			return nil, fmt.Errorf("Git-объект %s не является файлом", object)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size >= len(remaining) || remaining[size] != '\n' {
			return nil, fmt.Errorf("неполный Git-файл %s", object)
		}
		blobs = append(blobs, gitBlob{data: remaining[:size], found: true})
		out = remaining[size+1:]
	}
	if out != "" {
		return nil, fmt.Errorf("лишние данные в ответе Git")
	}
	return blobs, nil
}
