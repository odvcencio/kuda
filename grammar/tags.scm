; Kuda (.kd) tree-sitter code navigation tags

(fn_decl
  name: (identifier) @name) @definition.function

(extern_decl
  name: (identifier) @name) @definition.function

(struct_decl
  name: (identifier) @name) @definition.class

(enum_decl
  name: (identifier) @name) @definition.class

(cap_decl
  name: (identifier) @name) @definition.interface

(capability_decl
  name: (identifier) @name) @definition.interface

(type_alias_decl
  name: (identifier) @name) @definition.type

(const_decl
  name: (identifier) @name) @definition.constant

(call_expr
  callee: (identifier) @name) @reference.call

(call_expr
  callee: (field_expr
    field: (identifier) @name)) @reference.call

(suite_decl
  name: (string_literal) @name) @definition.function

(scenario_decl
  name: (string_literal) @name) @definition.function

(table_decl
  name: (string_literal) @name) @definition.function

(property_decl
  name: (string_literal) @name) @definition.function
