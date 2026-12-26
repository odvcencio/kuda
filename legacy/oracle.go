package legacy

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/std/decimal"
)

const (
	// DefaultVerifyCases is the default number of golden + property cases run by VerifyPort.
	DefaultVerifyCases = 1200
)

// VerifyOptions configures the differential equivalence oracle & property shrinker.
type VerifyOptions struct {
	NumCases     int     // Total cases (golden + property); defaults to 1200 (>= 1000)
	Seed         uint64  // Deterministic PRNG seed; defaults to 0x4b554441504f5254 ("KUDAPORT")
	Tolerance    float64 // Floating-point tolerance for Fortran verification; defaults to 1e-12
	FTLCPath     string  // Optional explicit path to ftlc binary
	WireEncoding decimal.RecordEncoding
	// C23SourceOverride allows tests to inject a deliberate semantic fault into the
	// compiled C23 code to verify that the differential oracle catches drift and shrinks it.
	C23SourceOverride string
}

func (o VerifyOptions) effectiveCases() int {
	if o.NumCases <= 0 {
		return DefaultVerifyCases
	}
	return o.NumCases
}

func (o VerifyOptions) effectiveSeed() uint64 {
	if o.Seed == 0 {
		return 0x4b554441504f5254
	}
	return o.Seed
}

func (o VerifyOptions) effectiveTol() float64 {
	if o.Tolerance <= 0 {
		return 1e-12
	}
	return o.Tolerance
}

// FindFTLC locates the ftlc compiler binary (explicit path, FTLC env, PATH, or ~/.local/bin/ftlc).
func FindFTLC(explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit, nil
		}
		return "", fmt.Errorf("ftlc not found at %s", explicit)
	}
	if env := os.Getenv("FTLC"); env != "" {
		if env == "none" {
			return "", errors.New("ftlc disabled via FTLC=none")
		}
		if _, err := os.Stat(env); err == nil {
			return env, nil
		}
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	return "", errors.New("ftlc binary not found in FTLC, PATH, or ~/.local/bin/ftlc")
}

// VerifyPort runs the Differential Golden Oracle & Property-Shrinking Verifier
// comparing the compiled C23/`ftlc -O3` lowering against the pure-Go reference
// interpreter across 1,000+ edge and generated property cases, and attaches the
// result onto res.Receipt.Verification.
func VerifyPort(res *PortResult, opts VerifyOptions) (*VerifySummary, error) {
	if res == nil {
		return nil, errors.New("legacy: nil PortResult")
	}
	var sum *VerifySummary
	var err error
	switch res.Language {
	case LanguageCOBOL:
		sum, err = verifyCOBOLPort(res, opts)
	case LanguageFortran:
		sum, err = verifyFortranPort(res, opts)
	default:
		return nil, fmt.Errorf("legacy: unsupported language %q", res.Language)
	}
	if err != nil {
		return nil, err
	}
	if res.Receipt != nil {
		res.Receipt.Verification = sum
	}
	return sum, nil
}

// ── Deterministic SplitMix64 PRNG ─────────────────────────────────────────────

type splitMix64 struct {
	state uint64
}

func (r *splitMix64) nextU64() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *splitMix64) nextFloat(lo, hi float64) float64 {
	u := float64(r.nextU64()>>11) / float64(uint64(1)<<53)
	return lo + u*(hi-lo)
}

// ── ftlc --facts audit helper ─────────────────────────────────────────────────

type oracleFactsDoc struct {
	Functions []struct {
		Name      string          `json:"name"`
		Allocates json.RawMessage `json:"allocates"`
		MayThrow  json.RawMessage `json:"may_throw"`
		Syscall   json.RawMessage `json:"syscall"`
		Loops     []struct {
			Vectorized bool   `json:"vectorized"`
			How        string `json:"how"`
		} `json:"loops"`
	} `json:"functions"`
}

func auditFTLCFacts(factsPath string, fnNames ...string) (zeroAlloc bool, vectorizedLoops int, err error) {
	raw, err := os.ReadFile(factsPath)
	if err != nil {
		return false, 0, err
	}
	var doc oracleFactsDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false, 0, err
	}
	want := map[string]bool{}
	for _, n := range fnNames {
		want[n] = true
	}
	found := 0
	zeroAlloc = true
	for _, fn := range doc.Functions {
		if !want[fn.Name] {
			continue
		}
		found++
		if strings.TrimSpace(string(fn.Allocates)) != "null" {
			zeroAlloc = false
		}
		for _, l := range fn.Loops {
			if l.Vectorized {
				vectorizedLoops++
			}
		}
	}
	if found == 0 {
		return false, 0, fmt.Errorf("audited functions %v not found in ftlc --facts", fnNames)
	}
	return zeroAlloc, vectorizedLoops, nil
}

// ══════════════════════════════════════════════════════════════════════════════
// COBOL Reference Interpreter, Differential Oracle & Property Shrinker
// ══════════════════════════════════════════════════════════════════════════════

// COBOLEvalResult captures the exact output state & raw wire bytes of a COBOL execution.
type COBOLEvalResult struct {
	Fields    map[string]decimal.Dec128
	Tables    map[string][]decimal.Dec128
	SizeError bool
	WireBytes map[string][]byte
}

// cobolSlot flattens scalar fields and 1-based OCCURS table elements into a uniform list.
type cobolSlot struct {
	Key    string     // e.g. "TX-AMT" or "ACCT-BAL(1)"
	Field  COBOLField // field metadata
	OccIdx int        // 0-based element index (0 for scalars)
	CExpr  string     // e.g. "st.tx_amt" or "st.acct_bal[0]"
}

func cobolStateSlots(unit *COBOLUnit) []cobolSlot {
	var slots []cobolSlot
	for _, f := range unit.Fields {
		if f.Redefines != "" || !f.IsNumeric {
			continue
		}
		if f.Occurs > 1 {
			for k := 0; k < f.Occurs; k++ {
				slots = append(slots, cobolSlot{
					Key:    fmt.Sprintf("%s(%d)", f.Name, k+1),
					Field:  f,
					OccIdx: k,
					CExpr:  fmt.Sprintf("st.%s[%d]", f.KudaName, k),
				})
			}
		} else {
			slots = append(slots, cobolSlot{
				Key:    f.Name,
				Field:  f,
				OccIdx: 0,
				CExpr:  "st." + f.KudaName,
			})
		}
	}
	return slots
}

func cobolCheckIndex(d decimal.Dec128, cap int) (int, bool) {
	scaled, err := decimal.Rescale(d, 0, decimal.RoundTrunc)
	if err != nil {
		return 0, false
	}
	v, ok := scaled.Unscaled().ToInt64()
	if !ok || v < 1 || v > int64(cap) {
		return 0, false
	}
	return int(v - 1), true
}

