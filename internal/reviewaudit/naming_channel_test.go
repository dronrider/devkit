package reviewaudit

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNameChannelWrite(t *testing.T) {
	const fixture = "package sample\n" + `
import (
	"bufio"
	"encoding/json"
	"io"
	"sync"
	"time"
)

type reply struct { Body json.RawMessage }
type waiter struct { out chan *reply; tap func(json.RawMessage); other chan *reply }
type relay struct {
	mu sync.Mutex
	once sync.Once
	seq int64
	waiting map[int64]waiter
	other map[int64]waiter
	dst io.Writer
}

func (r *relay) readReply(input io.Reader) {
	reader := bufio.NewReader(input)
	for {
		line, err := reader.ReadString('\n')
		if line != "" {
			var env struct {
				Key json.RawMessage ` + "`json:\"id\"`" + `
				reply
			}
			if json.Unmarshal([]byte(line), &env) == nil {
				if env.Key != nil {
					var key int64
					if json.Unmarshal(env.Key, &key) == nil && key != 0 {
						r.deliver(key, &env.reply)
					}
				}
			}
		}
		if err != nil {
			r.fail(err)
			return
		}
	}
}
func (d *relay) deliver(k int64, response *reply) {
	d.mu.Lock()
	slot, present := d.waiting[k]
	delete(d.waiting, k)
	d.mu.Unlock()
	if !present {
		return
	}
	if slot.tap != nil && response != nil {
		slot.tap(response.Body)
	}
	slot.out <- response
}

func (r *relay) request(tap func(json.RawMessage)) *reply {
	r.mu.Lock()
	r.seq++
	id := r.seq
	out := make(chan *reply, 1)
	r.waiting[id] = waiter{out: out, tap: tap}
	body, err := json.Marshal(struct { Key int64 ` + "`json:\"id\"`" + ` }{id})
	if err != nil {
		delete(r.waiting, id)
		r.mu.Unlock()
		return nil
	}
	_, err = r.dst.Write(append(body, '\n'))
	r.mu.Unlock()
	if err != nil {
		r.deliver(id, nil)
		return nil
	}
	select {
	case got := <-out:
		return got
	}
}

func (p *relay) fail(err error) {
	p.once.Do(func() {
		p.mu.Lock()
		for _, waiting := range p.waiting {
			waiting.out <- nil
		}
		clear(p.waiting)
		p.mu.Unlock()
	})
}
`
	for _, tc := range []struct{ name, old, new, want string }{
		{name: "same request"},
		{"timeout constant", "return got", "return got\n\tcase <-time.After(time.Minute): return nil", ""},
		{"timeout closes channel", "return got", "return got\n\tcase <-time.After(func() time.Duration { close(out); return time.Hour }()): return nil", "case"},
		{"callback requires a nonnil reply", "slot.tap != nil && response != nil", "slot.tap != nil", "подмен"},
		{"reply is checked before its field", "slot.tap != nil && response != nil", "slot.tap != nil && response.Body != nil && response != nil", "подмен"},
		{"callback_condition_closes_channel", "slot.tap != nil && response != nil", "slot.tap != nil && func() bool { close(slot.out); return true }()", "подмен"},
		{"review_unpublished_outbound_id", "struct { Key int64 ", "struct { key int64 ", "id"},
		{"review_inbound_embedded_decoder_discards_id", "type waiter struct", "func (*reply) UnmarshalJSON([]byte) error { return nil }\ntype waiter struct", "id"},
		{"review_producer_double_lock", "if slot.tap != nil", "d.mu.Lock(); d.mu.Lock()\n\tif slot.tap != nil", "замок"},
		{"review_reject_successful_write", "r.mu.Unlock()\n\tif err != nil {\n\t\tr.deliver(id, nil)", "r.mu.Unlock()\n\tif err == nil {\n\t\tr.deliver(id, nil)", "отказ"},
		{"review_discard_received_reply", "return got", "_ = got; return nil", "приём"},
		{"review_EOF_without_unlock", "clear(p.waiting)\n\t\tp.mu.Unlock()", "clear(p.waiting)", "EOF"},
		{"review_decoder_in_separate_file", "", "", "id"},
		{"review_EOF_skipped_after_success", "clear(p.waiting)", "clear(p.waiting)\n\t\tp.mu.Lock()", "EOF"},

		{"different receiver", "r.deliver(key", "another := &relay{}; another.deliver(key", "экземпляр"},
		{"different wire ID", "json.Unmarshal(env.Key, &key)", "json.Unmarshal(env.Body, &key)", "id"},
		{"non-raw wire ID", "Key json.RawMessage", "Key []byte", "id"},
		{"unrelated outbound ID", "}{id})", "}{id + 1})", "id"},
		{"wrong map index", "d.waiting[k]", "d.waiting[k+1]", "ключ"},
		{"another map", "d.waiting[k]", "d.other[k]", "карт"},
		{"another channel field", "slot.out <- response", "slot.other <- response", "канал"},
		{"another receive channel", "case got := <-out:", "case got := <-make(chan *reply):", "канал"},
		{"substituted instance", "r.waiting[id] =", "other := &relay{}\n\tother.waiting[id] =", "экземпляр"},
		{"reassigned producer slot", "slot.out <- response", "slot.out = slot.other; slot.out <- response", "подмен"},
		{"reassigned consumer channel", "select {", "out = make(chan *reply); select {", "подмен"},
		{"reassigned reply", "slot.out <- response", "response = &reply{}; slot.out <- response", "подмен"},
		{"substituted receiver alias", "d.mu.Lock()", "alias := d; alias.waiting = nil; d.mu.Lock()", "подмен"},
		{"other guard lock", "r.mu.Lock()", "r.once.Do(func() {})", "ключ"},
		{"wrong receive branch", "case got := <-out:\n\t\treturn got", "case got := <-out:\n\t\treturn got\n\tdefault:\n\t\treturn nil", "case"},
		{"receive before registration mutation", "r.seq++", "alias := r.waiting; delete(alias, 0)\n\tr.seq++", "подмен"},
		{"opposite wire branch", "if env.Key != nil", "if env.Key == nil", "id"},
		{"missing ID guard", "if !present {", "if present {", "отсутств"},
		{"deleted wrong ID", "delete(d.waiting, k)", "delete(d.waiting, k+1)", "ключ"},
		{"send under another condition", "slot.out <- response", "if response == nil { slot.out <- response }", "отправ"},
		{"unreachable reply handler", "r.deliver(key, &env.reply)", "return; r.deliver(key, &env.reply)", "достижим"},
		{"EOF replaced channel", "waiting.out <- nil", "waiting.other <- nil", "EOF"},
		{"wrong EOF trigger", "if err != nil {\n\t\t\tr.fail(err)", "if err == nil {\n\t\t\tr.fail(err)", "EOF"},
		{"EOF on another instance", "r.fail(err)", "other := &relay{}; other.fail(err)", "EOF"},
		{"EOF sends another response", "waiting.out <- nil", "waiting.out <- &reply{}", "EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixture
			if tc.old != "" {
				code = strings.Replace(code, tc.old, tc.new, 1)
				if code == fixture {
					t.Fatal("mutation did not change fixture")
				}
			}
			replace := func(site string) string {
				if tc.old != "" && strings.Contains(tc.old, site) && !strings.Contains(tc.new, site) {
					return tc.new
				}
				return site
			}
			source, at := nameCurrentProofFixture(t, code)
			if tc.name == "review_decoder_in_separate_file" {
				const method = "package sample\nfunc (*reply) UnmarshalJSON([]byte) error { return nil }\n"
				write(t, filepath.Join(source.root, "decoder.go"), method)
				source.names["decoder.go"] = true
			}
			word := "Reply"
			writeAt := at(replace("slot.out <- response"))
			e := Evidence{
				Object: at("func (r *relay) readReply") + "#relay.readReply",
				Check:  "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"Reply"}, Actual: "out", ActualAt: writeAt},
				WriteEvidence: &WriteEvidence{
					Word: &word, Target: "slot.out", Value: "response", WriteAt: writeAt,
					Calls: []NameWriteCall{{At: at(replace("r.deliver(key")), Declaration: at("func (d *relay) deliver"),
						Bindings: []NameCallBinding{{Parameter: "k", Argument: "key"}, {Parameter: "response", Argument: "&env.reply"}}}},
					Channel: &NameChannelWrite{
						Register: at("func (r *relay) request"), RegisterAt: at(replace("r.waiting[id] =")[strings.LastIndex(replace("r.waiting[id] ="), "\n")+1:]),
						ReceiveAt: at(replace("case got := <-out:")),
						EOF: NameWriteCall{At: at(replace("r.fail(err)")), Declaration: at("func (p *relay) fail"),
							Bindings: []NameCallBinding{{Parameter: "err", Argument: "err"}}},
						EOFSendAt: at(replace("waiting.out <- nil")),
					},
				},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func (r *relay) readReply"), identifierWords("readReply"), source), tc.want)
		})
	}
}
