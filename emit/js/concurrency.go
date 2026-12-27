package js

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// alefRuntimeJS is emitted ONLY when a module actually uses Alef concurrency
// (ParBlock, AltBlock, ChanMake, SendStmt, RecvExpr), keeping nav_loader and
// single-threaded island bundles byte-identical.
const alefRuntimeJS = `class __KudaChan {
  constructor(cap = 0) {
    this.cap = Math.max(0, Number(cap) | 0);
    this.buf = [];
    this.rx = [];
    this.tx = [];
    this.rw = [];
    this.sw = [];
    this.closed = false;
  }
  _wake(list) {
    if (list.length === 0) return;
    const copy = list.splice(0, list.length);
    for (const fn of copy) fn();
  }
  _sub(list, fn) {
    list.push(fn);
    return () => { const i = list.indexOf(fn); if (i >= 0) list.splice(i, 1); };
  }
  onRecvReady(fn) { return this._sub(this.rw, fn); }
  onSendReady(fn) { return this._sub(this.sw, fn); }
  trySend(v) {
    if (this.closed) throw new Error("send on closed chan");
    if (this.rx.length > 0) {
      const r = this.rx.shift();
      r(v);
      return true;
    }
    if (this.buf.length < this.cap) {
      this.buf.push(v);
      this._wake(this.rw);
      return true;
    }
    return false;
  }
  send(v) {
    if (this.trySend(v)) return Promise.resolve();
    return new Promise((r) => {
      this.tx.push({ v, r });
      this._wake(this.rw);
    });
  }
  tryRecv() {
    if (this.buf.length > 0) {
      const v = this.buf.shift();
      if (this.tx.length > 0) {
        const t = this.tx.shift();
        this.buf.push(t.v);
        t.r();
      }
      this._wake(this.sw);
      return [true, v];
    }
    if (this.tx.length > 0) {
      const t = this.tx.shift();
      t.r();
      this._wake(this.sw);
      return [true, t.v];
    }
    if (this.closed) return [true, undefined];
    return [false, undefined];
  }
  recv() {
    const r = this.tryRecv();
    if (r[0]) return Promise.resolve(r[1]);
    return new Promise((res) => {
      this.rx.push(res);
      this._wake(this.sw);
    });
  }
  close() {
    if (this.closed) return;
    this.closed = true;
    while (this.rx.length > 0) this.rx.shift()(undefined);
    this._wake(this.rw);
    this._wake(this.sw);
  }
}
async function __kudaAlt(arms) {
  for (;;) {
    let defIdx = -1;
    for (let i = 0; i < arms.length; i++) {
      const a = arms[i];
      if (a.k === "r") {
        const r = a.c.tryRecv();
        if (r[0]) return [i, r[1]];
      } else if (a.k === "s") {
        if (a.c.trySend(a.v())) return [i, undefined];
      } else if (a.k === "d") {
        defIdx = i;
      }
    }
    if (defIdx >= 0) return [defIdx, undefined];
    await new Promise((resolve) => {
      let done = false;
      const offs = [];
      const wake = () => {
        if (done) return;
        done = true;
        for (const off of offs) off();
        resolve();
      };
      for (const a of arms) {
        if (a.k === "r") offs.push(a.c.onRecvReady(wake));
        else if (a.k === "s") offs.push(a.c.onSendReady(wake));
      }
    });
  }
}
`

func usesConcurrency(mod *ir.Module) bool {
	if mod == nil {
		return false
	}
	for _, fn := range mod.Funcs {
		if stmtsHaveConcurrencyOp(fn.Body) {
			return true
		}
	}
	return false
}

// computeAsyncFuncs returns the transitive set of functions that must be emitted
// as `async` because they execute or call Alef concurrency primitives.
func computeAsyncFuncs(mod *ir.Module) map[string]bool {
	out := make(map[string]bool)
	if mod == nil {
		return out
	}
	for _, fn := range mod.Funcs {
		if stmtsNeedAsync(fn.Body) {
			out[fn.Name] = true
		}
	}
	changed := true
	for changed {
		changed = false
		for _, fn := range mod.Funcs {
			if out[fn.Name] {
				continue
			}
			refs := make(map[string]int)
			countFuncRefsStmts(fn.Body, refs)
			for callee := range refs {
				if out[callee] {
					out[fn.Name] = true
					changed = true
					break
				}
			}
		}
	}
	return out
}

