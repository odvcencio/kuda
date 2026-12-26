package js

import "github.com/odvcencio/kuda/ir"

// Plan 9 /nav control opcodes matching browser_caps.p9cap & GoSX navigation actions.
const (
	CtlNavPrefetch       = 1
	CtlNavNavigate       = 2
	CtlNavSubmitAction   = 3
	CtlNavViewTransition = 4
)

// EmitNavLoader compiles the @target(js) Managed Navigation Micro-Loader Typed MIR
// module (`NavLoaderModule()`) through `Emit`, producing a standalone `< 1.5 KB` raw /
// `< 800 B` gzipped micro-loader that intercepts `<a data-gosx-link>` click & hover
// prefetch, `<form data-gosx-action>` submit, `data-gosx-view-transition`, and `popstate`.
func EmitNavLoader(minify bool) ([]byte, error) {
	return Emit(NavLoaderModule(), Options{
		Minify: minify,
		IIFE:   true,
	})
}

func jsRaw(tpl string, args ...ir.Expr) ir.Expr {
	all := make([]ir.Expr, 0, 1+len(args))
	all = append(all, &ir.ConstStr{Val: tpl})
	all = append(all, args...)
	return &ir.JSIntrinsic{Name: "js_raw_expr", Args: all, Ty: ir.TyAny}
}