// EvalCOBOL executes a parsed COBOLUnit using exact std/decimal arithmetic and wire codecs.
// OCCURS N table elements are addressed in `inputs` and returned `Fields` as `"NAME(1)".."NAME(N)"`
// (and also mirrored in `Tables["NAME"]`).
func EvalCOBOL(unit *COBOLUnit, inputs map[string]decimal.Dec128, enc decimal.RecordEncoding) (*COBOLEvalResult, error) {
	vals := make(map[string]decimal.Dec128, len(unit.Fields))
	tables := make(map[string][]decimal.Dec128)
	for _, f := range unit.Fields {
		if f.Redefines != "" || !f.IsNumeric {
			continue
		}
		defV, _ := decimal.Zero(f.Scale)
		if f.InitValue != "" {
			if parsed, err := decimal.Parse(strings.Trim(f.InitValue, `"'`)); err == nil {
				if sv, se, _ := decimal.StorePic(parsed, f.PicSpec(), decimal.RoundTrunc); !se {
					defV = sv
				}
			}
		}
		if f.Occurs > 1 {
			tbl := make([]decimal.Dec128, f.Occurs)
			for k := 0; k < f.Occurs; k++ {
				key := fmt.Sprintf("%s(%d)", f.Name, k+1)
				v := defV
				if inp, ok := inputs[key]; ok {
					if sv, se, _ := decimal.StorePic(inp, f.PicSpec(), decimal.RoundTrunc); !se {
						v = sv
					} else {
						v = inp
					}
				}
				tbl[k] = v
				vals[key] = v
			}
			tables[f.Name] = tbl
		} else {
			v := defV
			if inp, ok := inputs[f.Name]; ok {
				if sv, se, _ := decimal.StorePic(inp, f.PicSpec(), decimal.RoundTrunc); !se {
					v = sv
				} else {
					v = inp
				}
			}
			vals[f.Name] = v
		}
	}

	paraByName := make(map[string]*COBOLParagraph, len(unit.Paragraphs))
	paraIdxByName := make(map[string]int, len(unit.Paragraphs))
	for i := range unit.Paragraphs {
		paraByName[unit.Paragraphs[i].Name] = &unit.Paragraphs[i]
		paraIdxByName[unit.Paragraphs[i].Name] = i
	}

	sizeError := false
	stopped := false

	getFieldVal := func(name string, occIdx int) decimal.Dec128 {
		if tbl, ok := tables[name]; ok {
			if occIdx >= 0 && occIdx < len(tbl) {
				return tbl[occIdx]
			}
			return decimal.Dec128{}
		}
		return vals[name]
	}
	setFieldVal := func(name string, occIdx int, v decimal.Dec128) {
		if tbl, ok := tables[name]; ok {
			if occIdx >= 0 && occIdx < len(tbl) {
				tbl[occIdx] = v
				vals[fmt.Sprintf("%s(%d)", name, occIdx+1)] = v
			}
			return
		}
		vals[name] = v
	}

	var execStmts func(stmts []COBOLStmt)
	execParaRange := func(startPara, thruPara string) {
		if thruPara == "" {
			if p, ok := paraByName[startPara]; ok && !stopped {
				execStmts(p.Stmts)
			}
			return
		}
		si, ok1 := paraIdxByName[startPara]
		ei, ok2 := paraIdxByName[thruPara]
		if ok1 && ok2 && ei >= si {
			for pi := si; pi <= ei && !stopped; pi++ {
				execStmts(unit.Paragraphs[pi].Stmts)
			}
			return
		}
		if p, ok := paraByName[startPara]; ok && !stopped {
			execStmts(p.Stmts)
		}
		if p, ok := paraByName[thruPara]; ok && !stopped {
			execStmts(p.Stmts)
		}
	}

	execStmts = func(stmts []COBOLStmt) {
		for _, st := range stmts {
			if stopped {
				return
			}
			switch s := st.(type) {
			case *CobolMove:
				f := unit.FieldsByKey[s.Dst]
				if f == nil || !f.IsNumeric {
					continue
				}
				v, err := evalCOBOLExprUnit(unit, s.Src, vals, tables, f.Scale)
				occIdx := 0
				if s.TargetIndex != nil {
					if f.Occurs <= 1 {
						sizeError = true
						continue
					}
					idxV, idxErr := evalCOBOLExprUnit(unit, s.TargetIndex, vals, tables, 0)
					if idxErr != nil {
						sizeError = true
						continue
					}
					oi, ok := cobolCheckIndex(idxV, f.Occurs)
					if !ok {
						sizeError = true
						continue
					}
					occIdx = oi
				}
				if err != nil {
					sizeError = true
					continue
				}
				res, se, _ := decimal.StorePic(v, f.PicSpec(), decimal.RoundTrunc)
				if se {
					sizeError = true
				} else {
					setFieldVal(f.Name, occIdx, res)
				}

			case *CobolCompute:
				f := unit.FieldsByKey[s.Target]
				if f == nil || !f.IsNumeric {
					continue
				}
				v, err := evalCOBOLExprUnit(unit, s.Expr, vals, tables, f.Scale)
				se := err != nil
				occIdx := 0
				if s.TargetIndex != nil {
					if f.Occurs <= 1 {
						se = true
					} else if idxV, idxErr := evalCOBOLExprUnit(unit, s.TargetIndex, vals, tables, 0); idxErr != nil {
						se = true
					} else if oi, ok := cobolCheckIndex(idxV, f.Occurs); !ok {
						se = true
					} else {
						occIdx = oi
					}
				}
				var res decimal.Dec128
				if !se {
					res, se, _ = decimal.StorePic(v, f.PicSpec(), s.RoundMode)
				}
				if se {
					sizeError = true
					execStmts(s.OnSizeError)
				} else {
					setFieldVal(f.Name, occIdx, res)
					execStmts(s.NotOnSizeError)
				}

			case *CobolArith:
				f := unit.FieldsByKey[s.Target]
				if f == nil || !f.IsNumeric {
					continue
				}
				op := "+"
				switch s.Op {
				case "SUBTRACT":
					op = "-"
				case "MULTIPLY":
					op = "*"
				case "DIVIDE":
					op = "/"
				}
				v, err := evalCOBOLExprUnit(unit, CobolBinary{Op: op, Left: s.LHS, Right: s.RHS}, vals, tables, f.Scale)
				se := err != nil
				occIdx := 0
				if s.TargetIndex != nil {
					if f.Occurs <= 1 {
						se = true
					} else if idxV, idxErr := evalCOBOLExprUnit(unit, s.TargetIndex, vals, tables, 0); idxErr != nil {
						se = true
					} else if oi, ok := cobolCheckIndex(idxV, f.Occurs); !ok {
						se = true
					} else {
						occIdx = oi
					}
				}
				var res decimal.Dec128
				if !se {
					res, se, _ = decimal.StorePic(v, f.PicSpec(), s.RoundMode)
				}
				if se {
					sizeError = true
					execStmts(s.OnSizeError)
				} else {
					setFieldVal(f.Name, occIdx, res)
					execStmts(s.NotOnSizeError)
				}

			case *CobolIf:
				if evalCOBOLCondUnit(unit, s.Cond, vals, tables) {
					execStmts(s.Then)
				} else {
					execStmts(s.Else)
				}

			case *CobolEvaluate:
				var subj decimal.Dec128
				if !s.IsTrue && !s.IsFalse && s.Subject != nil {
					subj, _ = evalCOBOLExprUnit(unit, s.Subject, vals, tables, 2)
				}
				matched := false
				for _, wh := range s.Whens {
					hit := false
					for _, c := range wh.Conds {
						if s.IsTrue {
							if evalCOBOLCondUnit(unit, c.Value, vals, tables) {
								hit = true
								break
							}
						} else if s.IsFalse {
							if !evalCOBOLCondUnit(unit, c.Value, vals, tables) {
								hit = true
								break
							}
						} else if c.Thru != nil {
							lo, err1 := evalCOBOLExprUnit(unit, c.Value, vals, tables, 2)
							hi, err2 := evalCOBOLExprUnit(unit, c.Thru, vals, tables, 2)
							if err1 == nil && err2 == nil && subj.Cmp(lo) >= 0 && subj.Cmp(hi) <= 0 {
								hit = true
								break
							}
						} else {
							wv, err := evalCOBOLExprUnit(unit, c.Value, vals, tables, 2)
							if err == nil && subj.Cmp(wv) == 0 {
								hit = true
								break
							}
						}
					}
					if hit {
						matched = true
						execStmts(wh.Body)
						break
					}
				}
				if !matched {
					execStmts(s.WhenOther)
				}

			case *CobolPerform:
				runBody := func() {
					if s.TargetPara != "" {
						execParaRange(s.TargetPara, s.ThruPara)
					} else {
						execStmts(s.InlineBody)
					}
				}
				if s.VaryingVar == "" && s.Until == nil && s.Times == nil {
					runBody()
				} else if s.VaryingVar != "" {
					vf := unit.FieldsByKey[s.VaryingVar]
					if vf != nil {
						if fv, err := evalCOBOLExprUnit(unit, s.From, vals, tables, vf.Scale); err == nil {
							if sv, se, _ := decimal.StorePic(fv, vf.PicSpec(), decimal.RoundTrunc); !se {
								setFieldVal(vf.Name, 0, sv)
							}
						}
						for guard := 0; guard < 100000 && !stopped; guard++ {
							if evalCOBOLCondUnit(unit, s.Until, vals, tables) {
								break
							}
							runBody()
							if bv, err := evalCOBOLExprUnit(unit, s.By, vals, tables, vf.Scale); err == nil {
								if nxt, err2 := decimal.Add(getFieldVal(vf.Name, 0), bv, vf.Scale, decimal.RoundTrunc); err2 == nil {
									setFieldVal(vf.Name, 0, nxt)
								}
							}
						}
					}
				} else if s.Until != nil {
					for guard := 0; guard < 100000 && !stopped; guard++ {
						if evalCOBOLCondUnit(unit, s.Until, vals, tables) {
							break
						}
						runBody()
					}
				} else if s.Times != nil {
					n := int64(0)
					if tv, err := evalCOBOLExprUnit(unit, s.Times, vals, tables, 0); err == nil {
						if sc, err2 := decimal.Rescale(tv, 0, decimal.RoundTrunc); err2 == nil {
							if ni, ok := sc.Unscaled().ToInt64(); ok {
								n = ni
							}
						}
					}
					if n > 100000 {
						n = 100000
					}
					for iter := int64(0); iter < n && !stopped; iter++ {
						runBody()
					}
				}

			case *CobolStopRun:
				stopped = true
				return
			}
		}
	}

	if len(unit.Paragraphs) > 0 {
		execStmts(unit.Paragraphs[0].Stmts)
	}

	// Encode wire buffers using std/decimal COMP-3 / Zoned codecs (including OCCURS N tables).
	wireBytes := make(map[string][]byte, len(unit.Records))
	for _, r := range unit.Records {
		if r.WireSize <= 0 {
			continue
		}
		buf := make([]byte, r.WireSize)
		for _, fidx := range r.Fields {
			f := unit.Fields[fidx]
			if f.Redefines != "" || !f.IsNumeric {
				continue
			}
			count := 1
			if f.Occurs > 1 {
				count = f.Occurs
			}
			for k := 0; k < count; k++ {
				val := getFieldVal(f.Name, k)
				off := f.Offset + k*f.ByteSize
				if f.Usage == decimal.UsageComp3 {
					_, _ = decimal.EncodeComp3(val, f.Digits, f.Scale, f.Signed, buf[off:off+f.ByteSize])
				} else if f.Usage == decimal.UsageDisplay && enc == decimal.EncodingEBCDIC {
					_, _ = decimal.EncodeZoned(val, f.Digits, f.Scale, f.Signed, decimal.ZonedEBCDIC, buf[off:off+f.ByteSize])
				}
			}
		}
		wireBytes[r.Name] = buf
	}

	return &COBOLEvalResult{
		Fields:    vals,
		Tables:    tables,
		SizeError: sizeError,
		WireBytes: wireBytes,
	}, nil
}

