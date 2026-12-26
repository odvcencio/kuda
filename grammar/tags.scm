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

(type_alias_decl
  name: (identifier) @name) @definition.type

(const_decl
  name: (identifier) @name) @definition.constant

(call_expr
  callee: (identifier) @name) @reference.call

(call_expr
  callee: (scoped_identifier
    name: (identifier) @name)) @reference.call
