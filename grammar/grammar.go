// Package grammar defines the GLR=0 gotreesitter/grammargen grammar for Kuda (.kd)
// and embeds the compiled binary parse table (`kuda.bin`) along with highlight
// and tag queries.
package grammar

import (
	gg "github.com/odvcencio/gotreesitter/grammargen"
)

const LanguageName = "kuda"

// Grammar constructs the canonical GLR=0 grammargen Grammar for Kuda (.kd).
func Grammar() *gg.Grammar {
	g := gg.NewGrammar(LanguageName)
	g.TableBuilder = gg.TableBuilderTreeSitter

	// Left-recursive comma-separated list helpers guarantee strictly GLR=0
	// (0 multi-action parse entries) while keeping CST children flat because
	// the helper rule starts with `_`.
	commaSep1 := func(name string, elem *gg.Rule) *gg.Rule {
		g.Define(name, gg.Choice(
			elem,
			gg.Seq(gg.Sym(name), gg.Str(","), elem),
		))
		return gg.Sym(name)
	}
	commaSep := func(name string, elem *gg.Rule) *gg.Rule {
		return gg.Optional(commaSep1(name, elem))
	}
	commaSepTrail := func(name string, elem *gg.Rule) *gg.Rule {
		return gg.Optional(gg.Seq(commaSep1(name, elem), gg.Optional(gg.Str(","))))
	}
	commaSep1Trail := func(name string, elem *gg.Rule) *gg.Rule {
		return gg.Seq(commaSep1(name, elem), gg.Optional(gg.Str(",")))
	}
	_ = commaSep

	// Start rule (left-recursive hidden list for strictly GLR=0)
	g.Define("source_file", gg.Optional(gg.Sym("_top_items")))
	g.Define("_top_items", gg.Choice(
		gg.Sym("_top_item"),
		gg.Seq(gg.Sym("_top_items"), gg.Sym("_top_item")),
	))

	// Extras: whitespace (skipped) and visible comments (// and /* ... */)
	g.SetExtras(
		gg.Pat(`\s+`),
		gg.Sym("comment"),
	)
	g.SetWord("identifier")

	g.Define("comment", gg.Token(gg.Choice(
		gg.Seq(gg.Str("//"), gg.Pat(`[^\n]*`)),
		gg.Seq(gg.Str("/*"), gg.Pat(`[^*]*\*+([^/*][^*]*\*+)*`), gg.Str("/")),
	)))

	// Top-level items
	g.Define("_top_item", gg.Choice(
		gg.Sym("pkg_decl"),
		gg.Sym("import_decl"),
		gg.Sym("annotated_item"),
	))

	// pkg foo.bar (also accepts module foo.bar)
	g.Define("pkg_decl", gg.Seq(
		gg.Choice(gg.Str("pkg"), gg.Str("module")),
		gg.Field("name", gg.Sym("_path")),
		gg.Optional(gg.Str(";")),
	))

	// import foo.bar, import foo.bar.{a, b}, import "path" as alias, import ( ... )
	g.Define("import_decl", gg.Choice(
		gg.Seq(gg.Str("import"), gg.Sym("import_spec")),
		gg.Seq(
			gg.Str("import"),
			gg.Str("("),
			gg.Optional(gg.Sym("_import_specs")),
			gg.Str(")"),
			gg.Optional(gg.Str(";")),
		),
	))

	g.Define("_import_specs", gg.Choice(
		gg.Sym("import_spec"),
		gg.Seq(gg.Sym("_import_specs"), gg.Sym("import_spec")),
	))

	g.Define("import_spec", gg.Seq(
		gg.Choice(
			gg.Field("path", gg.Sym("string_literal")),
			gg.Field("path", gg.Sym("import_path")),
		),
		gg.Optional(gg.Seq(gg.Str("as"), gg.Field("alias", gg.Sym("identifier")))),
		gg.Optional(gg.Str(";")),
	))

	g.Define("import_path", gg.Seq(
		gg.Sym("identifier"),
		gg.Optional(gg.Sym("_import_tail")),
	))

	g.Define("_import_tail", gg.Choice(
		gg.Seq(gg.Str("."), gg.Sym("identifier"), gg.Optional(gg.Sym("_import_tail"))),
		gg.Seq(gg.Str(".{"), commaSep1Trail("_import_names", gg.Sym("identifier")), gg.Str("}")),
	))

	// Factored attributes for strictly GLR=0 top-level declarations (Go-style capitalization exports)
	g.Define("annotated_item", gg.Seq(
		gg.Optional(gg.Sym("_attr_list")),
		gg.Field("decl", gg.Choice(
			gg.Sym("fn_decl"),
			gg.Sym("struct_decl"),
			gg.Sym("enum_decl"),
			gg.Sym("trait_decl"),
			gg.Sym("impl_decl"),
			gg.Sym("cap_decl"),
			gg.Sym("capability_decl"),
			gg.Sym("const_decl"),
			gg.Sym("global_decl"),
			gg.Sym("type_alias_decl"),
			gg.Sym("extern_decl"),
			gg.Sym("verify_decl"),
			gg.Sym("test_decl"),
			gg.Sym("bench_decl"),
			gg.Sym("suite_decl"),
			gg.Sym("table_decl"),
			gg.Sym("property_decl"),
		)),
	))

	g.Define("_attr_list", gg.Choice(
		gg.Sym("attribute"),
		gg.Seq(gg.Sym("_attr_list"), gg.Sym("attribute")),
	))

	// Attributes: @wire(size=24, align=4), @repr(c), @target(c23, wasm32, js, gopkg), @derive(Eq, Wire)
	g.Define("attribute", gg.Seq(
		gg.Str("@"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Seq(
			gg.Str("("),
			commaSepTrail("_attr_args", gg.Sym("attr_arg")),
			gg.Str(")"),
		)),
	))

	g.Define("attr_arg", gg.Choice(
		gg.Seq(
			gg.Field("key", gg.Sym("identifier")),
			gg.Field("op", gg.Choice(
				gg.Str("="), gg.Str("=="), gg.Str("!="),
				gg.Str("<="), gg.Str("<"), gg.Str(">="), gg.Str(">"),
			)),
			gg.Field("value", gg.Choice(
				gg.Sym("identifier"),
				gg.Sym("_literal"),
				gg.Sym("cap_path"),
			)),
		),
		gg.Sym("attr_unit_expr"),
		gg.Sym("identifier"),
		gg.Sym("_literal"),
		gg.Sym("cap_path"),
	))

	// Unquoted unit expressions inside attributes, e.g. @unit(m/s) or @unit(kg*m/s^2)
	g.Define("attr_unit_expr", gg.PrecLeft(1, gg.Choice(
		gg.Seq(gg.Sym("identifier"), gg.Choice(gg.Str("/"), gg.Str("*"), gg.Str("^")), gg.Choice(gg.Sym("identifier"), gg.Sym("int_literal"))),
		gg.Seq(gg.Sym("attr_unit_expr"), gg.Choice(gg.Str("/"), gg.Str("*"), gg.Str("^")), gg.Choice(gg.Sym("identifier"), gg.Sym("int_literal"))),
	)))

	g.Define("type_params", gg.Seq(
		gg.Str("<"),
		commaSep1("_type_param_list", gg.Sym("type_param")),
		gg.Str(">"),
	))

	g.Define("type_param", gg.Choice(
		gg.Seq(
			gg.Str("const"),
			gg.Field("name", gg.Sym("identifier")),
			gg.Str(":"),
			gg.Field("const_type", gg.Sym("_non_err_type")),
		),
		gg.Seq(
			gg.Field("name", gg.Sym("identifier")),
			gg.Optional(gg.Seq(
				gg.Str(":"),
				gg.Field("bounds", gg.Sym("_trait_bounds")),
			)),
		),
	))

	g.Define("_trait_bounds", gg.Choice(
		gg.Sym("_path"),
		gg.Seq(gg.Sym("_trait_bounds"), gg.Str("+"), gg.Sym("_path")),
	))

	// const NAME: Type = expr; | const NAME = expr; | const ( ... )
	g.Define("const_decl", gg.Choice(
		gg.Seq(gg.Str("const"), gg.Sym("const_spec")),
		gg.Seq(
			gg.Str("const"),
			gg.Str("("),
			gg.Optional(gg.Sym("_const_specs")),
			gg.Str(")"),
			gg.Optional(gg.Str(";")),
		),
	))

	g.Define("_const_specs", gg.Choice(
		gg.Sym("const_spec"),
		gg.Seq(gg.Sym("_const_specs"), gg.Sym("const_spec")),
	))

	g.Define("const_spec", gg.Seq(
		gg.Field("name", gg.Sym("identifier")),
		gg.Choice(
			gg.Seq(gg.Str(":"), gg.Field("type", gg.Sym("_type")), gg.Str("="), gg.Field("value", gg.Sym("_expr"))),
			gg.Seq(gg.Str("="), gg.Field("value", gg.Sym("_expr"))),
		),
		gg.Str(";"),
	))

	// var NAME: Type [= expr]; | var NAME = expr; | var ( ... ) (module-level global; zero-init when omitted)
	g.Define("global_decl", gg.Choice(
		gg.Seq(gg.Str("var"), gg.Sym("var_spec")),
		gg.Seq(
			gg.Str("var"),
			gg.Str("("),
			gg.Optional(gg.Sym("_var_specs")),
			gg.Str(")"),
			gg.Optional(gg.Str(";")),
		),
	))

	g.Define("_var_specs", gg.Choice(
		gg.Sym("var_spec"),
		gg.Seq(gg.Sym("_var_specs"), gg.Sym("var_spec")),
	))

	g.Define("var_spec", gg.Seq(
		gg.Field("name", gg.Sym("_var_ident")),
		gg.Choice(
			gg.Seq(
				gg.Str(":"),
				gg.Field("type", gg.Sym("_type")),
				gg.Optional(gg.Seq(gg.Str("="), gg.Field("value", gg.Sym("_expr")))),
			),
			gg.Seq(
				gg.Str("="),
				gg.Field("value", gg.Sym("_expr")),
			),
		),
		gg.Str(";"),
	))

	// type Alias<T> = Type;
	g.Define("type_alias_decl", gg.Seq(
		gg.Str("type"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Field("type_params", gg.Sym("type_params"))),
		gg.Str("="),
		gg.Field("type", gg.Sym("_type")),
		gg.Str(";"),
	))

	// Plan 9 typed capability interface: capability ReadSamples { read(dst: []mut u8) -> !usize }
	g.Define("capability_decl", gg.Seq(
		gg.Str("capability"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Str("{"),
		gg.Optional(gg.Seq(
			gg.Sym("_cap_methods"),
			gg.Optional(gg.Str(";")),
		)),
		gg.Str("}"),
	))

	g.Define("_cap_methods", gg.Choice(
		gg.Sym("cap_method"),
		gg.Seq(gg.Sym("_cap_methods"), gg.Str(";"), gg.Sym("cap_method")),
	))

	g.Define("cap_method", gg.Seq(
		gg.Field("name", gg.Sym("identifier")),
		gg.Field("params", gg.Sym("param_list")),
		gg.Str("->"),
		gg.Field("return_type", gg.Sym("_type")),
	))

	// Plan 9 typed capability schema: cap ClockTree at "/clock" { file "mono": ro Duration, }
	g.Define("cap_decl", gg.Seq(
		gg.Str("cap"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Seq(gg.Str("at"), gg.Field("mount_path", gg.Sym("string_literal")))),
		gg.Str("{"),
		gg.Optional(gg.Sym("_cap_entries")),
		gg.Str("}"),
	))

	g.Define("_cap_entries", gg.Choice(
		gg.Seq(gg.Sym("cap_entry"), gg.Optional(gg.Choice(gg.Str(","), gg.Str(";")))),
		gg.Seq(gg.Sym("_cap_entries"), gg.Sym("cap_entry"), gg.Optional(gg.Choice(gg.Str(","), gg.Str(";")))),
	))

	g.Define("cap_entry", gg.Seq(
		gg.Field("kind", gg.Choice(gg.Str("file"), gg.Str("dir"))),
		gg.Field("name", gg.Choice(gg.Sym("string_literal"), gg.Sym("identifier"))),
		gg.Str(":"),
		gg.Optional(gg.Field("mode", gg.Sym("cap_mode"))),
		gg.Field("type", gg.Sym("_type")),
	))

	// uses /fs/journal:rw, /clock:ro
	g.Define("uses_clause", gg.Seq(
		gg.Str("uses"),
		commaSep1("_uses_list", gg.Sym("uses_entry")),
	))

	g.Define("uses_entry", gg.Seq(
		gg.Field("path", gg.Sym("cap_path")),
		gg.Optional(gg.Seq(gg.Str(":"), gg.Field("mode", gg.Sym("cap_mode")))),
	))

	g.Define("cap_mode", gg.Choice(
		gg.Str("ro"),
		gg.Str("wo"),
		gg.Str("rw"),
		gg.Str("ctl"),
		gg.Str("stat"),
		gg.Str("exec"),
		gg.Str("none"),
	))

	// Struct declarations (with optional `linear` modifier)
	g.Define("struct_decl", gg.Seq(
		gg.Optional(gg.Field("linear", gg.Str("linear"))),
		gg.Str("struct"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Field("type_params", gg.Sym("type_params"))),
		gg.Str("{"),
		gg.Optional(gg.Sym("_field_list")),
		gg.Str("}"),
	))

	g.Define("_field_list", gg.Choice(
		gg.Seq(gg.Sym("field_decl"), gg.Optional(gg.Str(","))),
		gg.Seq(gg.Sym("_field_list"), gg.Sym("field_decl"), gg.Optional(gg.Str(","))),
	))

	g.Define("field_decl", gg.Seq(
		gg.Optional(gg.Sym("_attr_list")),
		gg.Field("name", gg.Sym("identifier")),
		gg.Str(":"),
		gg.Field("type", gg.Sym("_type")),
		gg.Optional(gg.Seq(gg.Str("="), gg.Field("default", gg.Sym("_non_block_expr")))),
	))

	// Enum declarations (optional `linear`, unit, explicit discriminant `= N` or `(N)`, tuple `(T...)`, record `{...}`)
	g.Define("enum_decl", gg.Seq(
		gg.Optional(gg.Field("linear", gg.Str("linear"))),
		gg.Str("enum"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Field("type_params", gg.Sym("type_params"))),
		gg.Optional(gg.Seq(gg.Str(":"), gg.Field("repr", gg.Sym("primitive_type")))),
		gg.Str("{"),
		gg.Optional(gg.Sym("_variant_list")),
		gg.Str("}"),
	))

	// Trait and impl declarations (zero-orphan lexical dispatch + concrete @specialize)
	g.Define("trait_decl", gg.Seq(
		gg.Str("trait"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Field("type_params", gg.Sym("type_params"))),
		gg.Optional(gg.Seq(gg.Str(":"), gg.Field("bounds", gg.Sym("_trait_bounds")))),
		gg.Str("{"),
		gg.Optional(gg.Sym("_trait_items")),
		gg.Str("}"),
	))

	g.Define("_trait_items", gg.Choice(
		gg.Sym("trait_method"),
		gg.Seq(gg.Sym("_trait_items"), gg.Sym("trait_method")),
	))

	g.Define("trait_method", gg.Seq(
		gg.Optional(gg.Sym("_attr_list")),
		gg.Field("decl", gg.Sym("fn_decl")),
	))

	g.Define("impl_decl", gg.Seq(
		gg.Str("impl"),
		gg.Optional(gg.Field("type_params", gg.Sym("type_params"))),
		gg.Field("trait", gg.Sym("_non_err_type")),
		gg.Optional(gg.Seq(gg.Str("for"), gg.Field("target", gg.Sym("_non_err_type")))),
		gg.Str("{"),
		gg.Optional(gg.Sym("_impl_items")),
		gg.Str("}"),
	))

	g.Define("_impl_items", gg.Choice(
		gg.Sym("impl_method"),
		gg.Seq(gg.Sym("_impl_items"), gg.Sym("impl_method")),
	))

	g.Define("impl_method", gg.Seq(
		gg.Optional(gg.Sym("_attr_list")),
		gg.Field("decl", gg.Sym("fn_decl")),
	))

	g.Define("_variant_list", gg.Choice(
		gg.Seq(gg.Sym("enum_variant"), gg.Optional(gg.Str(","))),
		gg.Seq(gg.Sym("_variant_list"), gg.Sym("enum_variant"), gg.Optional(gg.Str(","))),
	))

	g.Define("enum_variant", gg.Seq(
		gg.Optional(gg.Sym("_attr_list")),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Choice(
			gg.Seq(gg.Str("("), gg.Field("discriminant", gg.Sym("int_literal")), gg.Str(")")),
			gg.Seq(gg.Str("("), commaSep1("_variant_types", gg.Sym("_type")), gg.Str(")")),
			gg.Seq(gg.Str("{"), gg.Optional(gg.Sym("_field_list")), gg.Str("}")),
			gg.Seq(gg.Str("="), gg.Field("discriminant", gg.Sym("_non_block_expr"))),
		)),
	))

	// Functions, externs, verify, and test declarations
	g.Define("param_list", gg.Seq(
		gg.Str("("),
		commaSepTrail("_params", gg.Sym("param")),
		gg.Str(")"),
	))

	g.Define("param", gg.Seq(
		gg.Optional(gg.Field("mutable", gg.Str("mut"))),
		gg.Field("name", gg.Sym("identifier")),
		gg.Str(":"),
		gg.Field("type", gg.Sym("_type")),
	))

	g.Define("fn_decl", gg.Seq(
		gg.Str("func"),
		gg.Optional(gg.Seq(
			gg.Str("("),
			gg.Field("receiver", gg.Sym("param")),
			gg.Str(")"),
		)),
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Field("type_params", gg.Sym("type_params"))),
		gg.Field("params", gg.Sym("param_list")),
		gg.Optional(gg.Choice(
			gg.Seq(gg.Str("->"), gg.Field("return_type", gg.Sym("_type"))),
			gg.Field("fallible", gg.Str("!")),
		)),
		gg.Optional(gg.Field("uses", gg.Sym("uses_clause"))),
		gg.Choice(
			gg.Field("body", gg.Sym("block")),
			gg.Str(";"),
		),
	))

	g.Define("extern_decl", gg.Seq(
		gg.Str("extern"),
		gg.Optional(gg.Field("abi", gg.Sym("string_literal"))),
		gg.Str("func"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Field("params", gg.Sym("param_list")),
		gg.Optional(gg.Seq(gg.Str("->"), gg.Field("return_type", gg.Sym("_type")))),
		gg.Optional(gg.Field("uses", gg.Sym("uses_clause"))),
		gg.Str(";"),
	))

	g.Define("verify_decl", gg.Seq(
		gg.Str("verify"),
		gg.Field("name", gg.Choice(gg.Sym("string_literal"), gg.Sym("identifier"))),
		gg.Optional(gg.Field("params", gg.Sym("param_list"))),
		gg.Optional(gg.Field("uses", gg.Sym("uses_clause"))),
		gg.Field("body", gg.Sym("test_block")),
	))

	g.Define("bench_decl", gg.Seq(
		gg.Str("bench"),
		gg.Field("name", gg.Sym("string_literal")),
		gg.Optional(gg.Field("params", gg.Sym("param_list"))),
		gg.Optional(gg.Field("uses", gg.Sym("uses_clause"))),
		gg.Field("body", gg.Sym("block")),
	))

	g.Define("test_decl", gg.Seq(
		gg.Str("test"),
		gg.Field("name", gg.Choice(gg.Sym("string_literal"), gg.Sym("identifier"))),
		gg.Optional(gg.Field("uses", gg.Sym("uses_clause"))),
		gg.Field("body", gg.Sym("test_block")),
	))

	description := gg.Field("name", gg.Sym("string_literal"))
	uses := gg.Optional(gg.Field("uses", gg.Sym("uses_clause")))
	g.Define("suite_decl", gg.Seq(
		gg.Field("tier", gg.Choice(gg.Str("unit"), gg.Str("integration"), gg.Str("e2e"))),
		description, uses, gg.Field("body", gg.Sym("suite_body")),
	))
	g.Define("scenario_decl", gg.Seq(
		gg.Optional(gg.Sym("_attr_list")),
		gg.Field("kind", gg.Choice(gg.Str("given"), gg.Str("when"), gg.Str("then"))),
		description, gg.Field("body", gg.Sym("suite_body")),
	))
	g.Define("hook_decl", gg.Seq(
		gg.Field("timing", gg.Choice(gg.Str("before"), gg.Str("after"))),
		gg.Field("scope", gg.Choice(gg.Str("each"), gg.Str("all"))),
		gg.Field("body", gg.Sym("test_block")),
	))
	g.Define("table_decl", gg.Seq(
		gg.Str("table"), description, gg.Str("["),
		commaSepTrail("_table_rows", gg.Sym("table_row")), gg.Str("]"),
		gg.Str("|"), gg.Field("row", gg.Sym("identifier")), gg.Str("|"),
		gg.Field("body", gg.Sym("test_block")),
	))
	g.Define("property_decl", gg.Seq(
		gg.Str("property"), description, gg.Field("params", gg.Sym("param_list")),
		uses, gg.Field("body", gg.Sym("test_block")),
	))

	// Keep assertion heads out of ordinary function bodies.
	g.Define("_test_member", gg.Choice(gg.Sym("_stmt"), gg.Sym("assertion_stmt")))
	g.Define("_suite_member", gg.Choice(gg.Sym("_test_member"), gg.Sym("scenario_decl"), gg.Sym("hook_decl")))
	for _, body := range []struct{ name, member string }{
		{"test_block", "_test_member"}, {"suite_body", "_suite_member"},
	} {
		list := body.member + "_list"
		g.Define(list, gg.Choice(gg.Sym(body.member), gg.Seq(gg.Sym(list), gg.Sym(body.member))))
		g.Define(body.name, gg.Seq(gg.Str("{"), gg.Optional(gg.Sym(list)),
			gg.Optional(gg.Field("tail", gg.Sym("_non_block_expr"))), gg.Str("}")))
	}
	// In test bodies, prefer an assertion when the operand starts with e.g. "(".
	g.Define("assertion_stmt", gg.Prec(1, gg.Seq(
		gg.Field("kind", gg.Choice(gg.Str("expect"), gg.Str("reject"))),
		gg.Field("expr", gg.Sym("_expr")), gg.Optional(gg.Sym("assertion_tail")), gg.Str(";"),
	)))
	g.Define("assertion_tail", gg.Seq(gg.Str("matches"), gg.Choice(
		gg.Field("pattern", gg.Sym("row_pattern")), gg.Field("matcher", gg.Sym("call_expr")),
	)))
	fields := commaSep1Trail("_row_fields", gg.Sym("field_init"))
	g.Define("row_pattern", gg.Seq(gg.Str("{"), fields, gg.Str("}")))
	g.Define("table_row", gg.Seq(gg.Str("{"), fields, gg.Str("}")))

	// Types
	g.Define("_type", gg.Choice(
		gg.Sym("_non_err_type"),
		gg.Sym("error_union_type"),
	))

	g.Define("_non_err_type", gg.Choice(
		gg.Sym("_cast_type"),
		gg.Sym("ref_type"),
		gg.Sym("optional_type"),
		gg.Sym("error_type"),
		gg.Sym("generic_type"),
		gg.Sym("tuple_type"),
	))

	g.Define("tuple_type", gg.Seq(
		gg.Str("("),
		gg.Field("first", gg.Sym("_type")),
		gg.Str(","),
		commaSep1("_tuple_types", gg.Sym("_type")),
		gg.Str(")"),
	))

	g.Define("_cast_type", gg.Choice(
		gg.Sym("primitive_type"),
		gg.Sym("pointer_type"),
		gg.Sym("slice_type"),
		gg.Sym("array_type"),
		gg.Sym("chan_type"),
		gg.Sym("type_identifier"),
	))

	g.Define("primitive_type", gg.Choice(
		gg.Str("void"), gg.Str("bool"),
		gg.Str("u8"), gg.Str("u16"), gg.Str("u32"), gg.Str("u64"), gg.Str("u128"), gg.Str("usize"),
		gg.Str("i8"), gg.Str("i16"), gg.Str("i32"), gg.Str("i64"), gg.Str("i128"), gg.Str("isize"),
		gg.Str("f32"), gg.Str("f64"),
		gg.Str("u16le"), gg.Str("u32le"), gg.Str("u64le"),
		gg.Str("i16le"), gg.Str("i32le"), gg.Str("i64le"),
		gg.Str("u16be"), gg.Str("u32be"), gg.Str("u64be"),
		gg.Str("i16be"), gg.Str("i32be"), gg.Str("i64be"),
		gg.Str("str"), gg.Str("any"),
		gg.Str("Duration"), gg.Str("Bytes"), gg.Str("Money"),
		gg.Str("vec4f"), gg.Str("vec4i"), gg.Str("vec16u8"), gg.Str("mat4f"),
		gg.Str("Fid"), gg.Str("Arena"),
	))

	g.Define("pointer_type", gg.Seq(
		gg.Str("*"),
		gg.Optional(gg.Field("mutable", gg.Str("mut"))),
		gg.Field("elem", gg.Sym("_cast_type")),
	))

	g.Define("ref_type", gg.Seq(
		gg.Str("&"),
		gg.Optional(gg.Field("mutable", gg.Str("mut"))),
		gg.Field("elem", gg.Sym("_non_err_type")),
	))

	g.Define("optional_type", gg.Seq(
		gg.Str("?"),
		gg.Field("elem", gg.Sym("_non_err_type")),
	))

	g.Define("error_type", gg.Seq(
		gg.Str("!"),
		gg.Field("elem", gg.Sym("_non_err_type")),
	))

	g.Define("error_union_type", gg.PrecLeft(1, gg.Seq(
		gg.Field("ok", gg.Sym("_non_err_type")),
		gg.Str("!"),
		gg.Field("err", gg.Choice(
			gg.Seq(gg.Str("("), gg.Sym("_err_union_types"), gg.Str(")")),
			gg.Sym("_non_err_type"),
		)),
	)))

	g.Define("_err_union_types", gg.Choice(
		gg.Sym("_non_err_type"),
		gg.Seq(gg.Sym("_err_union_types"), gg.Str("|"), gg.Sym("_non_err_type")),
	))

	g.Define("slice_type", gg.Seq(
		gg.Str("["),
		gg.Str("]"),
		gg.Optional(gg.Field("mutable", gg.Str("mut"))),
		gg.Field("elem", gg.Sym("_non_err_type")),
	))

	g.Define("_dim_sum", gg.Choice(
		gg.Sym("_dim_product"),
		gg.Sym("dim_sum_expr"),
	))

	g.Define("dim_sum_expr", gg.Seq(
		gg.Field("left", gg.Sym("_dim_sum")),
		gg.Field("op", gg.Choice(gg.Str("+"), gg.Str("-"))),
		gg.Field("right", gg.Sym("_dim_product")),
	))

	g.Define("_dim_product", gg.Choice(
		gg.Sym("_dim_atom"),
		gg.Sym("dim_prod_expr"),
	))

	g.Define("dim_prod_expr", gg.Seq(
		gg.Field("left", gg.Sym("_dim_product")),
		gg.Field("op", gg.Choice(gg.Str("*"), gg.Str("/"), gg.Str("%"))),
		gg.Field("right", gg.Sym("_dim_atom")),
	))

	g.Define("_dim_atom", gg.Choice(
		gg.Sym("int_literal"),
		gg.Sym("identifier"),
		gg.Sym("dim_paren_expr"),
	))

	g.Define("dim_paren_expr", gg.Seq(
		gg.Str("("),
		gg.Field("inner", gg.Sym("_dim_sum")),
		gg.Str(")"),
	))

	g.Define("array_type", gg.Seq(
		gg.Str("["),
		gg.Field("length", gg.Sym("_dim_sum")),
		gg.Str("]"),
		gg.Field("elem", gg.Sym("_non_err_type")),
	))

	g.Define("chan_type", gg.Seq(
		gg.Str("chan"),
		gg.Str("<"),
		gg.Field("elem", gg.Sym("_type")),
		gg.Str(">"),
	))

	g.Define("type_identifier", gg.Sym("_path"))

	g.Define("generic_type", gg.Prec(1, gg.Seq(
		gg.Field("base", gg.Sym("_path")),
		gg.Str("<"),
		commaSep1("_generic_args", gg.Sym("_generic_arg")),
		gg.Str(">"),
	)))

	g.Define("const_expr_arg", gg.Seq(
		gg.Str("{"),
		gg.Field("expr", gg.Sym("_dim_sum")),
		gg.Str("}"),
	))

	g.Define("_generic_arg", gg.Choice(
		gg.Sym("_type"),
		gg.Sym("int_literal"),
		gg.Sym("const_expr_arg"),
	))

	// Blocks & Statements (left-recursive _stmt_list + optional tail expression, strictly GLR=0)
	g.Define("block", gg.Choice(
		gg.Seq(gg.Str("{"), gg.Str("}")),
		gg.Seq(gg.Str("{"), gg.Field("tail", gg.Sym("_non_block_expr")), gg.Str("}")),
		gg.Seq(gg.Str("{"), gg.Sym("_stmt_list"), gg.Str("}")),
		gg.Seq(gg.Str("{"), gg.Sym("_stmt_list"), gg.Field("tail", gg.Sym("_non_block_expr")), gg.Str("}")),
	))

	g.Define("_stmt_list", gg.Choice(
		gg.Sym("_stmt"),
		gg.Seq(gg.Sym("_stmt_list"), gg.Sym("_stmt")),
	))

	g.Define("_stmt", gg.Choice(
		gg.Sym("let_stmt"),
		gg.Sym("var_stmt"),
		gg.Sym("return_stmt"),
		gg.Sym("fail_stmt"),
		gg.Sym("defer_stmt"),
		gg.Sym("errdefer_stmt"),
		gg.Sym("arena_stmt"),
		gg.Sym("rfork_stmt"),
		gg.Sym("mount_stmt"),
		gg.Sym("bind_stmt"),
		gg.Sym("while_stmt"),
		gg.Sym("for_stmt"),
		gg.Sym("par_for_stmt"),
		gg.Sym("guard_stmt"),
		gg.Sym("alt_stmt"),
		gg.Sym("break_stmt"),
		gg.Sym("continue_stmt"),
		gg.Sym("if_expr"),
		gg.Sym("match_expr"),
		gg.Sym("par_expr"),
		gg.Sym("block"),
		gg.Sym("assign_stmt"),
		gg.Sym("send_stmt"),
		gg.Sym("expr_stmt"),
	))

	g.Define("tuple_bind", gg.Seq(
		gg.Str("("),
		gg.Field("first", gg.Sym("_var_ident")),
		gg.Str(","),
		commaSep1("_bind_list", gg.Sym("_var_ident")),
		gg.Str(")"),
	))

	g.Define("let_stmt", gg.Choice(
		gg.Seq(gg.Str("let"), gg.Sym("var_spec")),
		gg.Seq(
			gg.Str("let"),
			gg.Field("pattern", gg.Sym("tuple_bind")),
			gg.Str("="),
			gg.Field("value", gg.Sym("_expr")),
			gg.Str(";"),
		),
		gg.Seq(
			gg.Str("let"),
			gg.Str("("),
			gg.Optional(gg.Sym("_var_specs")),
			gg.Str(")"),
			gg.Optional(gg.Str(";")),
		),
	))

	g.Define("var_stmt", gg.Choice(
		gg.Seq(gg.Str("var"), gg.Sym("var_spec")),
		gg.Seq(
			gg.Str("var"),
			gg.Str("("),
			gg.Optional(gg.Sym("_var_specs")),
			gg.Str(")"),
			gg.Optional(gg.Str(";")),
		),
	))

	g.Define("return_stmt", gg.Seq(
		gg.Str("return"),
		gg.Optional(gg.Field("value", gg.Sym("_expr"))),
		gg.Str(";"),
	))

	g.Define("fail_stmt", gg.Seq(
		gg.Str("fail"),
		gg.Field("value", gg.Sym("_expr")),
		gg.Str(";"),
	))

	g.Define("defer_stmt", gg.Seq(
		gg.Str("defer"),
		gg.Choice(
			gg.Field("body", gg.Sym("block")),
			gg.Seq(gg.Field("expr", gg.Sym("_non_block_expr")), gg.Str(";")),
		),
	))

	g.Define("errdefer_stmt", gg.Seq(
		gg.Str("errdefer"),
		gg.Choice(
			gg.Field("body", gg.Sym("block")),
			gg.Seq(gg.Field("expr", gg.Sym("_non_block_expr")), gg.Str(";")),
		),
	))

	g.Define("arena_stmt", gg.Seq(
		gg.Str("arena"),
		gg.Field("name", gg.Sym("identifier")),
		gg.Str("("),
		gg.Field("capacity", gg.Sym("_expr")),
		gg.Str(")"),
		gg.Field("body", gg.Sym("block")),
	))

	g.Define("rfork_stmt", gg.Seq(
		gg.Str("rfork"),
		gg.Str("("),
		gg.Field("flags", gg.Sym("_expr")),
		gg.Str(")"),
		gg.Field("body", gg.Sym("block")),
	))

	g.Define("mount_stmt", gg.Seq(
		gg.Str("mount"),
		gg.Str("("),
		gg.Field("source", gg.Sym("_expr")),
		gg.Str(","),
		gg.Field("target", gg.Sym("_expr")),
		gg.Optional(gg.Seq(gg.Str(","), gg.Field("flags", gg.Sym("_expr")))),
		gg.Str(")"),
		gg.Str(";"),
	))

	g.Define("bind_stmt", gg.Seq(
		gg.Str("bind"),
		gg.Str("("),
		gg.Field("source", gg.Sym("_expr")),
		gg.Str(","),
		gg.Field("target", gg.Sym("_expr")),
		gg.Optional(gg.Seq(gg.Str(","), gg.Field("flags", gg.Sym("_expr")))),
		gg.Str(")"),
		gg.Str(";"),
	))

	g.Define("while_stmt", gg.Seq(
		gg.Str("while"),
		gg.Field("condition", gg.Sym("_non_block_expr")),
		gg.Field("body", gg.Sym("block")),
	))

	g.Define("for_stmt", gg.Seq(
		gg.Str("for"),
		gg.Choice(
			gg.Seq(
				gg.Field("pattern", gg.Sym("tuple_bind")),
				gg.Str("in"),
				gg.Field("iter", gg.Sym("_non_block_expr")),
			),
			gg.Seq(
				gg.Field("index", gg.Sym("identifier")),
				gg.Str(","),
				gg.Field("item", gg.Sym("identifier")),
				gg.Str("in"),
				gg.Field("iter", gg.Sym("_non_block_expr")),
			),
			gg.Seq(
				gg.Field("item", gg.Sym("identifier")),
				gg.Str("in"),
				gg.Choice(
					gg.Seq(
						gg.Field("start", gg.Sym("_non_block_expr")),
						gg.Field("range_op", gg.Choice(gg.Str(".."), gg.Str("..="))),
						gg.Field("end", gg.Sym("_non_block_expr")),
					),
					gg.Field("iter", gg.Sym("_non_block_expr")),
				),
			),
		),
		gg.Field("body", gg.Sym("block")),
	))

	g.Define("par_for_stmt", gg.Seq(
		gg.Str("par"),
		gg.Field("loop", gg.Sym("for_stmt")),
	))

	g.Define("guard_stmt", gg.Prec(1, gg.Seq(
		gg.Str("guard"),
		gg.Field("condition", gg.Sym("_non_block_expr")),
		gg.Str("else"),
		gg.Field("alternative", gg.Sym("block")),
	)))

	g.Define("break_stmt", gg.Seq(gg.Str("break"), gg.Str(";")))
	g.Define("continue_stmt", gg.Seq(gg.Str("continue"), gg.Str(";")))

	g.Define("assign_stmt", gg.Seq(
		gg.Field("target", gg.Sym("_non_block_expr")),
		gg.Field("operator", gg.Choice(
			gg.Str("="), gg.Str("+="), gg.Str("-="), gg.Str("*="), gg.Str("/="), gg.Str("%="),
			gg.Str("|="), gg.Str("&="), gg.Str("^="), gg.Str("<<="), gg.Str(">>="),
		)),
		gg.Field("value", gg.Sym("_expr")),
		gg.Str(";"),
	))

	g.Define("send_stmt", gg.Seq(
		gg.Field("channel", gg.Sym("_non_block_expr")),
		gg.Str("<-"),
		gg.Field("value", gg.Sym("_expr")),
		gg.Str(";"),
	))

	g.Define("expr_stmt", gg.Seq(
		gg.Field("expr", gg.Sym("_non_block_expr")),
		gg.Str(";"),
	))

	// Alef/Limbo alt channel select
	g.Define("alt_stmt", gg.Seq(
		gg.Str("alt"),
		gg.Str("{"),
		gg.Sym("_alt_arms"),
		gg.Str("}"),
	))

	g.Define("_alt_arms", gg.Choice(
		gg.Sym("alt_arm"),
		gg.Seq(gg.Sym("_alt_arms"), gg.Sym("alt_arm")),
	))

	g.Define("alt_arm", gg.Seq(
		gg.Choice(
			gg.Seq(
				gg.Field("binding", gg.Sym("identifier")),
				gg.Str(":="),
				gg.Str("<-"),
				gg.Field("channel", gg.Sym("_non_block_expr")),
			),
			gg.Seq(
				gg.Field("channel", gg.Sym("_non_block_expr")),
				gg.Str("<-"),
				gg.Field("value", gg.Sym("_non_block_expr")),
			),
			gg.Seq(
				gg.Str("timeout"),
				gg.Str("("),
				gg.Field("timeout_dur", gg.Sym("_expr")),
				gg.Str(")"),
			),
			gg.Sym("wildcard_pattern"),
		),
		gg.Str("=>"),
		gg.Field("body", gg.Sym("block")),
		gg.Optional(gg.Str(",")),
	))

	// Block-bodied expressions
	g.Define("if_expr", gg.Seq(
		gg.Str("if"),
		gg.Field("condition", gg.Sym("_non_block_expr")),
		gg.Field("consequence", gg.Sym("block")),
		gg.Optional(gg.Seq(
			gg.Str("else"),
			gg.Field("alternative", gg.Choice(
				gg.Sym("if_expr"),
				gg.Sym("block"),
			)),
		)),
	))

	g.Define("par_expr", gg.Seq(
		gg.Str("par"),
		gg.Field("body", gg.Sym("block")),
	))

	// Exhaustive match expression
	g.Define("match_expr", gg.Seq(
		gg.Str("match"),
		gg.Field("scrutinee", gg.Sym("_non_block_expr")),
		gg.Str("{"),
		gg.Sym("_match_arms"),
		gg.Str("}"),
	))

	g.Define("_match_arms", gg.Choice(
		gg.Sym("match_arm"),
		gg.Seq(gg.Sym("_match_arms"), gg.Sym("match_arm")),
	))

	g.Define("match_arm", gg.Seq(
		gg.Field("pattern", gg.Sym("_pattern")),
		gg.Optional(gg.Seq(gg.Str("if"), gg.Field("guard", gg.Sym("_non_block_expr")))),
		gg.Str("=>"),
		gg.Field("value", gg.Choice(
			gg.Seq(gg.Sym("block"), gg.Optional(gg.Str(","))),
			gg.Seq(gg.Sym("_non_block_expr"), gg.Str(",")),
		)),
	))

	g.Define("_pattern", gg.Choice(
		gg.Sym("or_pattern"),
		gg.Sym("_single_pattern"),
	))

	g.Define("or_pattern", gg.PrecLeft(1, gg.Seq(
		gg.Sym("_pattern"),
		gg.Str("|"),
		gg.Sym("_single_pattern"),
	)))

	g.Define("_single_pattern", gg.Choice(
		gg.Sym("wildcard_pattern"),
		gg.Sym("variant_pattern"),
		gg.Sym("_literal"),
		gg.Sym("identifier"),
	))

	g.Define("wildcard_pattern", gg.Str("_"))

	g.Define("variant_pattern", gg.Seq(
		gg.Field("variant", gg.Choice(
			gg.Sym("scoped_identifier"),
			gg.Sym("dot_enum_expr"),
		)),
		gg.Optional(gg.Choice(
			gg.Seq(gg.Str("("), commaSep1("_pat_tuple", gg.Sym("_single_pattern")), gg.Str(")")),
			gg.Seq(gg.Str("{"), commaSep1("_pat_fields", gg.Sym("identifier")), gg.Str("}")),
		)),
	))

	// Expressions
	g.Define("_expr", gg.Choice(
		gg.Sym("_non_block_expr"),
		gg.Sym("lambda_expr"),
		gg.Sym("if_expr"),
		gg.Sym("match_expr"),
		gg.Sym("par_expr"),
	))

	g.Define("lambda_expr", gg.Seq(
		gg.Str("|"),
		commaSep1("_lambda_params", gg.Sym("lambda_param")),
		gg.Str("|"),
		gg.Choice(
			gg.Sym("_expr"),
			gg.Sym("block"),
		),
	))

	g.Define("lambda_param", gg.Seq(
		gg.Field("name", gg.Sym("identifier")),
		gg.Optional(gg.Seq(gg.Str(":"), gg.Field("type", gg.Sym("_type")))),
	))

	g.Define("_non_block_expr", gg.Choice(
		gg.Sym("binary_expr"),
		gg.Sym("cast_expr"),
		gg.Sym("unary_expr"),
		gg.Sym("recv_expr"),
		gg.Sym("try_expr"),
		gg.Sym("call_expr"),
		gg.Sym("index_expr"),
		gg.Sym("slice_expr"),
		gg.Sym("field_expr"),
		gg.Sym("_primary_expr"),
	))

	// 11-level binary operator precedence hierarchy (?? below ||)
	g.Define("binary_expr", gg.Choice(
		gg.PrecRight(1, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Str("??")), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(2, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Str("||")), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(3, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Str("&&")), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(4, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Str("|")), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(5, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Str("^")), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(6, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Str("&")), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(7, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Choice(gg.Str("=="), gg.Str("!="))), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(8, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Choice(gg.Str("<"), gg.Str("<="), gg.Str(">"), gg.Str(">="))), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(9, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Choice(gg.Str("<<"), gg.Str(">>"))), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(10, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Choice(gg.Str("+"), gg.Str("-"))), gg.Field("right", gg.Sym("_non_block_expr")))),
		gg.PrecLeft(11, gg.Seq(gg.Field("left", gg.Sym("_non_block_expr")), gg.Field("operator", gg.Choice(gg.Str("*"), gg.Str("/"), gg.Str("%"))), gg.Field("right", gg.Sym("_non_block_expr")))),
	))

	g.Define("cast_expr", gg.PrecLeft(12, gg.Seq(
		gg.Field("value", gg.Sym("_non_block_expr")),
		gg.Str("as"),
		gg.Field("type", gg.Sym("_cast_type")),
	)))

	g.Define("unary_expr", gg.Prec(13, gg.Seq(
		gg.Field("operator", gg.Choice(
			gg.Str("-"),
			gg.Str("!"),
			gg.Str("~"),
			gg.Str("*"),
			gg.Str("&"),
			gg.Seq(gg.Str("&"), gg.Str("mut")),
		)),
		gg.Field("operand", gg.Sym("_non_block_expr")),
	)))

	g.Define("recv_expr", gg.Prec(13, gg.Seq(
		gg.Str("<-"),
		gg.Field("channel", gg.Sym("_non_block_expr")),
	)))

	g.Define("try_expr", gg.PrecLeft(14, gg.Seq(
		gg.Field("operand", gg.Sym("_non_block_expr")),
		gg.Str("?"),
	)))

	// Postfix expressions
	g.Define("call_expr", gg.PrecLeft(14, gg.Seq(
		gg.Field("callee", gg.Sym("_non_block_expr")),
		gg.Str("("),
		commaSepTrail("_call_args", gg.Sym("_expr")),
		gg.Str(")"),
	)))

	g.Define("index_expr", gg.PrecLeft(14, gg.Seq(
		gg.Field("target", gg.Sym("_non_block_expr")),
		gg.Str("["),
		gg.Field("index", gg.Sym("_expr")),
		gg.Str("]"),
	)))

	g.Define("slice_expr", gg.PrecLeft(14, gg.Seq(
		gg.Field("target", gg.Sym("_non_block_expr")),
		gg.Str("["),
		gg.Optional(gg.Field("start", gg.Sym("_non_block_expr"))),
		gg.Str(".."),
		gg.Optional(gg.Field("end", gg.Sym("_non_block_expr"))),
		gg.Str("]"),
	)))

	g.Define("field_expr", gg.PrecLeft(14, gg.Seq(
		gg.Field("target", gg.Sym("_non_block_expr")),
		gg.Str("."),
		gg.Field("field", gg.Sym("identifier")),
	)))

	// Primary expressions & built-in low-level intrinsics
	g.Define("_primary_expr", gg.Choice(
		gg.Sym("_var_ident"),
		gg.Sym("dot_enum_expr"),
		gg.Sym("_literal"),
		gg.Sym("chan_expr"),
		gg.Sym("struct_literal"),
		gg.Sym("array_literal"),
		gg.Sym("tuple_expr"),
		gg.Sym("paren_expr"),
		gg.Sym("at_expr"),
		gg.Sym("sizeof_expr"),
		gg.Sym("offsetof_expr"),
		gg.Sym("bytes_expr"),
		gg.Sym("mdpp_expr"),
		gg.Sym("mdpp_file_expr"),
		gg.Sym("embed_bytes_expr"),
		gg.Sym("embed_str_expr"),
	))

	g.Define("tuple_expr", gg.Seq(
		gg.Str("("),
		gg.Field("first", gg.Sym("_expr")),
		gg.Str(","),
		commaSep1("_tuple_elems", gg.Sym("_expr")),
		gg.Str(")"),
	))

	// Contextual enum dot-shorthand: .Fn, .Ok, .Pending
	g.Define("dot_enum_expr", gg.Seq(
		gg.Str("."),
		gg.Field("variant", gg.Sym("identifier")),
	))

	g.Define("chan_expr", gg.Seq(
		gg.Str("chan"),
		gg.Str("<"),
		gg.Field("elem", gg.Sym("_type")),
		gg.Str(">"),
		gg.Str("("),
		gg.Optional(gg.Field("capacity", gg.Sym("_expr"))),
		gg.Str(")"),
	))

	g.Define("struct_literal", gg.PrecLeft(14, gg.Seq(
		gg.Field("type", gg.Sym("_non_block_expr")),
		gg.Str(".{"),
		commaSepTrail("_struct_inits", gg.Sym("field_init")),
		gg.Str("}"),
	)))

	g.Define("field_init", gg.Seq(
		gg.Field("name", gg.Sym("identifier")),
		gg.Str(":"),
		gg.Field("value", gg.Sym("_expr")),
	))

	g.Define("array_literal", gg.Seq(
		gg.Str("["),
		commaSepTrail("_array_elems", gg.Sym("_expr")),
		gg.Str("]"),
	))

	g.Define("paren_expr", gg.Seq(
		gg.Str("("),
		gg.Field("inner", gg.Sym("_expr")),
		gg.Str(")"),
	))

	g.Define("at_expr", gg.Seq(
		gg.Str("@at"),
		gg.Str("("),
		gg.Field("type", gg.Sym("identifier")),
		gg.Str(","),
		gg.Field("addr", gg.Sym("_expr")),
		gg.Str(")"),
	))

	g.Define("sizeof_expr", gg.Seq(
		gg.Str("@sizeof"),
		gg.Str("("),
		gg.Field("type", gg.Sym("_type")),
		gg.Str(")"),
	))

	g.Define("offsetof_expr", gg.Seq(
		gg.Str("@offsetof"),
		gg.Str("("),
		gg.Field("type", gg.Sym("identifier")),
		gg.Str(","),
		gg.Field("field", gg.Sym("identifier")),
		gg.Str(")"),
	))

	g.Define("bytes_expr", gg.Seq(
		gg.Str("@bytes"),
		gg.Str("("),
		gg.Field("value", gg.Sym("string_literal")),
		gg.Str(")"),
	))

	g.Define("mdpp_expr", gg.Seq(
		gg.Str("@mdpp"),
		gg.Str("("),
		gg.Field("source", gg.Choice(gg.Sym("string_literal"), gg.Sym("multiline_string_literal"))),
		gg.Str(")"),
	))

	g.Define("mdpp_file_expr", gg.Seq(
		gg.Str("@mdpp_file"),
		gg.Str("("),
		gg.Field("path", gg.Sym("string_literal")),
		gg.Str(")"),
	))

	g.Define("embed_bytes_expr", gg.Seq(
		gg.Str("@embed_bytes"),
		gg.Str("("),
		gg.Field("path", gg.Sym("string_literal")),
		gg.Str(")"),
	))

	g.Define("embed_str_expr", gg.Seq(
		gg.Str("@embed_str"),
		gg.Str("("),
		gg.Field("path", gg.Sym("string_literal")),
		gg.Str(")"),
	))

	// Paths & Identifiers (unified dot-separated paths)
	g.Define("_path", gg.Choice(
		gg.Sym("identifier"),
		gg.Sym("scoped_identifier"),
	))

	g.Define("scoped_identifier", gg.PrecLeft(15, gg.Seq(
		gg.Field("scope", gg.Sym("_path")),
		gg.Str("."),
		gg.Field("name", gg.Sym("identifier")),
	)))

	// Statement heads can still start ordinary assignments and field accesses.
	g.Define("_var_ident", gg.Choice(
		gg.Sym("identifier"),
		gg.Alias(gg.Str("guard"), "identifier", true),
		gg.Alias(gg.Str("expect"), "identifier", true),
		gg.Alias(gg.Str("reject"), "identifier", true),
		gg.Alias(gg.Str("given"), "identifier", true),
		gg.Alias(gg.Str("when"), "identifier", true),
		gg.Alias(gg.Str("then"), "identifier", true),
		gg.Alias(gg.Str("before"), "identifier", true),
		gg.Alias(gg.Str("after"), "identifier", true),
	))

	g.Define("identifier", gg.Pat(`[A-Za-z_][A-Za-z0-9_]*`))

	// Capability path token for `uses /fs/journal:rw` (never matches // or /* comments)
	g.Define("cap_path", gg.Token(gg.Pat(`/[A-Za-z_][A-Za-z0-9_-]*(/[A-Za-z0-9_.*-]+)*`)))

	// Literals
	g.Define("_literal", gg.Choice(
		gg.Sym("unit_literal"),
		gg.Sym("float_literal"),
		gg.Sym("int_literal"),
		gg.Sym("byte_string_literal"),
		gg.Sym("multiline_string_literal"),
		gg.Sym("string_literal"),
		gg.Sym("bool_literal"),
		gg.Sym("null_literal"),
	))

	// Physical unit literals: 10ms, 50us, 100ns, 2s, 64KiB, 32MiB, 1GiB, 26KB, 100B, $2.50
	g.Define("unit_literal", gg.Token(gg.Choice(
		gg.Pat(`[0-9][0-9_]*(ns|us|ms|KiB|MiB|GiB|KB|MB|GB|s|m|h|B)`),
		gg.Pat(`\$[0-9][0-9_]*(\.[0-9]+)?`),
	)))

	g.Define("int_literal", gg.Token(gg.Seq(
		gg.Choice(
			gg.Seq(gg.Str("0x"), gg.Pat(`[0-9a-fA-F_]+`)),
			gg.Seq(gg.Str("0b"), gg.Pat(`[01_]+`)),
			gg.Pat(`[0-9][0-9_]*`),
		),
		gg.Optional(gg.Choice(
			gg.Str("u8"), gg.Str("u16"), gg.Str("u32"), gg.Str("u64"), gg.Str("u128"), gg.Str("usize"),
			gg.Str("i8"), gg.Str("i16"), gg.Str("i32"), gg.Str("i64"), gg.Str("i128"), gg.Str("isize"),
		)),
	)))

	g.Define("float_literal", gg.Token(gg.Seq(
		gg.Pat(`[0-9][0-9_]*\.[0-9][0-9_]*([eE][+-]?[0-9_]+)?`),
		gg.Optional(gg.Choice(gg.Str("f32"), gg.Str("f64"))),
	)))

	g.Define("byte_string_literal", gg.Token(gg.Seq(
		gg.Str(`b"`),
		gg.Repeat(gg.Choice(
			gg.Pat(`[^"\\\n]+`),
			gg.Pat(`\\.`),
		)),
		gg.Str(`"`),
	)))

	g.Define("multiline_string_literal", gg.Token(gg.Seq(
		gg.Str(`"""`),
		gg.Pat(`\r?\n`),
		gg.Repeat(gg.Choice(
			gg.Pat(`[^"\\]+`),
			gg.Pat(`\\.`),
			gg.Pat(`"[^"]`),
			gg.Pat(`""[^"]`),
		)),
		gg.Str(`"""`),
	)))

	g.Define("string_literal", gg.Token(gg.Seq(
		gg.Str(`"`),
		gg.Repeat(gg.Choice(
			gg.Pat(`[^"\\\n]+`),
			gg.Pat(`\\.`),
		)),
		gg.Str(`"`),
	)))

	g.Define("bool_literal", gg.Choice(
		gg.Str("true"),
		gg.Str("false"),
	))

	g.Define("null_literal", gg.Choice(
		gg.Str("null"),
		gg.Str("none"),
	))

	return g
}
