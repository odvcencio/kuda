package ir

// BlockExits reports whether every path leaves this block. A break or
// continue ends the current iteration even though the function continues.
// The owning loop itself may still fall through.
func BlockExits(stmts []Stmt) bool {
	if len(stmts) == 0 {
		return false
	}
	switch last := stmts[len(stmts)-1].(type) {
	case *Return, *Fail, *Break, *Continue:
		return true
	case *ArenaBlock:
		return BlockExits(last.Body)
	case *RforkBlock:
		return BlockExits(last.Body)
	case *If:
		return BlockExits(last.Then) && BlockExits(last.Else)
	case *Switch:
		if !BlockExits(last.Default) {
			return false
		}
		for _, arm := range last.Cases {
			if !BlockExits(arm.Body) {
				return false
			}
		}
		return true
	}
	return false
}
