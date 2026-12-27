// Package vmbridge provides a reusable migration kit for lowering bytecode or
// register-VM DSLs (derived from gotreesitter or handwritten parsers) into
// pure, bounded-fuel, zero-allocation Kuda (`.kd`) programs verified against a
// deterministic reference Go interpreter across GoPkg (Plan 9 .s + purego),
// native C23 (ftlc -O3), and freestanding WASM32.
package vmbridge

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
)

// ErrGasExhausted is returned by Eval when a VM execution exceeds Program.GasBudget.
var ErrGasExhausted = errors.New("vmbridge: gas budget exhausted")

// OpKind identifies a typed 64-bit register VM instruction.
type OpKind uint8

const (
	OpConst OpKind = iota
	OpLoad
	OpStore
	OpAdd
	OpSub
	OpMul
	OpDiv
	OpMod
	OpAnd
	OpOr
	OpXor
	OpShl
	OpShr
	OpCmpEq
	OpCmpNe
	OpCmpLt
	OpCmpLe
	OpCmpGt
	OpCmpGe
	OpBufGet
	OpBufSet
	OpJmp
	OpBrIf
	OpCall
	OpRet
)

// Instr is a single register-VM instruction operating on i64 registers.
type Instr struct {
	Op     OpKind
	Dst    int
	A      int
	B      int
	Imm    int64
	Target int
	Else   int
	Callee string
	Args   []int
}

// Block is a labeled basic block inside a VM function.
type Block struct {
	ID  int
	Ops []Instr
}

// Func defines one callable VM function using Params input registers
// (slots 0..Params-1) and NumRegs total registers (0..NumRegs-1).
type Func struct {
	Name    string
	Params  int
	NumRegs int
	UsesBuf bool
	Entry   int
	Blocks  []*Block
}

// Program is a complete register-VM module ready for Eval and Kuda lowering.
// Uses holds explicit Plan 9 capability paths (e.g. "/fs:ro"); empty means pure.
// Note: Eval shares GasBudget across the call tree and returns ErrGasExhausted on
// overflow, whereas lowered multi-block Kuda functions stop cleanly at fuel == GasBudget
// and return 0 (direct and mutual recursion are rejected by Validate).
type Program struct {
	Name      string
	GasBudget int
	Uses      []string // Explicit Plan 9 capability rows (empty = pure).
	Funcs     []*Func
}

func (p *Program) gasLimit() int {
	if p == nil || p.GasBudget <= 0 {
		return 10000
	}
	return p.GasBudget
}