func evalCOBOLExprUnit(unit *COBOLUnit, e COBOLExpr, vals map[string]decimal.Dec128, tables map[string][]decimal.Dec128, targetScale uint8) (decimal.Dec128, error) {
	switch ex := e.(type) {
	case CobolLitNum:
		return ex.Val, nil
	case CobolVarRef:
		if v, ok := vals[ex.Name]; ok {
			return v, nil
		}
		return decimal.Dec128{}, nil
	case CobolSubscript:
		if unit == nil {
			return decimal.Dec128{}, decimal.ErrSizeError
		}
		f := unit.FieldsByKey[ex.Name]
		if f == nil || !f.IsNumeric || f.Occurs <= 1 {
			return decimal.Dec128{}, decimal.ErrSizeError
		}
		idxV, err := evalCOBOLExprUnit(unit, ex.Index, vals, tables, 0)
		if err != nil {
			return decimal.Dec128{}, err
		}
		oi, ok := cobolCheckIndex(idxV, f.Occurs)
		if !ok {
			return decimal.Dec128{}, decimal.ErrSizeError
		}
		if tbl, ok := tables[f.Name]; ok && oi < len(tbl) {
			return tbl[oi], nil
		}
		return vals[fmt.Sprintf("%s(%d)", f.Name, oi+1)], nil
	case CobolUnary:
		sub, err := evalCOBOLExprUnit(unit, ex.Expr, vals, tables, targetScale)
		if err != nil {
			return decimal.Dec128{}, err
		}
		if ex.Op == "-" {
			return sub.Neg()
		}
		return sub, nil
	case CobolBinary:
		l, err := evalCOBOLExprUnit(unit, ex.Left, vals, tables, targetScale)
		if err != nil {
			return decimal.Dec128{}, err
		}
		r, err := evalCOBOLExprUnit(unit, ex.Right, vals, tables, targetScale)
		if err != nil {
			return decimal.Dec128{}, err
		}
		switch ex.Op {
		case "+":
			sc := l.Scale
			if r.Scale > sc {
				sc = r.Scale
			}
			return decimal.Add(l, r, sc, decimal.RoundTrunc)
		case "-":
			sc := l.Scale
			if r.Scale > sc {
				sc = r.Scale
			}
			return decimal.Sub(l, r, sc, decimal.RoundTrunc)
		case "*":
			sc := l.Scale + r.Scale
			if sc > decimal.MaxScale {
				sc = decimal.MaxScale
			}
			return decimal.Mul(l, r, sc, decimal.RoundTrunc)
		case "/":
			divSc := targetScale + 4
			if divSc < 6 {
				divSc = 6
			}
			if divSc > decimal.MaxScale {
				divSc = decimal.MaxScale
			}
			return decimal.Div(l, r, divSc, decimal.RoundTrunc)
		}
	}
	return decimal.Dec128{}, nil
}

func evalCOBOLCondUnit(unit *COBOLUnit, e COBOLExpr, vals map[string]decimal.Dec128, tables map[string][]decimal.Dec128) bool {
	switch ex := e.(type) {
	case CobolUnary:
		if ex.Op == "NOT" {
			return !evalCOBOLCondUnit(unit, ex.Expr, vals, tables)
		}
	case CobolBinary:
		if ex.Op == "AND" {
			return evalCOBOLCondUnit(unit, ex.Left, vals, tables) && evalCOBOLCondUnit(unit, ex.Right, vals, tables)
		}
		if ex.Op == "OR" {
			return evalCOBOLCondUnit(unit, ex.Left, vals, tables) || evalCOBOLCondUnit(unit, ex.Right, vals, tables)
		}
		l, err1 := evalCOBOLExprUnit(unit, ex.Left, vals, tables, 2)
		r, err2 := evalCOBOLExprUnit(unit, ex.Right, vals, tables, 2)
		if err1 != nil || err2 != nil {
			return false
		}
		c := l.Cmp(r)
		switch ex.Op {
		case "=":
			return c == 0
		case "!=":
			return c != 0
		case ">":
			return c > 0
		case ">=":
			return c >= 0
		case "<":
			return c < 0
		case "<=":
			return c <= 0
		}
	}
	return false
}

func verifyCOBOLPort(res *PortResult, opts VerifyOptions) (*VerifySummary, error) {
	unit := res.COBOL
	if unit == nil {
		return nil, errors.New("legacy: PortResult missing COBOLUnit")
	}
	ftlcPath, err := FindFTLC(opts.FTLCPath)
	if err != nil {
		return nil, err
	}

	// Collect numeric non-redefines scalar and OCCURS slots in stable order.
	slots := cobolStateSlots(unit)
	if len(slots) == 0 {
		return &VerifySummary{Passed: true, LeanProofValid: res.Receipt != nil && res.Receipt.LeanProof != nil && res.Receipt.LeanProof.LeanCSTValid}, nil
	}

	tmp, err := os.MkdirTemp("", "kuda-cobol-verify-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	if err := os.WriteFile(filepath.Join(tmp, "kuda_decimal.h"), []byte(decimal.C23Header()), 0o644); err != nil {
		return nil, err
	}

	c23Body := res.C23Source
	if opts.C23SourceOverride != "" {
		c23Body = opts.C23SourceOverride
	}

	prog := sanitizeIdent(unit.ProgramID)
	driver := buildCOBOLC23Driver(c23Body, unit, slots, prog)
	cPath := filepath.Join(tmp, "verify_cobol.c")
	binPath := filepath.Join(tmp, "verify_cobol")
	factsPath := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cPath, []byte(driver), 0o644); err != nil {
		return nil, err
	}

	cmd := exec.Command(ftlcPath, "-std=gnu23", "-O3", "-Wall", "-Wextra",
		"--facts="+factsPath, "-I", tmp, "-o", binPath, cPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ftlc compile COBOL C23 failed: %v\n%s", err, out)
	}

	zeroAlloc, vecLoops, err := auditFTLCFacts(factsPath, "kuda_"+prog+"_run", "kuda_"+prog+"_pack_wire")
	if err != nil {
		return nil, err
	}

	totalCases := opts.effectiveCases()
	cases, goldenCount := generateCOBOLTestCasesSlots(slots, totalCases, opts.effectiveSeed())

	// Execute all cases through compiled C23 binary in one fast batch.
	c23Outs, err := runCOBOLC23BatchSlots(binPath, unit, slots, cases)
	if err != nil {
		return nil, err
	}

	sum := &VerifySummary{
		Passed:              true,
		TotalCases:          len(cases),
		GoldenCases:         goldenCount,
		PropertyCases:       len(cases) - goldenCount,
		FTLCCompiled:        true,
		FTLCZeroAlloc:       zeroAlloc,
		FTLCVectorizedLoops: vecLoops,
		LeanProofValid:      res.Receipt != nil && res.Receipt.LeanProof != nil && res.Receipt.LeanProof.LeanCSTValid,
	}

	for i, inp := range cases {
		goOut, err := EvalCOBOL(unit, inp, opts.WireEncoding)
		if err != nil {
			return nil, err
		}
		mismatch, reason := compareCOBOLResultSlots(unit, slots, goOut, c23Outs[i])
		if mismatch {
			sum.Passed = false
			sum.FailedCases++
			if sum.FirstFailure == nil {
				sum.FirstFailure = formatCOBOLCounterexampleSlots(i, slots, inp, goOut, c23Outs[i], 0, reason)
				// Shrink the first failure to a minimal counterexample!
				shrunkInp, steps, shrunkGo, shrunkC23, shrunkReason := shrinkCOBOLCaseSlots(
					binPath, unit, slots, opts.WireEncoding, inp,
				)
				sum.ShrunkCounterexample = formatCOBOLCounterexampleSlots(i, slots, shrunkInp, shrunkGo, shrunkC23, steps, shrunkReason)
			}
		}
	}
	return sum, nil
}

func buildCOBOLC23Driver(c23Body string, unit *COBOLUnit, slots []cobolSlot, prog string) string {
	var b strings.Builder
	b.WriteString("#include <stdio.h>\n")
	b.WriteString("#include <string.h>\n")
	b.WriteString(c23Body)
	b.WriteString("\nint main(void) {\n")
	b.WriteString("    int ncases = 0;\n")
	b.WriteString("    if (scanf(\"%d\", &ncases) != 1) return 1;\n")
	b.WriteString("    for (int c = 0; c < ncases; ++c) {\n")
	fmt.Fprintf(&b, "        kuda_%s_state_t st;\n", prog)
	b.WriteString("        memset(&st, 0, sizeof(st));\n")
	for _, sl := range slots {
		b.WriteString("        {\n")
		b.WriteString("            long long hi = 0; unsigned long long lo = 0; unsigned int sc = 0;\n")
		b.WriteString("            if (scanf(\"%lld %llu %u\", &hi, &lo, &sc) != 3) return 2;\n")
		fmt.Fprintf(&b, "            %s.hi = (int64_t)hi; %s.lo = (uint64_t)lo; %s.scale = (uint8_t)sc;\n", sl.CExpr, sl.CExpr, sl.CExpr)
		b.WriteString("        }\n")
	}
	fmt.Fprintf(&b, "        kuda_%s_run(&st);\n", prog)
	b.WriteString("        printf(\"%d\", st.size_error ? 1 : 0);\n")
	for _, sl := range slots {
		fmt.Fprintf(&b, "        printf(\" %%lld %%llu %%u\", (long long)%s.hi, (unsigned long long)%s.lo, (unsigned int)%s.scale);\n",
			sl.CExpr, sl.CExpr, sl.CExpr)
	}
	// Print wire bytes hex for every record to verify exact COMP-3 nibbles & REDEFINES buffers.
	for _, r := range unit.Records {
		if r.WireSize <= 0 {
			continue
		}
		rName := sanitizeIdent(r.Name)
		b.WriteString("        putchar(' ');\n")
		fmt.Fprintf(&b, "        for (int wi = 0; wi < %d; ++wi) printf(\"%%02x\", (unsigned)st.wire_%s[wi]);\n", r.WireSize, rName)
	}
	b.WriteString("        putchar('\\n');\n")
	b.WriteString("    }\n    return 0;\n}\n")
	return b.String()
}

