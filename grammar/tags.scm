; Kuda (.kd) tree-sitter code navigation tags

(fn_decl
  name: (identifier) @name) @definition.function

(extern_decl
  name: (identifier) @name) @definition.function

(trait_method
  decl: (fn_decl
    name: (identifier) @name)) @definition.method

(impl_method
  decl: (fn_decl
    name: (identifier) @name)) @definition.method

(cap_method
  name: (identifier) @name) @definition.method

(struct_decl
  name: (identifier) @name) @definition.class

(enum_decl
  name: (identifier) @name) @definition.class

(trait_decl
  name: (identifier) @name) @definition.interface

(capability_decl
  name: (identifier) @name) @definition.interface

(cap_decl
  name: (identifier) @name) @definition.interface

(type_alias_decl
  name: (identifier) @name) @definition.type

(const_spec
  name: (identifier) @name) @definition.constant

(call_expr
  callee: (identifier) @name) @reference.call

(call_expr
  callee: (field_expr
    field: (identifier) @name)) @reference.call

(suite_decl
  tier: (_) @name) @definition.function

(scenario_decl
  kind: (_) @name) @definition.function

(table_decl
  (string_literal) @name) @definition.function

(property_decl
  (string_literal) @name) @definition.function
