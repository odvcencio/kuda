# Kuda grammar

[[toc]]

To read a declaration, start with the [EBNF summary](#ebnf-summary). To find the alternatives available to a parser, jump to the [parser rules](#parser-rules). For what a program does after it parses, see [semantics](/docs/semantics).

## Read a production

Take a function that returns the first byte of a packet.

```kuda
pkg packet

func first(packet: []u8) -> ?u8 {
    guard packet.len > 0 else {
        return none
    }
    return some(packet[0])
}
```

Read `function` in the summary from left to right. The word `func` starts the declaration. There is no receiver before `first`. The parameter list contains one name and one type. The optional result appears after `->`, and the block starts at `{`.

| EBNF notation | Meaning | In this declaration |
| --- | --- | --- |
| `"func"` | A literal token | Write the keyword exactly |
| `name` | A named part of the grammar | `first` |
| `[ ... ]` | Zero or one occurrence | The result appears once |
| `{ ... }` | Zero or more occurrences | The block contains two statements |
| `A \| B` | A choice | A statement may be a guard or a return |
| `( ... )` | Grouping in the grammar | Quoted parentheses in the rule are tokens in the program |

Brackets in the grammar and brackets in a Kuda type have distinct roles. In `[]u8` the brackets mean a slice. In `?u8` the question mark means a value can be absent. The grammar permits `packet[0]` even when the slice is empty. The guard handles that case before the index runs.

## From source to a checked program

1. The lexer turns characters into tokens. [Lexical rules](/docs/spec#21-lexical-elements) explain which line breaks end statements.
2. Parser productions group the tokens. Look for `fn_decl`, `slice_type`, `optional_type` and `guard_stmt` below.
3. `kuda check packet.kd` checks names, types and other language rules. Build for the intended target to check its support for each operation.

A rule in the parser can describe a form that a compiler target still rejects. For example, the grammar recognizes `bench` blocks. The [specification](/docs/spec#22-grammar) describes their implementation status. Use [diagnostics](/docs/diagnostics) to distinguish a syntax error from a target limitation.

## EBNF summary

This extended Backus–Naur form comes from [section 2.2 of the specification](/docs/spec#22-grammar). It omits some detail. For example, the full grammar spells out the alternatives for a typed error result.
