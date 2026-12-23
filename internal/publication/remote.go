package publication

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/dronrider/devkit/internal/gitrun"
)

// endpoint configures a private remote for one invocation. Explicit pushurl
// suppresses pushInsteadOf. A single insteadOf expansion produces the already
// resolved address, without rewriting the literal address a second time.
type endpoint struct {
	name string
	env  []string
	key  string
}

// Destination gives the release gate read access to the pinned push endpoint.
type Destination struct {
	root, target string
	endpoint     endpoint
}

// SharesFetch reports whether origin's read URL is also the push endpoint.
func (d Destination) SharesFetch() bool { return fetchUsesTarget(d.root, d.target) }

// TagCommit reads the exact destination tag without updating the local tag.
// An empty result means that the destination has no such tag.
func (d Destination) TagCommit(name string) (string, error) {
	ref := "refs/tags/" + name
	sha, err := d.endpoint.readRef(d.root, ref)
	if err != nil || sha == "" {
		return sha, err
	}
	if err := d.endpoint.fetchMissing(d.root, ref, sha); err != nil {
		return "", fmt.Errorf("тег %s не удалось привязать к коммиту на origin: %w", ref, err)
	}
	return git(d.root, "rev-parse", "--verify", sha+"^{commit}")
}

// DestinationTag reads a tag at origin's effective push URL.
func DestinationTag(root, name string) (string, error) {
	target, err := destination(root)
	if err != nil {
		return "", err
	}
	conn, err := makeEndpoint(root, target)
	if err != nil {
		return "", err
	}
	return (Destination{root: root, target: target, endpoint: conn}).TagCommit(name)
}

func makeEndpoint(root, target string) (endpoint, error) {
	id, err := newID()
	if err != nil {
		return endpoint{}, err
	}
	name := "devkit-publication-" + id
	token := "devkit-publication:" + id
	count := 0
	if raw := os.Getenv("GIT_CONFIG_COUNT"); raw != "" {
		count, err = strconv.Atoi(raw)
		if err != nil || count < 0 {
			return endpoint{}, fmt.Errorf("неверный GIT_CONFIG_COUNT")
		}
	}
	settings := []struct{ name, value string }{
		{"remote." + name + ".url", token},
		{"remote." + name + ".pushurl", token},
		{"url." + target + ".insteadOf", token},
	}
	conn := endpoint{name: name, key: key(target)}
	for i, entry := range settings {
		n := strconv.Itoa(count + i)
		conn.env = append(conn.env, "GIT_CONFIG_KEY_"+n+"="+entry.name, "GIT_CONFIG_VALUE_"+n+"="+entry.value)
	}
	conn.env = append(conn.env, "GIT_CONFIG_COUNT="+strconv.Itoa(count+len(settings)))
	// remote get-url rejects a remote defined only in the process config
	// on some Git builds. remote -v uses the actual transport configuration.
	configured, err := conn.run(root, "remote", "-v")
	if err != nil {
		return endpoint{}, fmt.Errorf("не удалось проверить закреплённый адрес origin")
	}
	var pushTargets, fetchTargets int
	for _, line := range strings.Split(configured, "\n") {
		if !strings.HasPrefix(line, name+"\t") {
			continue
		}
		switch line {
		case name + "\t" + target + " (push)":
			pushTargets++
		case name + "\t" + target + " (fetch)":
			fetchTargets++
		default:
			return endpoint{}, fmt.Errorf("адрес origin изменился при настройке отправки")
		}
	}
	if pushTargets != 1 || fetchTargets != 1 {
		return endpoint{}, fmt.Errorf("не удалось закрепить единственный адрес origin")
	}
	return conn, nil
}

func (e endpoint) run(root string, args ...string) (string, error) {
	timeout, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	return gitrun.RunRawEnv(root, args, e.env, timeout)
}

// restoreHistory only fetches from the same endpoint used for publication.
func (e endpoint) restoreHistory(root, ref string) error {
	shallow, err := git(root, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return err
	}
	if shallow != "true" {
		return nil
	}
	_, fetchErr := e.run(root, "fetch", "--unshallow", "--no-tags", "--no-write-fetch-head", "--", e.name, ref)
	shallow, err = git(root, "rev-parse", "--is-shallow-repository")
	if fetchErr != nil || err != nil || shallow != "false" {
		return fmt.Errorf("не удалось восстановить историю из origin; проверьте доступ и выполните git fetch --unshallow origin")
	}
	return nil
}

func (e endpoint) push(root string, r Record) error {
	ref := r.Ref
	timeout, err := gitrun.Timeout()
	if err != nil {
		return err
	}
	env := append(append([]string(nil), e.env...), "DEVKIT_PUBLICATION_ID="+r.ID)
	_, err = gitrun.RunRawEnv(root, []string{"push", "--no-follow-tags", "--no-mirror",
		"--recurse-submodules=no", "--force-with-lease=" + ref + ":" + r.BaseSHA,
		"--", e.name, r.PublishedSHA + ":" + ref}, env, timeout)
	return err
}
