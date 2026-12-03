package reviewaudit

import (
	"fmt"
	"go/ast"
	"testing"
)

func TestNameStateCompletionChannel(t *testing.T) {
	const fixture = `package sample
import("sync"; "os/exec")
type host struct { group sync.WaitGroup; never chan struct{} }
type process struct { cmd *exec.Cmd; done, other chan struct{}; once sync.Once }
func (h *host) start(binary string) (*process,error) {
 cmd:=exec.Command(binary)
 if err:=cmd.Start();err!=nil{return nil,err}
 p:=&process{cmd:cmd,done:make(chan struct{}),other:make(chan struct{})}
 h.group.Go(p.await)
 return p,nil
}
func(p *process) finishWithoutWait() { p.finish("") }
func(p *process) await() {
 err:=p.cmd.Wait()
 reason:=""
 if err!=nil {reason=err.Error()}
 p.finish(reason)
}
func(p *process) finish(reason string) {
 p.once.Do(func(){close(p.done)})
}
func (h *host) monitor() {
 p,err:=h.start("worker")
 if err!=nil{return}
 h.group.Go(func(){
  <-p.done
 })
}
`
	runStateWrite(t, fixture, map[string][2]string{
		"failed child skips cleanup":          {"if err!=nil {reason=err.Error()}", "if err!=nil {return}"},
		"failed child changes notification":   {"if err!=nil {reason=err.Error()}", "if err!=nil {p.done=p.other}"},
		"command replaced before launch":      {"h.group.Go(p.await)", "p.cmd=nil; h.group.Go(p.await)"},
		"command field aliased before launch": {"h.group.Go(p.await)", "q:=p; q.cmd=nil; h.group.Go(p.await)"},
		"blocking send before close":          {"p.once.Do(func(){close(p.done)})", "pending := map[int]chan struct{}{0:nil}; p.once.Do(func(){for _, ch := range pending {ch <- struct{}{}}; close(p.done)})"},
		"separate worker method":              {"h.group.Go(p.await)", "h.group.Go(p.finishWithoutWait)"},
		"same process":                        {},
		"unrelated nil channel":               {"<-p.done", "<-h.never"},
		"uninitialised channel":               {"done:make(chan struct{})", "done:nil"},
		"unstarted process":                   {"if err:=cmd.Start();err!=nil{return nil,err}", "_ = cmd"},
		"different process":                   {"cmd:cmd", "cmd:nil"},
		"unobserved worker":                   {"h.group.Go(p.await)", "_ = p.await"},
		"different close":                     {"close(p.done)", "close(p.other)"},
		"indefinitely blocked":                {"p.once.Do(func(){close(p.done)})", "p.once.Do(func(){select {}; close(p.done)})"},
		"changed channel":                     {"if err!=nil{return}", "if err!=nil{return};p.done=nil"},
	}, func(g *queryGoSource, at func(string) string) error {
		fn, err := g.declaration(at("func (h *host) monitor"))
		if err != nil {
			return err
		}
		src, err := g.nameStateSource(fn)
		if err != nil {
			return err
		}
		for n := range ast.Preorder(fn.node.Body) {
			if stmt, ok := n.(*ast.ExprStmt); ok && src.completionChannel(fn, stmt, nil) {
				return nil
			}
		}
		return fmt.Errorf("событие завершения процесса не подтверждено")
	})
}
