package publication

import "fmt"

// PushReleaseTag advances a deployment tag at the destination that accepted p.
func PushReleaseTag(root string, p Record, name string) error {
	known, err := Read(root, p.ID)
	if err != nil {
		return err
	}
	if known == nil || known.State != "confirmed" || !known.Snapshot.same(p.Snapshot) {
		return fmt.Errorf("тег %s требует подтверждённой публикации", name)
	}
	project, err := projectKey(root)
	if err != nil || project != p.ProjectKey {
		return fmt.Errorf("публикация %s относится к другому проекту", p.ID)
	}
	return pushTag(root, p.PublishedSHA, name, p.RemoteKey, p.Ref)
}

// PushTagAt synchronizes the exact tag object selected by a legacy path.
func PushTagAt(root, name, sha string) error {
	return pushTag(root, sha, name, "", "")
}

func pushTag(root, sha, name, remoteKey, branch string) error {
	ref := "refs/tags/" + name
	if !validSHA(sha) {
		return fmt.Errorf("для тега %s нужна точная ревизия", name)
	}
	if _, err := git(root, "check-ref-format", ref); err != nil {
		return fmt.Errorf("некорректная ссылка тега")
	}
	target, err := destination(root)
	if err != nil {
		return err
	}
	conn, err := makeEndpoint(root, target)
	if err != nil {
		return err
	}
	if remoteKey != "" && conn.key != remoteKey {
		return fmt.Errorf("адрес отправки origin изменился после публикации, тег %s не отправлен", name)
	}
	if branch != "" {
		tip, err := conn.tip(root, branch)
		if err != nil {
			return err
		}
		if err := conn.fetchMissing(root, branch, tip); err != nil {
			return err
		}
		if _, err := git(root, "merge-base", "--is-ancestor", sha, tip); err != nil {
			return fmt.Errorf("опубликованная версия %s отсутствует в %s, тег %s не отправлен", sha, branch, name)
		}
	}
	base, err := conn.readRef(root, ref)
	if err != nil || base == sha {
		return err
	}
	if base != "" {
		if err := conn.fetchMissing(root, ref, base); err != nil {
			return err
		}
		if _, err := git(root, "merge-base", "--is-ancestor", base+"^{commit}", sha+"^{commit}"); err != nil {
			return fmt.Errorf("тег %s в origin не является предком %s; сверить выпуски", name, sha)
		}
	}
	if current, err := destination(root); err != nil || current != target {
		return fmt.Errorf("адрес отправки origin изменился, тег %s не отправлен", name)
	}
	_, err = conn.run(root, "push", "--no-follow-tags", "--no-mirror", "--recurse-submodules=no",
		"--force-with-lease="+ref+":"+base, "--", conn.name, sha+":"+ref)
	if err != nil {
		observed, readErr := conn.readRef(root, ref)
		if readErr != nil || observed != sha {
			return fmt.Errorf("тег %s не принят в origin, повторить сверку выпуска", name)
		}
	}
	return nil
}
