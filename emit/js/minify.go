package js

import (
	"bytes"
	"compress/gzip"
	"strings"
	"unicode"
)

// GzipBest compresses data with gzip level 9 for deterministic wire-budget measurement.
func GzipBest(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// MinifyES2022 performs lexer-aware ES2022 comment & whitespace minification,
// preserving string literals, template literals, and regular expressions while
// eliding redundant semicolons immediately before closing braces.
func MinifyES2022(src string) string {
	var out strings.Builder
	out.Grow(len(src))

	var lastOut byte
	canStartRegex := true

	writeByte := func(b byte) {
		if b == '}' && lastOut == ';' {
			// Replace trailing `;` before `}`
			cur := out.String()
			out.Reset()
			out.WriteString(cur[:len(cur)-1])
		}
		out.WriteByte(b)
		lastOut = b
	}

	isIdentChar := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
			(b >= '0' && b <= '9') || b == '_' || b == '$' || b >= 0x80
	}

	updateRegexCtx := func(tok string) {
		switch tok {
		case "return", "throw", "case", "typeof", "void", "delete", "in", "of", "instanceof", "new", "else", "yield", "await":
			canStartRegex = true
		default:
			canStartRegex = false
		}
	}

	needPendingSpace := false
	i := 0
	n := len(src)

	for i < n {
		ch := src[i]

		// Whitespace
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			needPendingSpace = true
			i++
			continue
		}

		// Line comment
		if ch == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			needPendingSpace = true
			continue
		}

		// Block comment
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i += 2
			needPendingSpace = true
			continue
		}

		// Quote / template literal
		if ch == '"' || ch == '\'' || ch == '`' {
			if needPendingSpace && isIdentChar(lastOut) && ch == '`' {
				// Tagged template needs no space, keep clean
			}
			needPendingSpace = false
			quote := ch
			writeByte(ch)
			i++
			for i < n {
				c := src[i]
				writeByte(c)
				i++
				if c == '\\' && i < n {
					writeByte(src[i])
					i++
					continue
				}
				if c == quote {
					break
				}
			}
			canStartRegex = false
			continue
		}

		// Regex literal
		if ch == '/' && canStartRegex && (i+1 < n && src[i+1] != '/' && src[i+1] != '*') {
			if needPendingSpace && isIdentChar(lastOut) {
				writeByte(' ')
			}
			needPendingSpace = false
			writeByte(ch)
			i++
			inClass := false
			for i < n {
				c := src[i]
				writeByte(c)
				i++
				if c == '\\' && i < n {
					writeByte(src[i])
					i++
					continue
				}
				if c == '[' {
					inClass = true
				} else if c == ']' {
					inClass = false
				} else if c == '/' && !inClass {
					for i < n && unicode.IsLetter(rune(src[i])) {
						writeByte(src[i])
						i++
					}
					break
				}
			}
			canStartRegex = false
			continue
		}

		// Identifier or number run
		if isIdentChar(ch) {
			start := i
			for i < n && isIdentChar(src[i]) {
				i++
			}
			tok := src[start:i]
			if needPendingSpace && isIdentChar(lastOut) {
				writeByte(' ')
			}
			needPendingSpace = false
			for j := 0; j < len(tok); j++ {
				writeByte(tok[j])
			}
			updateRegexCtx(tok)
			continue
		}

		// Guard `+ +` or `- -` ambiguity
		if needPendingSpace && ((lastOut == '+' && ch == '+') || (lastOut == '-' && ch == '-')) {
			writeByte(' ')
		}
		needPendingSpace = false
		writeByte(ch)
		switch ch {
		case '(', ',', '=', ':', '[', '!', '&', '|', '?', '{', '}', ';', '~', '^', '*', '%', '<', '>':
			canStartRegex = true
		default:
			canStartRegex = false
		}
		i++
	}

	return out.String()
}

var jsKeywords = map[string]bool{
	"do": true, "if": true, "in": true, "of": true,
	"for": true, "let": true, "new": true, "try": true, "var": true,
	"case": true, "else": true, "null": true, "this": true, "true": true, "void": true, "with": true,
}

const shortFirst = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ$_"
const shortRest = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789$_"

func shortJSIdent(idx int) string {
	for {
		var cand string
		if idx < len(shortFirst) {
			cand = shortFirst[idx : idx+1]
		} else {
			rem := idx - len(shortFirst)
			f := rem / len(shortRest)
			r := rem % len(shortRest)
			if f < len(shortFirst) {
				cand = shortFirst[f:f+1] + shortRest[r:r+1]
			} else {
				cand = "_" + string(rune('a'+(rem%26)))
			}
		}
		if !jsKeywords[cand] {
			return cand
		}
		idx++
	}
}