func runCOBOLC23BatchSlots(binPath string, unit *COBOLUnit, slots []cobolSlot, cases []map[string]decimal.Dec128) ([]*COBOLEvalResult, error) {
	var inBuf bytes.Buffer
	fmt.Fprintf(&inBuf, "%d\n", len(cases))
	for _, inp := range cases {
		for _, sl := range slots {
			v := inp[sl.Key]
			fmt.Fprintf(&inBuf, "%d %d %d ", v.Hi, v.Lo, v.Scale)
		}
		inBuf.WriteByte('\n')
	}
	cmd := exec.Command(binPath)
	cmd.Stdin = &inBuf
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("C23 COBOL oracle runner failed: %v\n%s", err, outBytes)
	}
	lines := strings.Split(strings.TrimSpace(string(outBytes)), "\n")
	if len(lines) != len(cases) {
		return nil, fmt.Errorf("C23 COBOL runner returned %d lines, want %d", len(lines), len(cases))
	}
	results := make([]*COBOLEvalResult, len(cases))
	for i, line := range lines {
		toks := strings.Fields(line)
		pos := 0
		se := toks[pos] == "1"
		pos++
		fields := make(map[string]decimal.Dec128, len(slots))
		tables := make(map[string][]decimal.Dec128)
		for _, sl := range slots {
			hi, _ := strconv.ParseInt(toks[pos], 10, 64)
			lo, _ := strconv.ParseUint(toks[pos+1], 10, 64)
			sc, _ := strconv.ParseUint(toks[pos+2], 10, 8)
			pos += 3
			d := decimal.Dec128{Hi: hi, Lo: lo, Scale: uint8(sc)}
			fields[sl.Key] = d
			if sl.Field.Occurs > 1 {
				tbl := tables[sl.Field.Name]
				if tbl == nil {
					tbl = make([]decimal.Dec128, sl.Field.Occurs)
				}
				tbl[sl.OccIdx] = d
				tables[sl.Field.Name] = tbl
			}
		}
		wires := make(map[string][]byte, len(unit.Records))
		for _, r := range unit.Records {
			if r.WireSize <= 0 {
				continue
			}
			wb, _ := hex.DecodeString(toks[pos])
			pos++
			wires[r.Name] = wb
		}
		results[i] = &COBOLEvalResult{Fields: fields, Tables: tables, SizeError: se, WireBytes: wires}
	}
	return results, nil
}

func generateCOBOLTestCasesSlots(slots []cobolSlot, total int, seed uint64) ([]map[string]decimal.Dec128, int) {
	rng := &splitMix64{state: seed}
	var cases []map[string]decimal.Dec128

	fieldMax := func(f COBOLField) decimal.Dec128 {
		capDigits := f.Digits
		if capDigits > 15 {
			capDigits = 15
		}
		var raw int64 = 1
		for i := 0; i < capDigits; i++ {
			raw *= 10
		}
		raw--
		d, _ := decimal.FromUnscaledInt64(raw, f.Scale)
		return d
	}

	tieStrs := []string{
		"0", "0.01", "-0.01", "0.005", "0.015", "0.025", "0.035",
		"-0.005", "-0.015", "-0.025", "-0.035", "1.00", "2.00", "3.00",
		"2.50", "3.50", "-2.50", "-3.50", "100.50", "-100.50",
		"4999.99", "5000.00", "5000.01", "99999.99", "-99999.99",
	}

	makeBase := func() map[string]decimal.Dec128 {
		m := make(map[string]decimal.Dec128, len(slots))
		for _, sl := range slots {
			v, _ := decimal.Zero(sl.Field.Scale)
			if sl.Field.InitValue != "" {
				if p, err := decimal.Parse(strings.Trim(sl.Field.InitValue, `"'`)); err == nil {
					if sv, se, _ := decimal.StorePic(p, sl.Field.PicSpec(), decimal.RoundTrunc); !se {
						v = sv
					}
				}
			}
			m[sl.Key] = v
		}
		return m
	}

	cases = append(cases, makeBase())

	for _, sl := range slots {
		f := sl.Field
		maxV := fieldMax(f)
		edges := []decimal.Dec128{maxV}
		if f.Signed {
			if negMax, err := maxV.Neg(); err == nil {
				edges = append(edges, negMax)
			}
		}
		for _, ts := range tieStrs {
			if d, err := decimal.Parse(ts); err == nil {
				if sv, se, _ := decimal.StorePic(d, f.PicSpec(), decimal.RoundTrunc); !se {
					edges = append(edges, sv)
				}
			}
		}
		for _, ev := range edges {
			m := makeBase()
			m[sl.Key] = ev
			cases = append(cases, m)
		}
	}

	allMax := makeBase()
	allNegMax := makeBase()
	allZero := makeBase()
	for _, sl := range slots {
		mx := fieldMax(sl.Field)
		allMax[sl.Key] = mx
		if sl.Field.Signed {
			if nmx, err := mx.Neg(); err == nil {
				allNegMax[sl.Key] = nmx
			}
		}
		allZero[sl.Key], _ = decimal.Zero(sl.Field.Scale)
	}
	cases = append(cases, allMax, allNegMax, allZero)
	goldenCount := len(cases)

	for len(cases) < total {
		m := make(map[string]decimal.Dec128, len(slots))
		for _, sl := range slots {
			f := sl.Field
			capDigits := f.Digits
			if capDigits > 12 {
				capDigits = 12
			}
			var lim uint64 = 1
			for d := 0; d < capDigits; d++ {
				lim *= 10
			}
			var mag uint64
			if rng.nextU64()%2 == 0 {
				smallLim := lim
				if smallLim > 100000 {
					smallLim = 100000
				}
				mag = rng.nextU64() % smallLim
			} else {
				mag = rng.nextU64() % lim
			}
			raw := int64(mag)
			if f.Signed && rng.nextU64()%2 == 0 {
				raw = -raw
			}
			v, _ := decimal.FromUnscaledInt64(raw, f.Scale)
			m[sl.Key] = v
		}
		cases = append(cases, m)
	}
	return cases, goldenCount
}

func compareCOBOLResultSlots(unit *COBOLUnit, slots []cobolSlot, goOut, c23Out *COBOLEvalResult) (bool, string) {
	if goOut.SizeError != c23Out.SizeError {
		return true, fmt.Sprintf("size_error mismatch: go=%v c23=%v", goOut.SizeError, c23Out.SizeError)
	}
	for _, sl := range slots {
		gv := goOut.Fields[sl.Key]
		cv := c23Out.Fields[sl.Key]
		if gv != cv {
			return true, fmt.Sprintf("field %s mismatch: go=%s c23=%s", sl.Key, gv, cv)
		}
	}
	for _, r := range unit.Records {
		if r.WireSize <= 0 {
			continue
		}
		if !bytes.Equal(goOut.WireBytes[r.Name], c23Out.WireBytes[r.Name]) {
			return true, fmt.Sprintf("wire record %s mismatch: go=%x c23=%x", r.Name, goOut.WireBytes[r.Name], c23Out.WireBytes[r.Name])
		}
	}
	return false, ""
}

func formatCOBOLCounterexampleSlots(idx int, slots []cobolSlot, inp map[string]decimal.Dec128, goOut, c23Out *COBOLEvalResult, steps int, reason string) *Counterexample {
	inMap := make(map[string]string, len(slots))
	expMap := make(map[string]string, len(slots)+1)
	actMap := make(map[string]string, len(slots)+1)
	for _, sl := range slots {
		inMap[sl.Key] = inp[sl.Key].String()
		expMap[sl.Key] = goOut.Fields[sl.Key].String()
		actMap[sl.Key] = c23Out.Fields[sl.Key].String()
	}
	expMap["SIZE_ERROR"] = strconv.FormatBool(goOut.SizeError)
	actMap["SIZE_ERROR"] = strconv.FormatBool(c23Out.SizeError)
	return &Counterexample{
		CaseIndex:   idx,
		Inputs:      inMap,
		Expected:    expMap,
		Actual:      actMap,
		ShrinkSteps: steps,
		Reason:      reason,
	}
}