func stmtsHaveConcurrencyOp(stmts []ir.Stmt) bool {
	var found bool
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(e ir.Expr) {
		if e == nil || found {
			return
		}
		switch ex := e.(type) {
		case *ir.ChanMake, *ir.RecvExpr:
			found = true
		case *ir.Unary:
			walkE(ex.Operand)
		case *ir.Binary:
			walkE(ex.Left)
			walkE(ex.Right)
		case *ir.Cast:
			walkE(ex.Src)
		case *ir.TryExpr:
			walkE(ex.Operand)
		case *ir.FieldGet:
			walkE(ex.Base)
		case *ir.IndexGet:
			walkE(ex.Base)
			walkE(ex.Index)
		case *ir.Call:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.StructLit:
			for _, f := range ex.Fields {
				walkE(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleGet:
			walkE(ex.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walkE(ex.Grant)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.CapDelegate:
			walkE(ex.Grant)
		case *ir.HostGetProp:
			walkE(ex.Obj)
		case *ir.HostGetIndex:
			walkE(ex.Obj)
			walkE(ex.Index)
		case *ir.HostCallMethod:
			walkE(ex.Obj)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.HostCallValue:
			walkE(ex.Callee)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.JSIntrinsic:
			for _, a := range ex.Args {
				walkE(a)
			}
		}
	}
	walkS = func(ss []ir.Stmt) {
		for _, st := range ss {
			if found {
				return
			}
			switch s := st.(type) {
			case *ir.ParBlock, *ir.AltBlock, *ir.SendStmt:
				found = true
			case *ir.LocalSet:
				walkE(s.Val)
			case *ir.GlobalSet:
				walkE(s.Val)
			case *ir.FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *ir.IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ir.ForRange:
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *ir.Switch:
				walkE(s.Scrutinee)
				for _, cs := range s.Cases {
					walkS(cs.Body)
				}
				walkS(s.Default)
			case *ir.ArenaBlock:
				walkS(s.Body)
			case *ir.RforkBlock:
				walkS(s.Body)
			case *ir.Defer:
				walkS(s.Body)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(stmts)
	return found
}

// stmtsNeedAsync reports whether stmts require an `async` enclosing function.
// Pure ChanMake without send/recv/par/alt does not need await.
func stmtsNeedAsync(stmts []ir.Stmt) bool {
	var found bool
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(e ir.Expr) {
		if e == nil || found {
			return
		}
		switch ex := e.(type) {
		case *ir.RecvExpr:
			found = true
		case *ir.JSIntrinsic:
			if ex.Name == "js_async" {
				found = true
				return
			}
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.Unary:
			walkE(ex.Operand)
		case *ir.Binary:
			walkE(ex.Left)
			walkE(ex.Right)
		case *ir.Cast:
			walkE(ex.Src)
		case *ir.TryExpr:
			walkE(ex.Operand)
		case *ir.FieldGet:
			walkE(ex.Base)
		case *ir.IndexGet:
			walkE(ex.Base)
			walkE(ex.Index)
		case *ir.Call:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.StructLit:
			for _, f := range ex.Fields {
				walkE(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleGet:
			walkE(ex.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walkE(ex.Grant)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.CapDelegate:
			walkE(ex.Grant)
		case *ir.HostGetProp:
			walkE(ex.Obj)
		case *ir.HostGetIndex:
			walkE(ex.Obj)
			walkE(ex.Index)
		case *ir.HostCallMethod:
			walkE(ex.Obj)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.HostCallValue:
			walkE(ex.Callee)
			for _, a := range ex.Args {
				walkE(a)
			}
		}
	}
	walkS = func(ss []ir.Stmt) {
		for _, st := range ss {
			if found {
				return
			}
			switch s := st.(type) {
			case *ir.ParBlock, *ir.AltBlock, *ir.SendStmt:
				found = true
			case *ir.LocalSet:
				walkE(s.Val)
			case *ir.GlobalSet:
				walkE(s.Val)
			case *ir.FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *ir.IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ir.ForRange:
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *ir.Switch:
				walkE(s.Scrutinee)
				for _, cs := range s.Cases {
					walkS(cs.Body)
				}
				walkS(s.Default)
			case *ir.ArenaBlock:
				walkS(s.Body)
			case *ir.RforkBlock:
				walkS(s.Body)
			case *ir.Defer:
				walkS(s.Body)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(stmts)
	return found
}

func (c *emitCtx) emitParBlock(sb *strings.Builder, fn *ir.Func, locals map[int]string, s *ir.ParBlock, indent string) {
	if len(s.Branches) == 0 {
		return
	}
	fmt.Fprintf(sb, "%sawait Promise.all([\n", indent)
	for i, br := range s.Branches {
		fmt.Fprintf(sb, "%s  (async () => {\n", indent)
		c.emitBlockStmts(sb, fn, locals, br, indent+"    ")
		if i+1 < len(s.Branches) {
			fmt.Fprintf(sb, "%s  })(),\n", indent)
		} else {
			fmt.Fprintf(sb, "%s  })()\n", indent)
		}
	}
	fmt.Fprintf(sb, "%s]);\n", indent)
}

func (c *emitCtx) coerceChanSend(fn *ir.Func, locals map[int]string, ch, val ir.Expr) string {
	vStr := c.emitExpr(fn, locals, val)
	if ch != nil && ch.Type().Kind == ir.TypeChan && ch.Type().Elem != nil {
		ek := ch.Type().Elem.EffectiveKind()
		if (ek == ir.TypeI64 || ek == ir.TypeU64) && val != nil && !val.Type().Is64Bit() {
			return fmt.Sprintf("BigInt(%s)", vStr)
		}
	}
	return vStr
}

func (c *emitCtx) emitAltBlock(sb *strings.Builder, fn *ir.Func, locals map[int]string, s *ir.AltBlock, indent string) {
	if len(s.Arms) == 0 {
		return
	}
	fmt.Fprintf(sb, "%s{\n%s  const [__ai, __av] = await __kudaAlt([\n", indent, indent)
	for i, arm := range s.Arms {
		comma := ","
		if i+1 == len(s.Arms) {
			comma = ""
		}
		switch {
		case arm.IsDefault:
			fmt.Fprintf(sb, "%s    { k: \"d\" }%s\n", indent, comma)
		case arm.IsRecv:
			fmt.Fprintf(sb, "%s    { k: \"r\", c: %s }%s\n", indent, c.emitExpr(fn, locals, arm.Channel), comma)
		case arm.IsSend:
			fmt.Fprintf(sb, "%s    { k: \"s\", c: %s, v: () => %s }%s\n", indent, c.emitExpr(fn, locals, arm.Channel), c.coerceChanSend(fn, locals, arm.Channel, arm.SendVal), comma)
		default:
			fmt.Fprintf(sb, "%s    { k: \"d\" }%s\n", indent, comma)
		}
	}
	fmt.Fprintf(sb, "%s  ]);\n%s  switch (__ai) {\n", indent, indent)
	for i, arm := range s.Arms {
		fmt.Fprintf(sb, "%s    case %d: {\n", indent, i)
		if arm.IsRecv && arm.BindID >= 0 {
			bn := locals[arm.BindID]
			if bn == "" {
				bn = fmt.Sprintf("_alt%d", arm.BindID)
				locals[arm.BindID] = bn
			}
			fmt.Fprintf(sb, "%s      %s = __av;\n", indent, bn)
		}
		c.emitBlockStmts(sb, fn, locals, arm.Body, indent+"      ")
		fmt.Fprintf(sb, "%s      break;\n%s    }\n", indent, indent)
	}
	fmt.Fprintf(sb, "%s  }\n%s}\n", indent, indent)
}