// NavLoaderModule constructs the canonical @target(js) Typed MIR module for GoSX's
// Managed Navigation Micro-Loader, including an unexported helper to verify MIR DCE.
func NavLoaderModule() *ir.Module {
	m := &ir.Module{
		Package: "gosx_nav_loader",
	}

	// Globals (mangled by frequency in minified IIFE mode)
	// 0: PFX, 1: win, 2: doc, 3: loc, 4: cs, 5: loading, 6: hit, 7: seen (bounded Map)
	m.Globals = []*ir.Global{
		{ID: 0, Name: "PFX", Type: ir.TyStr, Targets: ir.TargetJS, InitStr: "data-gosx-"},
		{ID: 1, Name: "win", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "window"},
		{ID: 2, Name: "doc", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "document"},
		{ID: 3, Name: "loc", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "location"},
		{ID: 4, Name: "cs", Type: ir.TyAny, Targets: ir.TargetJS},
		{ID: 5, Name: "loading", Type: ir.TyAny, Targets: ir.TargetJS},
		{ID: 6, Name: "hit", Type: ir.TyAny, Targets: ir.TargetJS},
		{ID: 7, Name: "seen", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "new Map"},
	}
	gGet := func(id int) ir.Expr { return &ir.GlobalGet{GlobalID: id, Ty: ir.TyAny} }
	lGet := func(id int) ir.Expr { return &ir.LocalGet{LocalID: id, Ty: ir.TyAny} }

	usesNav := []ir.UsesRow{{Path: "/nav", Mode: ir.CapCtl}}

	// Dead helper intentionally unexported & unreferenced to exercise mod.DCE(ir.TargetJS)
	fnDead := &ir.Func{
		Name:    "unused_nav_debug_banner",
		Targets: ir.TargetJS,
		Params:  []ir.Local{{ID: 0, Name: "msg", Type: ir.TyStr, IsParam: true}},
		Ret:     ir.TyStr,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.ConstStr{Val: "[gosx-nav-debug]"}},
		},
	}

	// fn gattr(el, sfx) -> attr(el, PFX + sfx)
	fnGattr := &ir.Func{
		Name:    "gattr",
		Targets: ir.TargetJS,
		Params: []ir.Local{
			{ID: 0, Name: "el", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "sfx", Type: ir.TyStr, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Return{Val: jsRaw(`$0??$1`,
				&ir.Call{FuncName: "attr", Args: []ir.Expr{lGet(0), jsRaw(`"data-kd-"+$0`, lGet(1))}, Ty: ir.TyAny},
				&ir.Call{FuncName: "attr", Args: []ir.Expr{lGet(0), jsRaw(`$0+$1`, gGet(0), lGet(1))}, Ty: ir.TyAny},
			)},
		},
	}

	// fn attr(el, name) -> el?.getAttribute?.(name)
	fnAttr := &ir.Func{
		Name:    "attr",
		Targets: ir.TargetJS,
		Params: []ir.Local{
			{ID: 0, Name: "el", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "name", Type: ir.TyStr, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Return{Val: jsRaw(`$0?.getAttribute?.($1)`, lGet(0), lGet(1))},
		},
	}

	// fn sel(sfx) -> "[data-kd-" + sfx + "],[data-gosx-" + sfx + "]"
	fnSel := &ir.Func{
		Name:    "sel",
		Targets: ir.TargetJS,
		Params:  []ir.Local{{ID: 0, Name: "sfx", Type: ir.TyStr, IsParam: true}},
		Ret:     ir.TyStr,
		Body: []ir.Stmt{
			&ir.Return{Val: jsRaw(`"[data-kd-"+$0+"],["+$1+$0+"]"`, lGet(0), gGet(0))},
		},
	}

	// fn same(href) -> strict same-origin http/https URL (rejects javascript:, data:, protocol-relative //, \\, /\, non-strings, and cross-origin)
	fnSame := &ir.Func{
		Name:    "same",
		Targets: ir.TargetJS,
		Params:  []ir.Local{{ID: 0, Name: "href", Type: ir.TyAny, IsParam: true}},
		Ret:     ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(`try{let _r=typeof $0=="string"&&$0.trim(),_= _r&&new URL(_r,$1.href);return _&&_r[0]+_r[1]!="//"&&_.origin==$1.origin&&_.protocol[0]=="h"&&_}catch{}`, lGet(0), gGet(3))},
		},
	}

	// fn link(n) -> matched <a data-kd-link|data-gosx-link> anchor (caching parsed URL into global `hit`)
	fnLink := &ir.Func{
		Name:    "link",
		Targets: ir.TargetJS,
		Params:  []ir.Local{{ID: 0, Name: "n", Type: ir.TyAny, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "a", Type: ir.TyAny},
			{ID: 2, Name: "h", Type: ir.TyAny},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.LocalSet{
				LocalID: 1,
				Val:     jsRaw(`$0?.closest?.("a[data-kd-link],a["+$1+"link]")`, lGet(0), gGet(0)),
			},
			&ir.LocalSet{
				LocalID: 2,
				Val:     jsRaw(`$0&&$1`, lGet(1), &ir.Call{FuncName: "attr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "href"}}, Ty: ir.TyAny}),
			},
			&ir.Return{
				Val: jsRaw(
					`$0&&$0[0]!="#"&&!$1.target&&$2==null&&$3==null&&($4=$5)&&$1`,
					lGet(2),
					lGet(1),
					&ir.Call{FuncName: "attr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "download"}}, Ty: ir.TyAny},
					&ir.Call{FuncName: "gattr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "native"}}, Ty: ir.TyAny},
					gGet(6),
					&ir.Call{FuncName: "same", Args: []ir.Expr{lGet(2)}, Ty: ir.TyAny},
				),
			},
		},
	}

	// fn cache(url, anchor) -> bounded Map (max 64 entries, zero prototype pollution) prefetch dispatch
	fnCache := &ir.Func{
		Name:    "cache",
		Targets: ir.TargetJS,
		Uses:    usesNav,
		Params: []ir.Local{
			{ID: 0, Name: "url", Type: ir.TyStr, IsParam: true},
			{ID: 1, Name: "a", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.If{
				Cond: jsRaw(`$0.has($1)`, gGet(7), lGet(0)),
				Then: []ir.Stmt{&ir.Return{}},
			},
			&ir.Eval{Expr: jsRaw(`$0.size>=64&&$0.delete($0.keys().next().value);$0.set($1,1);$2(0,_=>_.prefetch?.($1,$3,1))`, gGet(7), lGet(0), fnRef("run"), lGet(1))},
		},
	}

	// fn obs() -> IntersectionObserver for prefetch="viewport" links
	fnObs := &ir.Func{
		Name:    "obs",
		Targets: ir.TargetJS,
		Uses:    usesNav,
		Ret:     ir.TyVoid,
		Body: []ir.Stmt{
			&ir.If{
				Cond: jsRaw(`typeof IntersectionObserver!="function"||!$0.querySelectorAll`, gGet(2)),
				Then: []ir.Stmt{&ir.Return{}},
			},
			&ir.Eval{Expr: jsRaw(`let _o=new IntersectionObserver(_e=>{for(let _x of _e){let _t=_x.target,_a=_x.isIntersecting&&$0(_t);_a&&(_o.unobserve(_t),$1($2.href,_a))}});for(let _n of $3.querySelectorAll('a[data-kd-prefetch="viewport"],a['+$4+'prefetch="viewport"]'))_o.observe(_n)`,
				fnRef("link"), fnRef("cache"), gGet(6), gGet(2), gGet(0))},
		},
	}

	// fn boot() -> memoized lazy runtime loader Promise
	fnBoot := &ir.Func{
		Name:    "boot",
		Targets: ir.TargetJS,
		Uses:    usesNav,
		Ret:     ir.TyAny,
		Body: []ir.Stmt{
			&ir.Return{
				Val: jsRaw(
					`$0||($0=($1.__gosx_boot||(_=>import(_)))($2||$1.__gosx_rt||"/gosx/rt.js").then(_=>_.default||_,_=>{$0=0;throw _}))`,
					gGet(5),
					gGet(1),
					&ir.Call{FuncName: "gattr", Args: []ir.Expr{gGet(4), &ir.ConstStr{Val: "runtime-url"}}, Ty: ir.TyAny},
				),
			},
		},
	}

	// fn run(el, task, fail) -> boots runtime and wraps commit in document.startViewTransition unless prefers-reduced-motion matches
	fnRun := &ir.Func{
		Name:    "run",
		Targets: ir.TargetJS,
		Uses:    usesNav,
		Params: []ir.Local{
			{ID: 0, Name: "el", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "task", Type: ir.TyAny, IsParam: true},
			{ID: 2, Name: "fail", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Return{
				Val: jsRaw(
					`$0.then(_=>$1?.closest?.($2)&&$3.startViewTransition&&!$4.matchMedia?.("(prefers-reduced-motion:reduce)")?.matches?$3.startViewTransition(()=>$5(_)):$5(_),$6||(_=>0))`,
					&ir.Call{FuncName: "boot", Ty: ir.TyAny},
					lGet(0),
					&ir.Call{FuncName: "sel", Args: []ir.Expr{&ir.ConstStr{Val: "view-transition"}}, Ty: ir.TyStr},
					gGet(2),
					gGet(1),
					lGet(1),
					lGet(2),
				),
			},
		},
	}

	// fn onClick(ev)
	fnOnClick := &ir.Func{
		Name:    "onClick",
		Targets: ir.TargetJS,
		Uses:    usesNav,
		Params:  []ir.Local{{ID: 0, Name: "ev", Type: ir.TyAny, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "a", Type: ir.TyAny},
			{ID: 2, Name: "h", Type: ir.TyStr},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{
				LocalID: 1,
				Val: jsRaw(
					`!($0.defaultPrevented||$0.button||$0.metaKey||$0.ctrlKey||$0.shiftKey||$0.altKey)&&$1`,
					lGet(0),
					&ir.Call{FuncName: "link", Args: []ir.Expr{&ir.HostGetProp{Obj: lGet(0), Prop: "target", Ty: ir.TyAny}}, Ty: ir.TyAny},
				),
			},
			&ir.If{
				Cond: jsRaw(`$0&&(!$1.hash||$1.pathname!=$2.pathname)`, lGet(1), gGet(6), gGet(3)),
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 2, Val: &ir.HostGetProp{Obj: gGet(6), Prop: "href", Ty: ir.TyStr}},
					&ir.Eval{Expr: &ir.HostCallMethod{Obj: lGet(0), Method: "preventDefault"}},
					&ir.Eval{Expr: &ir.Call{
						FuncName: "run",
						Args: []ir.Expr{
							lGet(1),
							jsRaw(`_=>_.navigate($0,$1,2)`, lGet(2), lGet(1)),
							jsRaw(`()=>{$0.href=$1}`, gGet(3), lGet(2)),
						},
						Ty: ir.TyAny,
					}},
				},
			},
		},
	}

	// fn onIntent(ev) — hover & focus prefetch
	fnOnIntent := &ir.Func{
		Name:    "onIntent",
		Targets: ir.TargetJS,
		Uses:    usesNav,
		Params:  []ir.Local{{ID: 0, Name: "ev", Type: ir.TyAny, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "a", Type: ir.TyAny},
			{ID: 2, Name: "h", Type: ir.TyStr},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{
				LocalID: 1,
				Val:     &ir.Call{FuncName: "link", Args: []ir.Expr{&ir.HostGetProp{Obj: lGet(0), Prop: "target", Ty: ir.TyAny}}, Ty: ir.TyAny},
			},
			&ir.If{
				Cond: jsRaw(
					`$0&&$1!="off"&&$1!="viewport"&&$1!="none"`,
					lGet(1),
					&ir.Call{FuncName: "gattr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "prefetch"}}, Ty: ir.TyAny},
				),
				Then: []ir.Stmt{
					&ir.Eval{Expr: &ir.Call{FuncName: "cache", Args: []ir.Expr{&ir.HostGetProp{Obj: gGet(6), Prop: "href", Ty: ir.TyStr}, lGet(1)}, Ty: ir.TyVoid}},
				},
			},
		},
	}

	// fn onSubmit(ev) — <form data-gosx-action> interception
	fnOnSubmit := &ir.Func{
		Name:    "onSubmit",
		Targets: ir.TargetJS,
		Uses:    usesNav,
		Params:  []ir.Local{{ID: 0, Name: "ev", Type: ir.TyAny, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "f", Type: ir.TyAny},
			{ID: 2, Name: "act", Type: ir.TyAny},
			{ID: 3, Name: "u", Type: ir.TyAny},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: &ir.HostGetProp{Obj: lGet(0), Prop: "target", Ty: ir.TyAny}},
			&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "gattr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "action"}}, Ty: ir.TyAny}},
			&ir.LocalSet{
				LocalID: 3,
				Val: jsRaw(
					`!$0.defaultPrevented&&$1!=null&&$2==null&&$3`,
					lGet(0),
					lGet(2),
					&ir.Call{FuncName: "gattr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "native"}}, Ty: ir.TyAny},
					&ir.Call{FuncName: "same", Args: []ir.Expr{jsRaw(`$0||$1.action`, lGet(2), lGet(1))}, Ty: ir.TyAny},
				),
			},
			&ir.If{
				Cond: lGet(3),
				Then: []ir.Stmt{
					&ir.Eval{Expr: &ir.HostCallMethod{Obj: lGet(0), Method: "preventDefault"}},
					&ir.Eval{Expr: &ir.Call{
						FuncName: "run",
						Args: []ir.Expr{
							lGet(1),
							jsRaw(`_=>_.submit($0.href,$1,$2,3)`, lGet(3), &ir.JSIntrinsic{Name: "js_new_form_data", Args: []ir.Expr{lGet(1), &ir.HostGetProp{Obj: lGet(0), Prop: "submitter", Ty: ir.TyAny}}, Ty: ir.TyAny}, lGet(1)),
							jsRaw(`()=>$0.submit?.()`, lGet(1)),
						},
						Ty: ir.TyAny,
					}},
				},
			},
		},
	}

	// fn on(evName, handler) -> doc.addEventListener(evName, handler)
	fnOn := &ir.Func{
		Name:    "on",
		Targets: ir.TargetJS,
		Params: []ir.Local{
			{ID: 0, Name: "k", Type: ir.TyStr, IsParam: true},
			{ID: 1, Name: "fn", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.HostCallMethod{Obj: gGet(2), Method: "addEventListener", Args: []ir.Expr{lGet(0), lGet(1)}, Ty: ir.TyAny}},
		},
	}

	// Entry __init
	fnInit := &ir.Func{
		Name:       "__init",
		ExportName: "__init",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesNav,
		Ret:        ir.TyVoid,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.HostGetProp{Obj: gGet(1), Prop: "__gosx_nav", Ty: ir.TyAny},
				Then: []ir.Stmt{&ir.Return{}},
			},
			&ir.GlobalSet{GlobalID: 4, Val: &ir.HostGetProp{Obj: gGet(2), Prop: "currentScript", Ty: ir.TyAny}},
			&ir.Eval{Expr: &ir.Call{FuncName: "on", Args: []ir.Expr{&ir.ConstStr{Val: "click"}, fnRef("onClick")}, Ty: ir.TyAny}},
			&ir.Eval{Expr: &ir.Call{FuncName: "on", Args: []ir.Expr{&ir.ConstStr{Val: "submit"}, fnRef("onSubmit")}, Ty: ir.TyAny}},
			&ir.Eval{Expr: &ir.Call{FuncName: "on", Args: []ir.Expr{&ir.ConstStr{Val: "mouseover"}, fnRef("onIntent")}, Ty: ir.TyAny}},
			&ir.Eval{Expr: &ir.Call{FuncName: "on", Args: []ir.Expr{&ir.ConstStr{Val: "focusin"}, fnRef("onIntent")}, Ty: ir.TyAny}},
			&ir.Eval{Expr: jsRaw(
				`$0.onpopstate=_e=>$1(0,_=>_.navigate($2.href,_e,2))`,
				gGet(1),
				fnRef("run"),
				gGet(3),
			)},
			&ir.Eval{Expr: &ir.Call{FuncName: "obs", Ty: ir.TyVoid}},
			&ir.Eval{Expr: jsRaw(
				`$0.__gosx_nav={boot:$1,prefetched:$2,go:$3,observe:$4}`,
				gGet(1),
				fnRef("boot"),
				gGet(7),
				fnRef("run"),
				fnRef("obs"),
			)},
		},
	}

	m.Funcs = []*ir.Func{
		fnDead,
		fnAttr,
		fnGattr,
		fnSel,
		fnSame,
		fnLink,
		fnCache,
		fnObs,
		fnBoot,
		fnRun,
		fnOnClick,
		fnOnIntent,
		fnOnSubmit,
		fnOn,
		fnInit,
	}
	return m
}

func fnRef(name string) ir.Expr {
	return &ir.JSIntrinsic{
		Name: "js_fn_ref",
		Args: []ir.Expr{&ir.Call{FuncName: name, Ty: ir.TyAny}},
		Ty:   ir.TyAny,
	}
}
