package reviewaudit

import (
	"go/ast"
	"go/types"
	"strings"
)

// All registrations must use the checked fresh buffered channel. Additional
// producers on a pending reply could block process termination before close.
func (s *nameStateSource) registeredReplyDrain(fn queryFunc, loop *ast.RangeStmt, send *ast.SendStmt, proof *Evidence) bool {
	if proof == nil || proof.WriteEvidence == nil || proof.WriteEvidence.Channel == nil || proof.ObjectComparison == nil || proof.ObjectComparison.Proof != nil {
		return false
	}
	declared, _, ok := strings.Cut(proof.Object, "#")
	if !ok {
		return false
	}
	reader, err := s.declaration(declared)
	w := proof.WriteEvidence
	if err != nil || w.Channel.EOF.Declaration != nameRef(fn, s.fset.Position(fn.node.Pos()).Line) ||
		w.Channel.EOFSendAt != nameRef(fn, s.fset.Position(send.Pos()).Line) ||
		checkNameChannelWrite(*proof, declared, identifierWords(reader.node.Name.Name), s.source) != nil {
		return false
	}
	register, err := s.declaration(w.Channel.Register)
	if err != nil {
		return false
	}
	writer, err := s.declaration(w.Calls[0].Declaration)
	if err != nil {
		return false
	}
	assignment, _ := channelNodeAt[*ast.AssignStmt](s.queryGoSource, register, w.Channel.RegisterAt)
	delivery, _ := channelNodeAt[*ast.SendStmt](s.queryGoSource, writer, w.WriteAt)
	if assignment == nil || delivery == nil {
		return false
	}
	registry := s.selection(loop.X)
	channel := s.selection(send.Chan)
	if registry == nil || channel == nil {
		return false
	}
	for _, tree := range s.files {
		valid := true
		ast.PreorderStack(tree, nil, func(n ast.Node, parents []ast.Node) bool {
			if !valid {
				return false
			}

			if pair, ok := n.(*ast.KeyValueExpr); ok {
				switch s.object(pair.Key) {
				case registry.Obj():
					items, ok := pair.Value.(*ast.CompositeLit)
					valid = ok && len(items.Elts) == 0
				case channel.Obj():
					valid = nameStateContains(assignment, pair)
				}
			}
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || len(parents) == 0 {
				return valid
			}
			chosen := s.selection(sel)
			if chosen == nil {
				return valid
			}
			parent := parents[len(parents)-1]
			switch chosen.Obj() {
			case channel.Obj():
				op, ok := parent.(*ast.SendStmt)
				valid = ok && op.Chan == sel && (op == delivery || op == send)
			case registry.Obj():
				switch use := parent.(type) {
				case *ast.IndexExpr:
					if len(parents) < 2 {
						valid = false
						break
					}
					stmt, ok := parents[len(parents)-2].(*ast.AssignStmt)
					if !ok {
						valid = false
						break
					}
					isRead := len(stmt.Rhs) == 1 && stmt.Rhs[0] == use && len(stmt.Lhs) == 2
					valid = stmt == assignment || isRead
				case *ast.RangeStmt:
					valid = use == loop
				case *ast.CallExpr:
					valid = len(use.Args) > 0 && use.Args[0] == sel && (s.object(use.Fun) == types.Universe.Lookup("delete") || s.object(use.Fun) == types.Universe.Lookup("clear"))
				default:
					valid = false
				}
			}
			return valid
		})
		if !valid {
			return false
		}
	}
	return true
}