// Validate checks structural, identifier, capability, and acyclicity invariants
// on prog before Eval or LowerToKuda.
func (p *Program) Validate() error {
	if p == nil {
		return errors.New("vmbridge: nil program")
	}
	if len(p.Funcs) == 0 {
		return errors.New("vmbridge: program has no functions")
	}
	pkgSan := sanitizeIdent(p.Name, "vmprog")
	if isReservedIdent(pkgSan) {
		return fmt.Errorf("vmbridge: program name %q sanitizes to reserved identifier %q", p.Name, pkgSan)
	}
	seenUses := make(map[string]bool, len(p.Uses))
	for _, u := range p.Uses {
		if !validUsesRow(u) {
			return fmt.Errorf("vmbridge: invalid uses capability row %q", u)
		}
		if seenUses[u] {
			return fmt.Errorf("vmbridge: duplicate uses capability row %q", u)
		}
		seenUses[u] = true
	}
	fnMap := make(map[string]*Func, len(p.Funcs))
	seenSan := make(map[string]string, len(p.Funcs))
	for _, fn := range p.Funcs {
		if fn == nil || fn.Name == "" {
			return errors.New("vmbridge: unnamed or nil function")
		}
		if _, dup := fnMap[fn.Name]; dup {
			return fmt.Errorf("vmbridge: duplicate function %q", fn.Name)
		}
		san := sanitizeIdent(fn.Name, "")
		if san == "" {
			return fmt.Errorf("vmbridge: function name %q has no valid identifier characters", fn.Name)
		}
		if isReservedIdent(san) {
			return fmt.Errorf("vmbridge: function name %q sanitizes to reserved identifier %q", fn.Name, san)
		}
		if prev, dup := seenSan[san]; dup {
			return fmt.Errorf("vmbridge: function names %q and %q collide after sanitization as %q", prev, fn.Name, san)
		}
		seenSan[san] = fn.Name
		if fn.Params < 0 || fn.NumRegs < fn.Params {
			return fmt.Errorf("vmbridge: %s invalid register counts (params=%d num_regs=%d)", fn.Name, fn.Params, fn.NumRegs)
		}
		if len(fn.Blocks) == 0 {
			return fmt.Errorf("vmbridge: %s has no blocks", fn.Name)
		}
		fnMap[fn.Name] = fn
	}
	for _, fn := range p.Funcs {
		blkIDs := make(map[int]bool, len(fn.Blocks))
		for _, b := range fn.Blocks {
			if b == nil {
				return fmt.Errorf("vmbridge: %s has nil block", fn.Name)
			}
			if b.ID < 0 {
				return fmt.Errorf("vmbridge: %s negative block id %d", fn.Name, b.ID)
			}
			if blkIDs[b.ID] {
				return fmt.Errorf("vmbridge: %s duplicate block id %d", fn.Name, b.ID)
			}
			blkIDs[b.ID] = true
		}
		if !blkIDs[fn.Entry] {
			return fmt.Errorf("vmbridge: %s missing entry block %d", fn.Name, fn.Entry)
		}
		checkReg := func(r int) error {
			if r < 0 || r >= fn.NumRegs {
				return fmt.Errorf("vmbridge: %s register %d out of range [0, %d)", fn.Name, r, fn.NumRegs)
			}
			return nil
		}
		for _, b := range fn.Blocks {
			for _, ins := range b.Ops {
				switch ins.Op {
				case OpConst:
					if err := checkReg(ins.Dst); err != nil {
						return err
					}
				case OpLoad, OpStore, OpBufGet:
					if err := checkReg(ins.Dst); err != nil {
						return err
					}
					if err := checkReg(ins.A); err != nil {
						return err
					}
				case OpBufSet:
					if err := checkReg(ins.A); err != nil {
						return err
					}
					if err := checkReg(ins.B); err != nil {
						return err
					}
				case OpAdd, OpSub, OpMul, OpDiv, OpMod,
					OpAnd, OpOr, OpXor, OpShl, OpShr,
					OpCmpEq, OpCmpNe, OpCmpLt, OpCmpLe, OpCmpGt, OpCmpGe:
					if err := checkReg(ins.Dst); err != nil {
						return err
					}
					if err := checkReg(ins.A); err != nil {
						return err
					}
					if err := checkReg(ins.B); err != nil {
						return err
					}
				case OpJmp:
					if !blkIDs[ins.Target] {
						return fmt.Errorf("vmbridge: %s jmp target block %d missing", fn.Name, ins.Target)
					}
				case OpBrIf:
					if err := checkReg(ins.A); err != nil {
						return err
					}
					if !blkIDs[ins.Target] || !blkIDs[ins.Else] {
						return fmt.Errorf("vmbridge: %s br_if target/else block missing", fn.Name)
					}
				case OpCall:
					if err := checkReg(ins.Dst); err != nil {
						return err
					}
					callee, ok := fnMap[ins.Callee]
					if !ok {
						return fmt.Errorf("vmbridge: %s calls unknown function %q", fn.Name, ins.Callee)
					}
					if len(ins.Args) != callee.Params {
						return fmt.Errorf("vmbridge: %s call %s arity %d != %d", fn.Name, ins.Callee, len(ins.Args), callee.Params)
					}
					if callee.UsesBuf && !fn.UsesBuf {
						return fmt.Errorf("vmbridge: %s calls buffer-using %s without UsesBuf", fn.Name, ins.Callee)
					}
					for _, ar := range ins.Args {
						if err := checkReg(ar); err != nil {
							return err
						}
					}
				case OpRet:
					if err := checkReg(ins.A); err != nil {
						return err
					}
				default:
					return fmt.Errorf("vmbridge: %s unknown opcode %d", fn.Name, ins.Op)
				}
			}
		}
	}
	// Reject direct and mutual recursion so call-graph fuel remains statically bounded
	// and matches non-recursive lowered Kuda semantics without stack overflow.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(p.Funcs))
	var dfs func(name string) error
	dfs = func(name string) error {
		color[name] = visiting
		fn := fnMap[name]
		for _, b := range fn.Blocks {
			for _, ins := range b.Ops {
				if ins.Op != OpCall {
					continue
				}
				if color[ins.Callee] == visiting {
					return fmt.Errorf("vmbridge: recursive call cycle involving %s -> %s is unsupported", name, ins.Callee)
				}
				if color[ins.Callee] == unvisited {
					if err := dfs(ins.Callee); err != nil {
						return err
					}
				}
			}
		}
		color[name] = visited
		return nil
	}
	for _, fn := range p.Funcs {
		if color[fn.Name] == unvisited {
			if err := dfs(fn.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func validUsesRow(u string) bool {
	if len(u) < 2 || u[0] != '/' {
		return false
	}
	pathPart := u
	if idx := strings.LastIndexByte(u, ':'); idx >= 0 {
		mode := u[idx+1:]
		switch mode {
		case "ro", "wo", "rw", "ctl", "stat", "none":
		default:
			return false
		}
		pathPart = u[:idx]
	}
	if len(pathPart) < 2 || pathPart[0] != '/' || strings.HasSuffix(pathPart, "/") {
		return false
	}
	segs := strings.Split(pathPart[1:], "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.'
			if !ok {
				return false
			}
		}
	}
	return true
}

func isReservedIdent(s string) bool {
	switch s {
	case "func", "fn", "let", "var", "mut", "pub", "if", "else", "guard", "while", "for", "in",
		"return", "break", "continue", "match", "struct", "enum", "type",
		"const", "pkg", "import", "use", "uses", "as", "true", "false", "self", "mod",
		"extern", "impl", "trait", "unsafe", "async", "await", "loop",
		"buf", "pc", "fuel", "main",
		"vm_safe_div", "vm_safe_mod", "vm_buf_get", "vm_buf_set":
		return true
	}
	if (strings.HasPrefix(s, "r") || strings.HasPrefix(s, "p")) && len(s) > 1 {
		allDigits := true
		for i := 1; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return true
		}
	}
	return false
}

func sanitizeIdent(s, fallback string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsLetter(r) || r == '_' || (i > 0 && unicode.IsDigit(r)) {
			b.WriteRune(unicode.ToLower(r))
		} else if i > 0 {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return fallback
	}
	return out
}

// Eval executes fnName in prog using the deterministic reference Go interpreter,
// strictly bounded by prog.GasBudget. Division/modulo by zero and MinInt64/-1
// return 0, shift counts are masked by 63, and OOB buffer reads return 0 so Go,
// GoPkg, C23, and WASM32 match bit-for-bit with zero traps or UB.
func Eval(prog *Program, fnName string, args []int64, buf []int64) (int64, int, error) {
	if err := prog.Validate(); err != nil {
		return 0, 0, err
	}
	fnMap := make(map[string]*Func, len(prog.Funcs))
	for _, fn := range prog.Funcs {
		fnMap[fn.Name] = fn
	}
	fn, ok := fnMap[fnName]
	if !ok {
		return 0, 0, fmt.Errorf("vmbridge: unknown function %q", fnName)
	}
	if len(args) != fn.Params {
		return 0, 0, fmt.Errorf("vmbridge: %s expects %d args, got %d", fnName, fn.Params, len(args))
	}
	gas := prog.gasLimit()
	steps := 0
	val, err := evalFunc(fnMap, fn, args, buf, &steps, gas)
	return val, steps, err
}

func evalFunc(fnMap map[string]*Func, fn *Func, args []int64, buf []int64, steps *int, gas int) (int64, error) {
	var stackRegs [64]int64
	regs := stackRegs[:0]
	if fn.NumRegs <= len(stackRegs) {
		regs = stackRegs[:fn.NumRegs]
	} else {
		regs = make([]int64, fn.NumRegs)
	}
	copy(regs, args)

	blkByID := make(map[int]*Block, len(fn.Blocks))
	for _, b := range fn.Blocks {
		blkByID[b.ID] = b
	}
	pc := fn.Entry
	for pc >= 0 {
		if *steps >= gas {
			return 0, ErrGasExhausted
		}
		*steps++
		b := blkByID[pc]
		if b == nil {
			return 0, fmt.Errorf("vmbridge: %s invalid block %d", fn.Name, pc)
		}
		nextPC := -1
		for _, ins := range b.Ops {
			switch ins.Op {
			case OpConst:
				regs[ins.Dst] = ins.Imm
			case OpLoad, OpStore:
				regs[ins.Dst] = regs[ins.A]
			case OpAdd:
				regs[ins.Dst] = regs[ins.A] + regs[ins.B]
			case OpSub:
				regs[ins.Dst] = regs[ins.A] - regs[ins.B]
			case OpMul:
				regs[ins.Dst] = regs[ins.A] * regs[ins.B]
			case OpDiv:
				regs[ins.Dst] = vmSafeDiv(regs[ins.A], regs[ins.B])
			case OpMod:
				regs[ins.Dst] = vmSafeMod(regs[ins.A], regs[ins.B])
			case OpAnd:
				regs[ins.Dst] = regs[ins.A] & regs[ins.B]
			case OpOr:
				regs[ins.Dst] = regs[ins.A] | regs[ins.B]
			case OpXor:
				regs[ins.Dst] = regs[ins.A] ^ regs[ins.B]
			case OpShl:
				regs[ins.Dst] = regs[ins.A] << uint(regs[ins.B]&63)
			case OpShr:
				regs[ins.Dst] = int64(uint64(regs[ins.A]) >> uint(regs[ins.B]&63))
			case OpCmpEq:
				regs[ins.Dst] = boolI64(regs[ins.A] == regs[ins.B])
			case OpCmpNe:
				regs[ins.Dst] = boolI64(regs[ins.A] != regs[ins.B])
			case OpCmpLt:
				regs[ins.Dst] = boolI64(regs[ins.A] < regs[ins.B])
			case OpCmpLe:
				regs[ins.Dst] = boolI64(regs[ins.A] <= regs[ins.B])
			case OpCmpGt:
				regs[ins.Dst] = boolI64(regs[ins.A] > regs[ins.B])
			case OpCmpGe:
				regs[ins.Dst] = boolI64(regs[ins.A] >= regs[ins.B])
			case OpBufGet:
				idx := regs[ins.A]
				if idx >= 0 && idx < int64(len(buf)) {
					regs[ins.Dst] = buf[idx]
				} else {
					regs[ins.Dst] = 0
				}
			case OpBufSet:
				idx := regs[ins.A]
				if idx >= 0 && idx < int64(len(buf)) {
					buf[idx] = regs[ins.B]
				}
			case OpJmp:
				nextPC = ins.Target
			case OpBrIf:
				if regs[ins.A] != 0 {
					nextPC = ins.Target
				} else {
					nextPC = ins.Else
				}
			case OpCall:
				callee := fnMap[ins.Callee]
				var stackArgs [16]int64
				cargs := stackArgs[:0]
				if len(ins.Args) <= len(stackArgs) {
					cargs = stackArgs[:len(ins.Args)]
				} else {
					cargs = make([]int64, len(ins.Args))
				}
				for i, ar := range ins.Args {
					cargs[i] = regs[ar]
				}
				ret, err := evalFunc(fnMap, callee, cargs, buf, steps, gas)
				if err != nil {
					return 0, err
				}
				regs[ins.Dst] = ret
			case OpRet:
				return regs[ins.A], nil
			}
			if nextPC >= 0 {
				break
			}
		}
		pc = nextPC
	}
	return 0, nil
}

func vmSafeDiv(a, b int64) int64 {
	if b == 0 || (a == math.MinInt64 && b == -1) {
		return 0
	}
	return a / b
}

func vmSafeMod(a, b int64) int64 {
	if b == 0 || (a == math.MinInt64 && b == -1) {
		return 0
	}
	return a % b
}

func boolI64(v bool) int64 {
	if v {
		return 1
	}
	return 0
}
