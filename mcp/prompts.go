package mcp

import "fmt"

func listPrompts() []PromptDef {
	return []PromptDef{
		{
			Name:        "write-verified-cell",
			Description: "Guide for authoring a zero-alloc, least-privilege Kuda Tier-1 cell program with @wire structs, arena memory, and formal verify blocks.",
			Arguments: []PromptArg{
				{Name: "purpose", Description: "Short description of what the cell computes", Required: true},
				{Name: "capabilities", Description: "Comma-separated Plan 9 uses paths (e.g. /fs/data:ro,/clock:ro)", Required: false},
			},
		},
		{
			Name:        "audit-capabilities",
			Description: "Audit Plan 9 uses capability rows, linear Fid lifetimes, and WebMCP/cell least-privilege boundaries across a Kuda file or project.",
			Arguments: []PromptArg{
				{Name: "target", Description: "Path to a .kd file or kuda.toml project", Required: true},
			},
		},
		{
			Name:        "build-kdm-page",
			Description: "Guide for authoring a zero-VDOM, zero-XSS Kuda Markup (.kdm) page with scoped <style>, <Slot />, <Link prefetch=\"hover\" transition>, and optional @island components.",
			Arguments: []PromptArg{
				{Name: "purpose", Description: "Short description of the page or interactive island", Required: true},
				{Name: "interactive", Description: "true to include an @island component with least-privilege /dom uses", Required: false},
			},
		},
	}
}

func getPrompt(name string, args map[string]string) (string, []PromptMessage, error) {
	switch name {
	case "write-verified-cell":
		purpose := args["purpose"]
		if purpose == "" {
			return "", nil, fmt.Errorf("prompt %q requires argument %q", name, "purpose")
		}
		caps := args["capabilities"]
		if caps == "" {
			caps = "none (pure computation)"
		}
		return "Author a verified zero-alloc Kuda Tier-1 cell",
			[]PromptMessage{
				{
					Role: "user",
					Content: ContentBlock{
						Type: "text",
						Text: fmt.Sprintf(
							"Write a Kuda (.kd) Tier-1 cell program for: %s\n"+
								"Least-privilege Plan 9 capabilities: %s\n"+
								"1. Declare exact @wire(size=N, align=A) structs and @assert_fact(allocates == none).\n"+
								"2. Keep scratch allocations inside lexical `arena` blocks and close every linear `Fid` cleanly.\n"+
								"3. Add a `verify` block covering invariants and crash/fault cases if /fs or /clock is used.\n"+
								"4. Confirm via `kuda_check`, `kuda_verify`, and `kuda_build` (target=\"c23\").",
							purpose, caps,
						),
					},
				},
			}, nil

	case "audit-capabilities":
		target := args["target"]
		if target == "" {
			return "", nil, fmt.Errorf("prompt %q requires argument %q", name, "target")
		}
		return "Audit Plan 9 capabilities and linear Fid safety",
			[]PromptMessage{
				{
					Role: "user",
					Content: ContentBlock{
						Type: "text",
						Text: fmt.Sprintf(
							"Audit capabilities for %s:\n"+
								"1. Run `kuda_check` to surface KD3xxx (linear Fid) and KD4xxx (capability escalation) diagnostics.\n"+
								"2. Run `kuda_explain` and `kuda_acid_inspect` on each public entrypoint to list minimal active `uses` rows.\n"+
								"3. Recommend narrowing overly broad prefixes (e.g. /fs:rw -> /fs/sub:ro) and verify with `kuda_verify`.",
							target,
						),
					},
				},
			}, nil

	case "build-kdm-page":
		purpose := args["purpose"]
		if purpose == "" {
			return "", nil, fmt.Errorf("prompt %q requires argument %q", name, "purpose")
		}
		interactive := args["interactive"]
		if interactive == "" {
			interactive = "false"
		}
		return "Author a zero-VDOM, zero-XSS Kuda Markup (.kdm) page",
			[]PromptMessage{
				{
					Role: "user",
					Content: ContentBlock{
						Type: "text",
						Text: fmt.Sprintf(
							"Build a Kuda Markup (.kdm) page for: %s (interactive=%s)\n"+
								"1. Keep static shells zero-JS using `component`, `<Slot />`, and `<Link href=\"...\" prefetch=\"hover\" transition>`.\n"+
								"2. Co-locate hash-scoped CSS inside `<style>` (no raw `@import`, `javascript:`, or `expression(`; pass KD6005).\n"+
								"3. Use typed `@click={handler}` / `@input={handler}` / `@submit={handler}` bindings — NEVER raw `onclick=\"...\"` (KD6001) or `<script>` tags (KD6002).\n"+
								"4. For interactive state (when interactive=\"true\"), declare `@island component Name(...) uses /dom/<id>:rw { signal ..., derived ..., func ... }` with explicit `key={...}` on `@for` loops (KD6004).\n"+
								"5. Add formal component specs inside `@island` (`@invariant(...)`, `@eventually(...)`, `@fair(handler)`, `@requires(...)`, `@ensures(... old(...))`) to guarantee DAG acyclicity (KD6007), safety, and stuck-spinner freedom (KD6008).\n"+
								"6. Format with `kuda_fmt` (filename=\"page.kdm\"), check with `kuda_kdm_check`, prove with `kuda_kdm_verify` (bind_wasm=true), and compile via `kuda_kdm_build` checking `client_wasm_bytes` (0 for static, <2 KiB for islands) and Nonce CSP + SRI sha384.",
							purpose, interactive,
						),
					},
				},
			}, nil

	default:
		return "", nil, fmt.Errorf("unknown prompt: %q", name)
	}
}