func shrinkCOBOLCaseSlots(
	binPath string,
	unit *COBOLUnit,
	slots []cobolSlot,
	enc decimal.RecordEncoding,
	orig map[string]decimal.Dec128,
) (map[string]decimal.Dec128, int, *COBOLEvalResult, *COBOLEvalResult, string) {
	cur := make(map[string]decimal.Dec128, len(orig))
	for k, v := range orig {
		cur[k] = v
	}

	evalMismatch := func(cand map[string]decimal.Dec128) (bool, *COBOLEvalResult, *COBOLEvalResult, string) {
		g, err := EvalCOBOL(unit, cand, enc)
		if err != nil {
			return false, nil, nil, ""
		}
		outs, err := runCOBOLC23BatchSlots(binPath, unit, slots, []map[string]decimal.Dec128{cand})
		if err != nil || len(outs) != 1 {
			return false, nil, nil, ""
		}
		mis, reason := compareCOBOLResultSlots(unit, slots, g, outs[0])
		return mis, g, outs[0], reason
	}

	_, bestGo, bestC23, bestReason := evalMismatch(cur)
	steps := 0

	for _, sl := range slots {
		if cur[sl.Key].IsZero() {
			continue
		}
		saved := cur[sl.Key]
		cur[sl.Key], _ = decimal.Zero(sl.Field.Scale)
		if mis, g, c, r := evalMismatch(cur); mis {
			steps++
			bestGo, bestC23, bestReason = g, c, r
		} else {
			cur[sl.Key] = saved
		}
	}

	for _, sl := range slots {
		raw, ok := cur[sl.Key].Unscaled().ToInt64()
		if !ok || raw == 0 {
			continue
		}
		sign := int64(1)
		mag := raw
		if mag < 0 {
			sign = -1
			mag = -mag
		}
		for _, small := range []int64{1, 5, 15, 25} {
			if small >= mag {
				break
			}
			candVal, _ := decimal.FromUnscaledInt64(sign*small, sl.Field.Scale)
			saved := cur[sl.Key]
			cur[sl.Key] = candVal
			if mis, g, c, r := evalMismatch(cur); mis {
				mag = small
				steps++
				bestGo, bestC23, bestReason = g, c, r
				break
			}
			cur[sl.Key] = saved
		}
		for mag >= 1000 && steps < 64 {
			reduced := (mag/10000)*1000 + (mag % 1000)
			if reduced >= mag {
				reduced = mag % 1000
			}
			candVal, _ := decimal.FromUnscaledInt64(sign*reduced, sl.Field.Scale)
			saved := cur[sl.Key]
			cur[sl.Key] = candVal
			if mis, g, c, r := evalMismatch(cur); mis {
				mag = reduced
				steps++
				bestGo, bestC23, bestReason = g, c, r
			} else {
				cur[sl.Key] = saved
				break
			}
		}
		lo, hi := int64(0), mag
		for lo+1 < hi && steps < 64 {
			mid := lo + (hi-lo)/2
			candVal, _ := decimal.FromUnscaledInt64(sign*mid, sl.Field.Scale)
			saved := cur[sl.Key]
			cur[sl.Key] = candVal
			if mis, g, c, r := evalMismatch(cur); mis {
				hi = mid
				steps++
				bestGo, bestC23, bestReason = g, c, r
			} else {
				cur[sl.Key] = saved
				lo = mid
			}
		}
	}

	return cur, steps, bestGo, bestC23, bestReason
}

// ══════════════════════════════════════════════════════════════════════════════
// Fortran Reference Interpreter, Differential Oracle & Property Shrinker
// ══════════════════════════════════════════════════════════════════════════════

// FortranEnv holds scalar and 1-based column-major array bindings for Fortran evaluation.
type FortranEnv struct {
	Ints   map[string]int64
	Floats map[string]float64
	Arrays map[string][]float64
	Result float64
}

func cloneFortranEnv(e FortranEnv) FortranEnv {
	out := FortranEnv{
		Ints:   make(map[string]int64, len(e.Ints)),
		Floats: make(map[string]float64, len(e.Floats)),
		Arrays: make(map[string][]float64, len(e.Arrays)),
		Result: e.Result,
	}
	for k, v := range e.Ints {
		out.Ints[k] = v
	}
	for k, v := range e.Floats {
		out.Floats[k] = v
	}
	for k, v := range e.Arrays {
		cp := make([]float64, len(v))
		copy(cp, v)
		out.Arrays[k] = cp
	}
	return out
}

// EvalFortran executes a parsed FortranUnit directly using exact 1-based column-major indexing.
func EvalFortran(unit *FortranUnit, in FortranEnv) (*FortranEnv, error) {
	env := cloneFortranEnv(in)

	// Initialize any undeclared local variables and local temporary arrays.
	for _, v := range unit.Vars {
		if v.IsArray() {
			if _, ok := env.Arrays[v.Name]; !ok {
				sz := evalFortranArrayLen(v, env)
				env.Arrays[v.Name] = make([]float64, sz)
			}
		} else if v.BaseType == "i64" {
			if _, ok := env.Ints[v.Name]; !ok {
				env.Ints[v.Name] = 0
			}
		} else {
			if _, ok := env.Floats[v.Name]; !ok {
				env.Floats[v.Name] = 0
			}
		}
	}

	returned := false
	var execStmts func(stmts []FortranStmt) error
	execStmts = func(stmts []FortranStmt) error {
		for _, st := range stmts {
			if returned {
				return nil
			}
			switch s := st.(type) {
			case *FtnAssign:
				// Whole-array C = MATMUL(A, B)
				if len(s.Indices) == 0 && s.TargetSlice == nil {
					if call, ok := s.Value.(FtnCall); ok && call.Func == "MATMUL" && len(call.Args) == 2 {
						aRef := call.Args[0].(FtnVarRef)
						bRef := call.Args[1].(FtnVarRef)
						va, vb := unit.VarsByName[aRef.Name], unit.VarsByName[bRef.Name]
						m := evalFtnDimExpr(va.Dims[0].Upper, env)
						k := evalFtnDimExpr(va.Dims[1].Upper, env)
						n := evalFtnDimExpr(vb.Dims[1].Upper, env)
						aArr := env.Arrays[aRef.Name]
						bArr := env.Arrays[bRef.Name]
						cArr := env.Arrays[s.TargetName]
						if len(cArr) < int(m*n) {
							cArr = make([]float64, m*n)
							env.Arrays[s.TargetName] = cArr
						}
						for j := int64(1); j <= n; j++ {
							for i := int64(1); i <= m; i++ {
								acc := 0.0
								for kk := int64(1); kk <= k; kk++ {
									acc += aArr[(kk-1)*m+(i-1)] * bArr[(j-1)*k+(kk-1)]
								}
								cArr[(j-1)*m+(i-1)] = acc
							}
						}
						continue
					}
				}
				// 1-based slice assignment: OUT(2:N-1) = A(2:N-1) + B(1:N-2)
				if s.TargetSlice != nil {
					lo, hi := evalFtnSliceBounds(unit, s.TargetName, s.TargetSlice.Lo, s.TargetSlice.Hi, env)
					slen := hi - lo + 1
					if slen > 0 {
						vals := make([]float64, slen)
						for k := int64(0); k < slen; k++ {
							v, err := evalFortranArrayElem(unit, s.Value, k, env)
							if err != nil {
								return err
							}
							vals[k] = v
						}
						dst := env.Arrays[s.TargetName]
						for k := int64(0); k < slen; k++ {
							idx := int(lo - 1 + k)
							if idx < 0 || idx >= len(dst) {
								return fmt.Errorf("slice %s index %d out of bounds (len %d)", s.TargetName, lo+k, len(dst))
							}
							dst[idx] = vals[k]
						}
					}
					continue
				}
				// Whole-array elementwise assignment: OUT = OUT + ALPHA * A, OUT = 0.0D0
				if len(s.Indices) == 0 {
					if tv := unit.VarsByName[s.TargetName]; tv != nil && tv.IsArray() {
						dst := env.Arrays[s.TargetName]
						n := evalFortranArrayLen(*tv, env)
						if len(dst) < n {
							n = len(dst)
						}
						vals := make([]float64, n)
						for k := 0; k < n; k++ {
							v, err := evalFortranArrayElem(unit, s.Value, int64(k), env)
							if err != nil {
								return err
							}
							vals[k] = v
						}
						copy(dst[:n], vals)
						continue
					}
				}
				val, err := evalFortranExpr(unit, s.Value, env)
				if err != nil {
					return err
				}
				if len(s.Indices) == 0 {
					v := unit.VarsByName[s.TargetName]
					if v != nil && v.BaseType == "i64" {
						env.Ints[s.TargetName] = int64(val)
					} else {
						env.Floats[s.TargetName] = val
					}
				} else {
					idx, err := evalFortranLinearIndex(unit, s.TargetName, s.Indices, env)
					if err != nil {
						return err
					}
					env.Arrays[s.TargetName][idx] = val
				}

			case *FtnWhere:
				wlen := evalFortranWhereLen(unit, s, env)
				if wlen <= 0 {
					continue
				}
				// Snapshot mask element-wise before mutating target arrays (exact Fortran 90/95 semantics).
				masks := make([]bool, wlen)
				for k := int64(0); k < wlen; k++ {
					mv, err := evalFortranArrayElem(unit, s.Mask, k, env)
					if err != nil {
						return err
					}
					masks[k] = mv != 0
				}
				for k := int64(0); k < wlen; k++ {
					branch := s.Elsewhere
					if masks[k] {
						branch = s.Body
					}
					for _, bs := range branch {
						a, ok := bs.(*FtnAssign)
						if !ok {
							continue
						}
						v, err := evalFortranArrayElem(unit, a.Value, k, env)
						if err != nil {
							return err
						}
						dst := env.Arrays[a.TargetName]
						lo := int64(1)
						if a.TargetSlice != nil {
							lo, _ = evalFtnSliceBounds(unit, a.TargetName, a.TargetSlice.Lo, a.TargetSlice.Hi, env)
						}
						idx := int(lo - 1 + k)
						if idx >= 0 && idx < len(dst) {
							dst[idx] = v
						}
					}
				}

			case *FtnDo:
				startF, err := evalFortranExpr(unit, s.Start, env)
				if err != nil {
					return err
				}
				endF, err := evalFortranExpr(unit, s.End, env)
				if err != nil {
					return err
				}
				step := int64(1)
				if s.Step != nil {
					stF, err := evalFortranExpr(unit, s.Step, env)
					if err != nil {
						return err
					}
					step = int64(stF)
				}
				if step == 0 {
					continue
				}
				start, end := int64(startF), int64(endF)
				for idx := start; (step > 0 && idx <= end) || (step < 0 && idx >= end); idx += step {
					env.Ints[s.Var] = idx
					if err := execStmts(s.Body); err != nil {
						return err
					}
					if returned {
						return nil
					}
				}

			case *FtnIf:
				condV, err := evalFortranExpr(unit, s.Cond, env)
				if err != nil {
					return err
				}
				if condV != 0 {
					if err := execStmts(s.Then); err != nil {
						return err
					}
				} else {
					if err := execStmts(s.Else); err != nil {
						return err
					}
				}

			case *FtnReturn:
				returned = true
				return nil
			}
		}
		return nil
	}

	if err := execStmts(unit.Body); err != nil {
		return nil, err
	}
	if unit.Kind == "function" && unit.ResultVar != "" {
		env.Result = env.Floats[unit.ResultVar]
	}
	return &env, nil
}

