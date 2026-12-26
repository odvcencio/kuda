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
	// 0: PFX, 1: win, 2: doc, 3: loc, 4: cs, 5: loading, 6: hit, 7: seen
	m.Globals = []*ir.Global{
		{ID: 0, Name: "PFX", Type: ir.TyStr, Targets: ir.TargetJS, InitStr: "data-gosx-"},
		{ID: 1, Name: "win", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "window"},
		{ID: 2, Name: "doc", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "document"},
		{ID: 3, Name: "loc", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "location"},
		{ID: 4, Name: "cs", Type: ir.TyAny, Targets: ir.TargetJS},
		{ID: 5, Name: "loading", Type: ir.TyAny, Targets: ir.TargetJS},
		{ID: 6, Name: "hit", Type: ir.TyAny, Targets: ir.TargetJS},
		{ID: 7, Name: "seen", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: "{}"},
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

	// fn gattr(el, sfx) -> el?.getAttribute?.(PFX + sfx)
	fnGattr := &ir.Func{
		Name:    "gattr",
		Targets: ir.TargetJS,
		Params: []ir.Local{
			{ID: 0, Name: "el", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "sfx", Type: ir.TyStr, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Return{Val: jsRaw("$0?.getAttribute?.($1+$2)", lGet(0), gGet(0), lGet(1))},
		},
	}

	// fn sel(sfx) -> "[" + PFX + sfx + "]"
	fnSel := &ir.Func{
		Name:    "sel",
		Targets: ir.TargetJS,
		Params:  []ir.Local{{ID: 0, Name: "sfx", Type: ir.TyStr, IsParam: true}},
		Ret:     ir.TyStr,
		Body: []ir.Stmt{
			&ir.Return{Val: jsRaw(`"["+$0+$1+"]"`, gGet(0), lGet(0))},
		},
	}

	// fn same(href) -> same-origin http/https URL or falsy
	fnSame := &ir.Func{
		Name:    "same",
		Targets: ir.TargetJS,
		Params:  []ir.Local{{ID: 0, Name: "href", Type: ir.TyAny, IsParam: true}},
		Ret:     ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(`try{let _=$0&&new URL($0,$1.href);return _&&_.origin===$1.origin&&_.protocol[0]==="h"&&_}catch{}`, lGet(0), gGet(3))},
		},
	}

	// fn link(n) -> matched <a data-gosx-link> anchor (caching parsed URL into global `hit`)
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
				Val:     jsRaw(`$0?.closest?.("a"+$1)`, lGet(0), &ir.Call{FuncName: "sel", Args: []ir.Expr{&ir.ConstStr{Val: "link"}}, Ty: ir.TyStr}),
			},
			&ir.LocalSet{
				LocalID: 2,
				Val:     jsRaw(`$0&&$0.getAttribute("href")`, lGet(1)),
			},
			&ir.Return{
				Val: jsRaw(
					`$0&&$0[0]!=="#"&&!$1.target&&$1.getAttribute("download")==null&&$2==null&&($3=$4)&&$1`,
					lGet(2),
					lGet(1),
					&ir.Call{FuncName: "gattr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "native"}}, Ty: ir.TyAny},
					gGet(6),
					&ir.Call{FuncName: "same", Args: []ir.Expr{lGet(2)}, Ty: ir.TyAny},
				),
			},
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

	// fn run(el, task, fail) -> boots runtime and wraps commit in document.startViewTransition when data-gosx-view-transition is active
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
					`$0.then(_=>$1?.closest?.($2)&&$3.startViewTransition?$3.startViewTransition(()=>$4(_)):$4(_),$5||(()=>{}))`,
					&ir.Call{FuncName: "boot", Ty: ir.TyAny},
					lGet(0),
					&ir.Call{FuncName: "sel", Args: []ir.Expr{&ir.ConstStr{Val: "view-transition"}}, Ty: ir.TyStr},
					gGet(2),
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
				Cond: jsRaw(`$0&&(!$1.hash||$1.pathname!==$2.pathname)`, lGet(1), gGet(6), gGet(3)),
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
					`$0&&$1!=="off"&&!$2[$3.href]`,
					lGet(1),
					&ir.Call{FuncName: "gattr", Args: []ir.Expr{lGet(1), &ir.ConstStr{Val: "prefetch"}}, Ty: ir.TyAny},
					gGet(7),
					gGet(6),
				),
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 2, Val: &ir.HostGetProp{Obj: gGet(6), Prop: "href", Ty: ir.TyStr}},
					&ir.Eval{Expr: jsRaw(`$0[$1]=1`, gGet(7), lGet(2))},
					&ir.Eval{Expr: jsRaw(`$0(0,_=>_.prefetch?.($1,$2,1))`, fnRef("run"), lGet(2), lGet(1))},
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
			{ID: 4, Name: "fd", Type: ir.TyAny},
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
					&ir.LocalSet{
						LocalID: 4,
						Val:     &ir.JSIntrinsic{Name: "js_new_form_data", Args: []ir.Expr{lGet(1), &ir.HostGetProp{Obj: lGet(0), Prop: "submitter", Ty: ir.TyAny}}, Ty: ir.TyAny},
					},
					&ir.Eval{Expr: &ir.Call{
						FuncName: "run",
						Args: []ir.Expr{
							lGet(1),
							jsRaw(`_=>_.submit($0.href,$1,$2,3)`, lGet(3), lGet(4), lGet(1)),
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
				`$0.onpopstate=_2=>$1(0,_=>_.navigate($2.href,_2,2))`,
				gGet(1),
				fnRef("run"),
				gGet(3),
			)},
			&ir.Eval{Expr: jsRaw(
				`$0.__gosx_nav={boot:$1,prefetched:$2,go:$3}`,
				gGet(1),
				fnRef("boot"),
				gGet(7),
				fnRef("run"),
			)},
		},
	}

	m.Funcs = []*ir.Func{
		fnDead,
		fnGattr,
		fnSel,
		fnSame,
		fnLink,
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
