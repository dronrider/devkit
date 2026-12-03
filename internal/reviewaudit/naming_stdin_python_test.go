package reviewaudit

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNamePythonProcessReceipt(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("требуется python3")
	}
	const fixture = `
import json, os, sys

def emit(value):
    sys.stdout.write(json.dumps(value, ensure_ascii=False) + "\n")
    sys.stdout.flush()

def mode():
    try:
        return open(os.path.join(os.getcwd(), "mode.txt")).read().strip()
    except OSError:
        return ""

def save(turn, final, note):
    raw = json.dumps(final, ensure_ascii=False) if isinstance(final, dict) else final
    record = {"text": raw}
    history = []
    prefix = []
    turns = [row for row in history if row["id"] != turn]
    turns.append({"id": turn, "items": prefix + [record]})
    with open("log.json", "w") as file:
        json.dump(turns, file)
    if note:
        emit({"notice": turn})
    return raw

for text in sys.stdin:
    text = text.strip()
    if not text:
        continue
    message = json.loads(text)
    seq = message.get("id")
    method = message.get("method", "")
    params = message.get("params") or {}
    if method == "job/finish":
        preserve = bool(params.get("retain"))
        if not preserve:
            pass
        reply = {"retain": preserve}
        if "output" in params:
            final = params["output"]
            recorded = save(1, final, False)
            reply["output"] = json.loads(recorded) if isinstance(final, dict) else recorded
            if mode() == "bad" and isinstance(reply["output"], dict):
                reply["output"]["message"] = "wrong"
        if not params.get("quiet"):
            emit({"notice": "turn ended"})
        emit({"id": seq, "result": reply})
`
	for _, c := range []struct{ title, old, substitute string }{
		{title: "same stdin request and stdout receipt"},
		{title: "different input", old: "in sys.stdin:", substitute: "in sys.stderr:"},
		{title: "different dispatch", old: `method == "job/finish"`, substitute: `method == "job/other"`},
		{title: "different params field", old: `message.get("params")`, substitute: `message.get("other")`},
		{title: "different processed final", old: "save(1, final, False)", substitute: "save(1, {}, False)"},
		{title: "receipt bypasses recorded data", old: "json.loads(recorded)", substitute: "json.loads(text)"},
		{title: "different saved field", old: `{"text": raw}`, substitute: `{"text": ""}`},
		{title: "different history", old: `open("log.json", "w")`, substitute: `open("other.json", "w")`},
		{title: "different mode source", old: `os.getcwd(), "mode.txt"`, substitute: `os.getcwd(), "other.txt"`},
		{title: "different id in receipt", old: `{"id": seq, "result": reply}`, substitute: `{"id": 9, "result": reply}`},
		{title: "different output", old: "sys.stdout.write", substitute: "sys.stderr.write"},
	} {
		t.Run(c.title, func(t *testing.T) {
			source := fixture
			if c.old != "" {
				source = strings.Replace(source, c.old, c.substitute, 1)
			}
			actual, err := runNamePythonVerifier[bool](nameProcessPythonAST, namePythonProcessReceipt{
				Source: source, Method: "job/finish", MethodKey: "method", ParamsKey: "params",
				KeepKey: "retain", FinalKey: "output", TextKey: "message", HistoryPath: "log.json",
				ControlMode: "bad", ModePath: "mode.txt",
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := c.old == ""; actual != want {
				t.Fatalf("проверка Python вернула %t, ожидалось %t", actual, want)
			}
		})
	}
}
