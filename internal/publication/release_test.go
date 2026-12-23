package publication

import "testing"

func TestRecoverReleaseDoesNotSendNewMain(t *testing.T) {
	root, origin, base := repo(t)
	tip := commit(t, root, "app.py", "version 1\n", "XR-005 code")
	project, err := projectKey(root)
	if err != nil {
		t.Fatal(err)
	}
	dir, unlock, err := lock(root)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	p := Record{Version: 1, ID: id, State: "attempting", Snapshot: Snapshot{
		ProjectKey: project, RemoteKey: key(origin), Ref: mainRef, BaseSHA: base,
		PublishedSHA: tip, Commits: []string{tip}, Kind: Mixed,
	}}
	if err := write(dir, id+".json", p); err != nil {
		t.Fatal(err)
	}
	if err := Recover(root, mainRef); err != nil || atOrigin(t, origin) != base {
		t.Fatalf("recovery sent publication: %v", err)
	}
	conn, err := makeEndpoint(root, origin)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.push(root, p); err != nil {
		t.Fatal(err)
	}
	observed := commit(t, root, "docs/TASKS.md", "New board\n", "Board advanced")
	testGit(t, root, "push", "--", "origin", observed+":"+mainRef)
	local := commit(t, root, "app.py", "unpublished version\n", "XR-006 code")
	for i := 0; i < 2; i++ {
		if err := Recover(root, mainRef); err != nil {
			t.Fatal(err)
		}
	}
	record, err := Read(root, id)
	if err != nil || record == nil || record.State != "confirmed" ||
		record.PublishedSHA != tip || record.ObservedSHA != observed ||
		atOrigin(t, origin) != observed || testGit(t, root, "rev-parse", "main") != local {
		t.Fatalf("recovery changed published scope: %+v, %v", record, err)
	}
}
