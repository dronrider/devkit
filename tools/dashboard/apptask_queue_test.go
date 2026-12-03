package main

import "testing"

func TestAppTaskQueueFeedPreparedReceipt(t *testing.T) {
	e := newTestEnv(t)
	const sid = "queued-receipt"
	const wire = `Ответ панели обработан taskctl: {"text":"","key":"k","results":[{"result":"готово"}]}`
	for _, entry := range []appTaskMessage{{ID: "receipt", Text: wire}, {ID: "ordinary", Text: "обычная реплика"}} {
		if err := e.s.appTaskQueueFeed(sid, entry); err != nil {
			t.Fatal(err)
		}
	}
	items := e.s.appFeedRead(sid)
	if len(items) != 1 || items[0].Text != "обычная реплика" || items[0].Wire != "обычная реплика" {
		t.Fatalf("лента очереди: %+v", items)
	}
}
