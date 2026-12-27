; Kuda (.kd) tree-sitter syntax highlighting queries

(comment) @comment

[
  "pkg"
  "module"
  "import"
  "as"
  "func"
  "extern"
  "uses"
  "cap"
  "capability"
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
  "errdefer"
  "arena"
  "rfork"
  "mount"
  "bind"
  "par"
  "alt"
  "chan"
  "verify"
  "test"
  "bench"
  "unit"
  "integration"
  "e2e"
  "table"
  "property"
  "before"
  "after"
  "each"
  "all"
  "given"
  "when"
  "then"
  "expect"
  "reject"
  "matches"
] @keyword

(primitive_type) @type.builtin
(type_identifier) @type
(struct_decl name: (identifier) @type.definition)
(enum_decl name: (identifier) @type.definition)
(cap_decl name: (identifier) @type.definition)
(capability_decl name: (identifier) @type.definition)
(cap_method name: (identifier) @function.method)
(type_alias_decl name: (identifier) @type.definition)

(fn_decl name: (identifier) @function)
(extern_decl name: (identifier) @function)
(call_expr callee: (identifier) @function.call)
(attribute name: (identifier) @attribute)
(cap_path) @string.special.path
(cap_mode) @keyword.modifier

(param name: (identifier) @variable.parameter)
(lambda_param name: (identifier) @variable.parameter)
(field_decl name: (identifier) @property)
(field_expr field: (identifier) @property)
(field_init name: (identifier) @property)
(call_expr callee: (field_expr field: (identifier) @function.call))
(enum_variant name: (identifier) @constant)
(dot_enum_expr variant: (identifier) @constant)

(int_literal) @number
(float_literal) @number.float
(unit_literal) @number
(bool_literal) @boolean
(null_literal) @constant.builtin
(multiline_string_literal) @string
(string_literal) @string
(byte_string_literal) @string