func evalFtnDimExpr(expr string, env FortranEnv) int64 {
	s := strings.TrimSpace(expr)
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v
	}
	if v, ok := env.Ints[s]; ok {
		return v
	}
	// Support simple "N-1" or "N+1" bounds.
	if idx := strings.IndexByte(s, '-'); idx > 0 {
		return evalFtnDimExpr(s[:idx], env) - evalFtnDimExpr(s[idx+1:], env)
	}
	if idx := strings.IndexByte(s, '+'); idx > 0 {
		return evalFtnDimExpr(s[:idx], env) + evalFtnDimExpr(s[idx+1:], env)
	}
	return 1
}

func evalFtnSliceBounds(unit *FortranUnit, arrName string, loExpr, hiExpr FtnExpr, env FortranEnv) (int64, int64) {
	lo := int64(1)
	if loExpr != nil {
		if lv, err := evalFortranExpr(unit, loExpr, env); err == nil {
			lo = int64(lv)
		}
	}
	hi := int64(len(env.Arrays[arrName]))
	if hiExpr != nil {
		if hv, err := evalFortranExpr(unit, hiExpr, env); err == nil {
			hi = int64(hv)
		}
	}
	return lo, hi
}

func evalFortranWhereLen(unit *FortranUnit, s *FtnWhere, env FortranEnv) int64 {
	for _, bs := range s.Body {
		if a, ok := bs.(*FtnAssign); ok {
			if a.TargetSlice != nil {
				lo, hi := evalFtnSliceBounds(unit, a.TargetName, a.TargetSlice.Lo, a.TargetSlice.Hi, env)
				if hi < lo {
					return 0
				}
				return hi - lo + 1
			}
			return int64(len(env.Arrays[a.TargetName]))
		}
	}
	return 0
}

func evalFortranArrayElem(unit *FortranUnit, e FtnExpr, k int64, env FortranEnv) (float64, error) {
	switch ex := e.(type) {
	case FtnVarRef:
		if v := unit.VarsByName[ex.Name]; v != nil && v.IsArray() {
			arr := env.Arrays[ex.Name]
			if k < 0 || int(k) >= len(arr) {
				return 0, fmt.Errorf("array %s index %d out of bounds (len %d)", ex.Name, k+1, len(arr))
			}
			return arr[k], nil
		}
		if iv, ok := env.Ints[ex.Name]; ok {
			return float64(iv), nil
		}
		return env.Floats[ex.Name], nil
	case FtnSlice:
		lo, _ := evalFtnSliceBounds(unit, ex.Array, ex.Lo, ex.Hi, env)
		idx := int(lo - 1 + k)
		arr := env.Arrays[ex.Array]
		if idx < 0 || idx >= len(arr) {
			return 0, fmt.Errorf("slice %s index %d out of bounds (len %d)", ex.Array, lo+k, len(arr))
		}
		return arr[idx], nil
	case FtnUnary:
		v, err := evalFortranArrayElem(unit, ex.Expr, k, env)
		if err != nil {
			return 0, err
		}
		switch ex.Op {
		case "-":
			return -v, nil
		case "NOT":
			if v == 0 {
				return 1, nil
			}
			return 0, nil
		default:
			return v, nil
		}
	case FtnBinary:
		l, err := evalFortranArrayElem(unit, ex.Left, k, env)
		if err != nil {
			return 0, err
		}
		r, err := evalFortranArrayElem(unit, ex.Right, k, env)
		if err != nil {
			return 0, err
		}
		switch ex.Op {
		case "+":
			return l + r, nil
		case "-":
			return l - r, nil
		case "*":
			return l * r, nil
		case "/":
			return l / r, nil
		case "**":
			return math.Pow(l, r), nil
		case "==":
			return boolF(l == r), nil
		case "!=":
			return boolF(l != r), nil
		case "<":
			return boolF(l < r), nil
		case "<=":
			return boolF(l <= r), nil
		case ">":
			return boolF(l > r), nil
		case ">=":
			return boolF(l >= r), nil
		case "&&":
			return boolF(l != 0 && r != 0), nil
		case "||":
			return boolF(l != 0 || r != 0), nil
		}
	default:
		return evalFortranExpr(unit, e, env)
	}
	return 0, nil
}

func evalFortranArrayLen(v FortranVar, env FortranEnv) int {
	if v.HasAssumedShape() {
		if arr, ok := env.Arrays[v.Name]; ok {
			return len(arr)
		}
		for _, k := range []string{"N", "M", "LEN"} {
			if n, ok := env.Ints[k]; ok && n >= 0 {
				return int(n)
			}
		}
		return 0
	}
	total := int64(1)
	for _, d := range v.Dims {
		lo := evalFtnDimExpr(d.Lower, env)
		hi := evalFtnDimExpr(d.Upper, env)
		span := hi - lo + 1
		if span < 0 {
			span = 0
		}
		total *= span
	}
	return int(total)
}

func evalFortranLinearIndex(unit *FortranUnit, arrName string, indices []FtnExpr, env FortranEnv) (int, error) {
	v := unit.VarsByName[arrName]
	if v == nil || len(v.Dims) == 0 {
		return 0, fmt.Errorf("unknown Fortran array %s", arrName)
	}
	if len(indices) == 1 {
		iF, err := evalFortranExpr(unit, indices[0], env)
		if err != nil {
			return 0, err
		}
		lb := evalFtnDimExpr(v.Dims[0].Lower, env)
		idx := int(int64(iF) - lb)
		if idx < 0 || idx >= len(env.Arrays[arrName]) {
			return 0, fmt.Errorf("array %s index %d out of bounds (len %d)", arrName, int64(iF), len(env.Arrays[arrName]))
		}
		return idx, nil
	}
	if len(indices) == 2 {
		iF, err := evalFortranExpr(unit, indices[0], env)
		if err != nil {
			return 0, err
		}
		jF, err := evalFortranExpr(unit, indices[1], env)
		if err != nil {
			return 0, err
		}
		lb1 := evalFtnDimExpr(v.Dims[0].Lower, env)
		hi1 := evalFtnDimExpr(v.Dims[0].Upper, env)
		lb2 := evalFtnDimExpr(v.Dims[1].Lower, env)
		ld := hi1 - lb1 + 1
		idx := int((int64(jF)-lb2)*ld + (int64(iF) - lb1))
		if idx < 0 || idx >= len(env.Arrays[arrName]) {
			return 0, fmt.Errorf("array %s(%d,%d) linear %d out of bounds (len %d)", arrName, int64(iF), int64(jF), idx, len(env.Arrays[arrName]))
		}
		return idx, nil
	}
	return 0, fmt.Errorf("unsupported rank %d for %s", len(indices), arrName)
}

func evalFortranExpr(unit *FortranUnit, e FtnExpr, env FortranEnv) (float64, error) {
	switch ex := e.(type) {
	case FtnLitFloat:
		return ex.Val, nil
	case FtnLitInt:
		return float64(ex.Val), nil
	case FtnVarRef:
		if v, ok := env.Ints[ex.Name]; ok {
			return float64(v), nil
		}
		return env.Floats[ex.Name], nil
	case FtnIndex:
		idx, err := evalFortranLinearIndex(unit, ex.Array, ex.Args, env)
		if err != nil {
			return 0, err
		}
		return env.Arrays[ex.Array][idx], nil
	case FtnUnary:
		v, err := evalFortranExpr(unit, ex.Expr, env)
		if err != nil {
			return 0, err
		}
		switch ex.Op {
		case "-":
			return -v, nil
		case "NOT":
			if v == 0 {
				return 1, nil
			}
			return 0, nil
		default:
			return v, nil
		}
	case FtnBinary:
		l, err := evalFortranExpr(unit, ex.Left, env)
		if err != nil {
			return 0, err
		}
		r, err := evalFortranExpr(unit, ex.Right, env)
		if err != nil {
			return 0, err
		}
		switch ex.Op {
		case "+":
			return l + r, nil
		case "-":
			return l - r, nil
		case "*":
			return l * r, nil
		case "/":
			return l / r, nil
		case "**":
			return math.Pow(l, r), nil
		case "==":
			return boolF(l == r), nil
		case "!=":
			return boolF(l != r), nil
		case "<":
			return boolF(l < r), nil
		case "<=":
			return boolF(l <= r), nil
		case ">":
			return boolF(l > r), nil
		case ">=":
			return boolF(l >= r), nil
		case "&&":
			return boolF(l != 0 && r != 0), nil
		case "||":
			return boolF(l != 0 || r != 0), nil
		}
	case FtnCall:
		switch ex.Func {
		case "DOT_PRODUCT":
			xRef := ex.Args[0].(FtnVarRef)
			yRef := ex.Args[1].(FtnVarRef)
			xa, ya := env.Arrays[xRef.Name], env.Arrays[yRef.Name]
			n := len(xa)
			if len(ya) < n {
				n = len(ya)
			}
			sum := 0.0
			for i := 0; i < n; i++ {
				sum += xa[i] * ya[i]
			}
			return sum, nil
		case "ABS":
			v, err := evalFortranExpr(unit, ex.Args[0], env)
			return math.Abs(v), err
		case "SQRT":
			v, err := evalFortranExpr(unit, ex.Args[0], env)
			return math.Sqrt(v), err
		case "MAX":
			a, err1 := evalFortranExpr(unit, ex.Args[0], env)
			b, err2 := evalFortranExpr(unit, ex.Args[1], env)
			if err1 != nil {
				return 0, err1
			}
			return math.Max(a, b), err2
		case "MIN":
			a, err1 := evalFortranExpr(unit, ex.Args[0], env)
			b, err2 := evalFortranExpr(unit, ex.Args[1], env)
			if err1 != nil {
				return 0, err1
			}
			return math.Min(a, b), err2
		}
	}
	return 0, nil
}

