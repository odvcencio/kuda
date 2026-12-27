; Kuda (.kd) tree-sitter syntax highlighting queries

(comment) @comment

[
  "pkg"
  "module"
  "import"
  "as"
  "pub"
  "fn"
  "extern"
  "uses"
  "cap"
  "at"
  "file"
  "dir"
  "struct"
  "enum"
  "const"
  "type"
  "let"
  "var"
  "mut"
  "if"
  "else"
  "guard"
  "match"
  "while"
  "for"
  "in"
  "return"
  "fail"
  "break"
  "continue"
  "defer"
  "arena"
  "rfork"
  "mount"
  "bind"
  "par"
  "alt"
  "chan"
  "verify"
  "test"
] @keyword

(primitive_type) @type.builtin
(type_identifier) @type
(struct_decl name: (identifier) @type.definition)
(enum_decl name: (identifier) @type.definition)
(cap_decl name: (identifier) @type.definition)
(type_alias_decl name: (identifier) @type.definition)

(fn_decl name: (identifier) @function)
(extern_decl name: (identifier) @function)
(call_expr callee: (identifier) @function.call)
(call_expr callee: (scoped_identifier name: (identifier) @function.call))

(attribute name: (identifier) @attribute)
(cap_path) @string.special.path
(cap_mode) @keyword.modifier

(param name: (identifier) @variable.parameter)
(field_decl name: (identifier) @property)
(field_expr field: (identifier) @property)
(field_init name: (identifier) @property)
(enum_variant name: (identifier) @constant)
(dot_enum_expr variant: (identifier) @constant)

(int_literal) @number
(float_literal) @number.float
(unit_literal) @number
(bool_literal) @boolean
(null_literal) @constant.builtin
(string_literal) @string
(byte_string_literal) @string