func boolF(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func verifyFortranPort(res *PortResult, opts VerifyOptions) (*VerifySummary, error) {
	unit := res.Fortran
	if unit == nil {
		return nil, errors.New("legacy: PortResult missing FortranUnit")
	}
	ftlcPath, err := FindFTLC(opts.FTLCPath)
	if err != nil {
		return nil, err
	}

	tmp, err := os.MkdirTemp("", "kuda-fortran-verify-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	c23Body := res.C23Source
	if opts.C23SourceOverride != "" {
		c23Body = opts.C23SourceOverride
	}

	fnName := "kuda_ftn_" + sanitizeIdent(unit.Name)
	driver := buildFortranC23Driver(c23Body, unit, fnName)
	cPath := filepath.Join(tmp, "verify_fortran.c")
	binPath := filepath.Join(tmp, "verify_fortran")
	factsPath := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cPath, []byte(driver), 0o644); err != nil {
		return nil, err
	}

	cmd := exec.Command(ftlcPath, "-std=gnu23", "-O3", "-march=native", "-Wall", "-Wextra",
		"--facts="+factsPath, "-o", binPath, cPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ftlc compile Fortran C23 failed: %v\n%s", err, out)
	}

	zeroAlloc, vecLoops, err := auditFTLCFacts(factsPath, fnName)
	if err != nil {
		return nil, err
	}

	totalCases := opts.effectiveCases()
	cases, goldenCount := generateFortranTestCases(unit, totalCases, opts.effectiveSeed())
	c23Outs, err := runFortranC23Batch(binPath, unit, cases)
	if err != nil {
		return nil, err
	}

	tol := opts.effectiveTol()
	sum := &VerifySummary{
		Passed:              true,
		TotalCases:          len(cases),
		GoldenCases:         goldenCount,
		PropertyCases:       len(cases) - goldenCount,
		FTLCCompiled:        true,
		FTLCZeroAlloc:       zeroAlloc,
		FTLCVectorizedLoops: vecLoops,
		LeanProofValid:      res.Receipt != nil && res.Receipt.LeanProof != nil && res.Receipt.LeanProof.LeanCSTValid,
	}

	for i, inp := range cases {
		goOut, err := EvalFortran(unit, inp)
		if err != nil {
			return nil, err
		}
		mis, maxErr, reason := compareFortranEnv(unit, goOut, c23Outs[i], tol)
		if maxErr > sum.MaxAbsErr {
			sum.MaxAbsErr = maxErr
		}
		if mis {
			sum.Passed = false
			sum.FailedCases++
			if sum.FirstFailure == nil {
				sum.FirstFailure = formatFortranCounterexample(i, unit, inp, goOut, c23Outs[i], 0, reason)
				shrunkInp, steps, shrunkGo, shrunkC23, shrunkReason := shrinkFortranCase(binPath, unit, inp, tol)
				sum.ShrunkCounterexample = formatFortranCounterexample(i, unit, shrunkInp, shrunkGo, shrunkC23, steps, shrunkReason)
			}
		}
	}
	return sum, nil
}

func buildFortranC23Driver(c23Body string, unit *FortranUnit, fnName string) string {
	var b strings.Builder
	b.WriteString("#include <stdio.h>\n#include <stdlib.h>\n")
	b.WriteString(c23Body)
	b.WriteString("\nint main(void) {\n")
	b.WriteString("    int ncases = 0;\n")
	b.WriteString("    if (scanf(\"%d\", &ncases) != 1) return 1;\n")
	b.WriteString("    for (int c = 0; c < ncases; ++c) {\n")

	// Read scalar parameters first, then arrays (prefixed with length).
	var callArgs []string
	var allocd []string
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v == nil {
			continue
		}
		callArgs = append(callArgs, v.KudaName)
		if !v.IsArray() {
			if v.BaseType == "i64" {
				fmt.Fprintf(&b, "        long long _in_%s = 0; if (scanf(\"%%lld\", &_in_%s) != 1) return 2;\n", v.KudaName, v.KudaName)
				fmt.Fprintf(&b, "        int64_t %s = (int64_t)_in_%s;\n", v.KudaName, v.KudaName)
			} else {
				fmt.Fprintf(&b, "        double %s = 0.0; if (scanf(\"%%lf\", &%s) != 1) return 2;\n", v.KudaName, v.KudaName)
			}
		} else {
			fmt.Fprintf(&b, "        int _len_%s = 0; if (scanf(\"%%d\", &_len_%s) != 1) return 2;\n", v.KudaName, v.KudaName)
			fmt.Fprintf(&b, "        double *%s = (double *)calloc((size_t)(_len_%s > 0 ? _len_%s : 1), sizeof(double));\n", v.KudaName, v.KudaName, v.KudaName)
			fmt.Fprintf(&b, "        for (int _k = 0; _k < _len_%s; ++_k) { if (scanf(\"%%lf\", &%s[_k]) != 1) return 2; }\n", v.KudaName, v.KudaName)
			allocd = append(allocd, v.KudaName)
		}
	}
	// Pass explicit runtime length arguments for any assumed-shape `DIMENSION(:)` array params.
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v != nil && v.HasAssumedShape() {
			callArgs = append(callArgs, "(int64_t)_len_"+v.KudaName)
		}
	}
	// Allocate scratch buffers for local temporary arrays (passed to the zero-alloc kernel).
	for _, v := range unit.Vars {
		if !v.IsParam && v.IsArray() {
			callArgs = append(callArgs, v.KudaName)
			fmt.Fprintf(&b, "        int _len_%s = 0; if (scanf(\"%%d\", &_len_%s) != 1) return 2;\n", v.KudaName, v.KudaName)
			fmt.Fprintf(&b, "        double *%s = (double *)calloc((size_t)(_len_%s > 0 ? _len_%s : 1), sizeof(double));\n", v.KudaName, v.KudaName, v.KudaName)
			allocd = append(allocd, v.KudaName)
		}
	}

	if unit.Kind == "function" {
		fmt.Fprintf(&b, "        double _ret = %s(%s);\n", fnName, strings.Join(callArgs, ", "))
		b.WriteString("        printf(\"%.17g\", _ret);\n")
	} else {
		fmt.Fprintf(&b, "        %s(%s);\n", fnName, strings.Join(callArgs, ", "))
		b.WriteString("        printf(\"0\");\n")
	}
	// Emit all OUT/INOUT array elements.
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v != nil && v.IsArray() && (v.Intent == "out" || v.Intent == "inout") {
			fmt.Fprintf(&b, "        for (int _k = 0; _k < _len_%s; ++_k) printf(\" %%.17g\", %s[_k]);\n", v.KudaName, v.KudaName)
		}
	}
	b.WriteString("        putchar('\\n');\n")
	for _, a := range allocd {
		fmt.Fprintf(&b, "        free(%s);\n", a)
	}
	b.WriteString("    }\n    return 0;\n}\n")
	return b.String()
}

func runFortranC23Batch(binPath string, unit *FortranUnit, cases []FortranEnv) ([]*FortranEnv, error) {
	var inBuf bytes.Buffer
	fmt.Fprintf(&inBuf, "%d\n", len(cases))
	for _, env := range cases {
		for _, pName := range unit.Params {
			v := unit.VarsByName[pName]
			if v == nil {
				continue
			}
			if !v.IsArray() {
				if v.BaseType == "i64" {
					fmt.Fprintf(&inBuf, "%d ", env.Ints[pName])
				} else {
					fmt.Fprintf(&inBuf, "%.17g ", env.Floats[pName])
				}
			} else {
				arr := env.Arrays[pName]
				fmt.Fprintf(&inBuf, "%d ", len(arr))
				for _, x := range arr {
					fmt.Fprintf(&inBuf, "%.17g ", x)
				}
			}
		}
		for _, v := range unit.Vars {
			if !v.IsParam && v.IsArray() {
				fmt.Fprintf(&inBuf, "%d ", evalFortranArrayLen(v, env))
			}
		}
		inBuf.WriteByte('\n')
	}

	cmd := exec.Command(binPath)
	cmd.Stdin = &inBuf
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("C23 Fortran oracle runner failed: %v\n%s", err, outBytes)
	}
	lines := strings.Split(strings.TrimSpace(string(outBytes)), "\n")
	if len(lines) != len(cases) {
		return nil, fmt.Errorf("C23 Fortran runner returned %d lines, want %d", len(lines), len(cases))
	}

	outs := make([]*FortranEnv, len(cases))
	for i, line := range lines {
		toks := strings.Fields(line)
		pos := 0
		res := cloneFortranEnv(cases[i])
		res.Result, _ = strconv.ParseFloat(toks[pos], 64)
		pos++
		for _, pName := range unit.Params {
			v := unit.VarsByName[pName]
			if v != nil && v.IsArray() && (v.Intent == "out" || v.Intent == "inout") {
				n := len(res.Arrays[pName])
				for k := 0; k < n; k++ {
					res.Arrays[pName][k], _ = strconv.ParseFloat(toks[pos], 64)
					pos++
				}
			}
		}
		outs[i] = &res
	}
	return outs, nil
}

func generateFortranTestCases(unit *FortranUnit, total int, seed uint64) ([]FortranEnv, int) {
	rng := &splitMix64{state: seed}

	var intParams []string
	var floatParams []string
	var arrParams []*FortranVar
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v == nil {
			continue
		}
		if v.IsArray() {
			arrParams = append(arrParams, v)
		} else if v.BaseType == "i64" {
			intParams = append(intParams, pName)
		} else {
			floatParams = append(floatParams, pName)
		}
	}

	buildCase := func(dimVals map[string]int64, scalarVal float64, filler func(v *FortranVar, idx int) float64) FortranEnv {
		env := FortranEnv{
			Ints:   make(map[string]int64, len(intParams)),
			Floats: make(map[string]float64, len(floatParams)),
			Arrays: make(map[string][]float64, len(arrParams)),
		}
		for _, ip := range intParams {
			if dv, ok := dimVals[ip]; ok {
				env.Ints[ip] = dv
			} else {
				env.Ints[ip] = 3
			}
		}
		for _, fp := range floatParams {
			env.Floats[fp] = scalarVal
		}
		for _, av := range arrParams {
			n := evalFortranArrayLen(*av, env)
			arr := make([]float64, n)
			for i := 0; i < n; i++ {
				arr[i] = filler(av, i)
			}
			env.Arrays[av.Name] = arr
		}
		return env
	}

	var cases []FortranEnv
	// Golden rectangular & edge shapes: 1x1, 1x4, 4x1, 2x3, 3x2, 4x5, 5x4, 6x6, 8x8, 12x12.
	shapes := [][2]int64{{1, 1}, {2, 2}, {1, 4}, {4, 1}, {2, 3}, {3, 2}, {4, 5}, {5, 4}, {6, 6}, {8, 8}, {12, 12}}
	for _, sh := range shapes {
		dims := map[string]int64{}
		for idx, ip := range intParams {
			if idx%2 == 0 {
				dims[ip] = sh[0]
			} else {
				dims[ip] = sh[1]
			}
		}
		// 1. Distinct 1-based ramp (immediately detects transpose or 0-based off-by-one bugs!).
		cases = append(cases, buildCase(dims, 1.5, func(_ *FortranVar, i int) float64 {
			return float64(i+1) * 0.25
		}))
		// 2. All zeros.
		cases = append(cases, buildCase(dims, 0.0, func(_ *FortranVar, _ int) float64 { return 0.0 }))
		// 3. Alternating negative/positive values.
		cases = append(cases, buildCase(dims, -2.5, func(_ *FortranVar, i int) float64 {
			if i%2 == 0 {
				return float64(i + 1)
			}
			return -float64(i + 1)
		}))
		// 4. 1-based corner impulses: first element and last element only!
		cases = append(cases, buildCase(dims, 1.0, func(_ *FortranVar, i int) float64 {
			if i == 0 {
				return 1.0
			}
			return 0.0
		}))
		cases = append(cases, buildCase(dims, 1.0, func(v *FortranVar, i int) float64 {
			// Place non-zero at last column-major corner (M, N).
			last := evalFortranArrayLen(*v, FortranEnv{Ints: dims}) - 1
			if i == last {
				return -3.0
			}
			return 0.0
		}))
	}
	goldenCount := len(cases)

	// Property cases up to total (default 1,200).
	for len(cases) < total {
		dims := map[string]int64{}
		for _, ip := range intParams {
			dims[ip] = int64(rng.nextU64()%7) + 1 // 1..7
		}
		alpha := rng.nextFloat(-10.0, 10.0)
		cases = append(cases, buildCase(dims, alpha, func(_ *FortranVar, _ int) float64 {
			return rng.nextFloat(-50.0, 50.0)
		}))
	}
	return cases, goldenCount
}

func compareFortranEnv(unit *FortranUnit, goOut, c23Out *FortranEnv, tol float64) (bool, float64, string) {
	maxErr := 0.0
	checkVal := func(label string, g, c float64) (bool, string) {
		if math.IsNaN(g) != math.IsNaN(c) || math.IsInf(g, 0) != math.IsInf(c, 0) {
			return true, fmt.Sprintf("%s NaN/Inf mismatch: go=%g c23=%g", label, g, c)
		}
		diff := math.Abs(g - c)
		scale := math.Max(1.0, math.Max(math.Abs(g), math.Abs(c)))
		if diff > maxErr {
			maxErr = diff
		}
		if diff > tol*scale {
			return true, fmt.Sprintf("%s mismatch: go=%.17g c23=%.17g (diff=%.3e > tol=%.3e)", label, g, c, diff, tol*scale)
		}
		return false, ""
	}

	if unit.Kind == "function" {
		if mis, reason := checkVal(unit.ResultVar, goOut.Result, c23Out.Result); mis {
			return true, maxErr, reason
		}
	}
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v != nil && v.IsArray() && (v.Intent == "out" || v.Intent == "inout") {
			ga, ca := goOut.Arrays[pName], c23Out.Arrays[pName]
			if len(ga) != len(ca) {
				return true, maxErr, fmt.Sprintf("array %s len mismatch: go=%d c23=%d", pName, len(ga), len(ca))
			}
			for i := range ga {
				if mis, reason := checkVal(fmt.Sprintf("%s[%d]", pName, i+1), ga[i], ca[i]); mis {
					return true, maxErr, reason
				}
			}
		}
	}
	return false, maxErr, ""
}

func formatFortranCounterexample(idx int, unit *FortranUnit, inp FortranEnv, goOut, c23Out *FortranEnv, steps int, reason string) *Counterexample {
	inMap := map[string]string{}
	expMap := map[string]string{}
	actMap := map[string]string{}

	keys := make([]string, 0, len(inp.Ints))
	for k := range inp.Ints {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		inMap[k] = strconv.FormatInt(inp.Ints[k], 10)
	}
	for k, v := range inp.Floats {
		inMap[k] = strconv.FormatFloat(v, 'g', 6, 64)
	}
	for k, a := range inp.Arrays {
		inMap[k] = fmt.Sprintf("len=%d %v", len(a), a)
	}
	if unit.Kind == "function" {
		expMap[unit.ResultVar] = strconv.FormatFloat(goOut.Result, 'g', 12, 64)
		actMap[unit.ResultVar] = strconv.FormatFloat(c23Out.Result, 'g', 12, 64)
	}
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v != nil && v.IsArray() && (v.Intent == "out" || v.Intent == "inout") {
			expMap[pName] = fmt.Sprintf("%v", goOut.Arrays[pName])
			actMap[pName] = fmt.Sprintf("%v", c23Out.Arrays[pName])
		}
	}
	return &Counterexample{
		CaseIndex:   idx,
		Inputs:      inMap,
		Expected:    expMap,
		Actual:      actMap,
		ShrinkSteps: steps,
		Reason:      reason,
	}
}

// shrinkFortranCase shrinks failing Fortran dimensions toward 1 and array entries toward 0/1.
func shrinkFortranCase(
	binPath string,
	unit *FortranUnit,
	orig FortranEnv,
	tol float64,
) (FortranEnv, int, *FortranEnv, *FortranEnv, string) {
	cur := cloneFortranEnv(orig)
	evalMismatch := func(cand FortranEnv) (bool, *FortranEnv, *FortranEnv, string) {
		g, err := EvalFortran(unit, cand)
		if err != nil {
			return false, nil, nil, ""
		}
		outs, err := runFortranC23Batch(binPath, unit, []FortranEnv{cand})
		if err != nil || len(outs) != 1 {
			return false, nil, nil, ""
		}
		mis, _, reason := compareFortranEnv(unit, g, outs[0], tol)
		return mis, g, outs[0], reason
	}

	_, bestGo, bestC23, bestReason := evalMismatch(cur)
	steps := 0

	// Phase 1: shrink dimension integers toward 1 (truncating arrays to new sizes).
	dimNames := make([]string, 0, len(cur.Ints))
	for k := range cur.Ints {
		dimNames = append(dimNames, k)
	}
	sort.Strings(dimNames)
	for _, dn := range dimNames {
		for cur.Ints[dn] > 1 && steps < 40 {
			cand := cloneFortranEnv(cur)
			cand.Ints[dn] = cur.Ints[dn] - 1
			for _, pName := range unit.Params {
				v := unit.VarsByName[pName]
				if v != nil && v.IsArray() {
					n := evalFortranArrayLen(*v, cand)
					if n < len(cand.Arrays[pName]) {
						cand.Arrays[pName] = cand.Arrays[pName][:n]
					}
				}
			}
			if mis, g, c, r := evalMismatch(cand); mis {
				cur = cand
				steps++
				bestGo, bestC23, bestReason = g, c, r
			} else {
				break
			}
		}
	}

	// Phase 2: simplify array elements toward 0.0 or 1.0.
	arrNames := make([]string, 0, len(cur.Arrays))
	for k := range cur.Arrays {
		arrNames = append(arrNames, k)
	}
	sort.Strings(arrNames)
	for _, an := range arrNames {
		for i := range cur.Arrays[an] {
			if cur.Arrays[an][i] == 0.0 || steps >= 80 {
				continue
			}
			saved := cur.Arrays[an][i]
			for _, simple := range []float64{0.0, 1.0} {
				if saved == simple {
					continue
				}
				cur.Arrays[an][i] = simple
				if mis, g, c, r := evalMismatch(cur); mis {
					steps++
					bestGo, bestC23, bestReason = g, c, r
					break
				}
				cur.Arrays[an][i] = saved
			}
		}
	}

	return cur, steps, bestGo, bestC23, bestReason
}
