// Package c23parser implements the Stage-2 Zero-Drift Self-Hosting C23 Table &
// Batch Arena CST Parser emitter for Kuda.
//
// Given any *gotreesitter.Language (defaulting to grammar.Language() decoded
// from the embedded kuda.bin GTSV3 blob), Emit exports the compiled lex DFA,
// keyword DFA, lex modes, LR/GLR parse action/goto tables, symbol names/metadata,
// alias sequences, and field maps as compact static const C23 arrays alongside
// a zero-dependency, mmap-arena-allocated C23 batch CST parser (gts_c23_parse)
// whose engine functions perform zero heap allocations and zero syscalls
// (verified via `ftlc --facts`) while achieving 100% byte-for-byte tree-sitter
// S-expression parity with gotreesitter's internal/ccore runtime.
package c23parser

import (
	"fmt"
	"sort"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/kuda/grammar"
)

// TableStats summarizes the compiled Language tables emitted into C23.
type TableStats struct {
	GrammarName            string  `json:"grammar_name"`
	LanguageVersion        uint32  `json:"language_version"`
	SymbolCount            uint32  `json:"symbol_count"`
	TokenCount             uint32  `json:"token_count"`
	ExternalTokenCount     uint32  `json:"external_token_count"`
	StateCount             uint32  `json:"state_count"`
	LargeStateCount        uint32  `json:"large_state_count"`
	SmallStateCount        uint32  `json:"small_state_count"`
	FieldCount             uint32  `json:"field_count"`
	ProductionIDCount      uint32  `json:"production_id_count"`
	LexStateCount          int     `json:"lex_state_count"`
	LexTransitionCount     int     `json:"lex_transition_count"`
	KeywordLexStateCount   int     `json:"keyword_lex_state_count"`
	ParseActionGroupCount  int     `json:"parse_action_group_count"`
	ParseActionTotalCount  int     `json:"parse_action_total_count"`
	SmallParseTableWords   int     `json:"small_parse_table_words"`
	FieldMapEntryCount     int     `json:"field_map_entry_count"`
	GeneratedC23Bytes      int     `json:"generated_c23_bytes"`
	EstimatedStaticTableKB float64 `json:"estimated_static_table_kb"`
}

const (
	c23LexAscii16NoMatch   = int16(0x7fff)
	c23LexAscii16SkipBit   = int16(-1 << 15)
	c23LexAscii16MaxStates = 0x7fff
)

// EmitKuda emits the standalone C23 table-driven batch arena CST parser for
// Kuda's embedded `kuda.bin` grammar.
func EmitKuda() (string, TableStats, error) {
	lang, err := grammar.Language()
	if err != nil {
		return "", TableStats{}, fmt.Errorf("load embedded kuda grammar: %w", err)
	}
	return Emit(lang)
}

func unescapeSymbolName(name string) string {
	if !strings.Contains(name, `\?`) {
		return name
	}
	return strings.ReplaceAll(name, `\?`, `?`)
}

func cEscapeString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch ch {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if ch < 32 || ch >= 127 {
				fmt.Fprintf(&b, `\%03o`, ch)
			} else {
				b.WriteByte(ch)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func buildAscii16Table(states []gts.LexState) ([][128]int16, error) {
	if len(states) > c23LexAscii16MaxStates {
		return nil, fmt.Errorf("lex state count %d exceeds 16-bit ASCII fast-path limit %d", len(states), c23LexAscii16MaxStates)
	}
	tbl := make([][128]int16, len(states))
	for si := range states {
		for c := 0; c < 128; c++ {
			tbl[si][c] = c23LexAscii16NoMatch
		}
		rem := 128
		for _, tr := range states[si].Transitions {
			if rem == 0 {
				break
			}
			if tr.Hi < 0 || tr.Lo >= 128 {
				continue
			}
			if tr.NextState < 0 || tr.NextState >= c23LexAscii16MaxStates {
				return nil, fmt.Errorf("lex transition target %d out of 16-bit range", tr.NextState)
			}
			lo, hi := tr.Lo, tr.Hi
			if lo < 0 {
				lo = 0
			}
			if hi > 127 {
				hi = 127
			}
			v := int16(tr.NextState)
			if tr.Skip {
				v |= c23LexAscii16SkipBit
			}
			for c := int(lo); c <= int(hi); c++ {
				if tbl[si][c] == c23LexAscii16NoMatch {
					tbl[si][c] = v
					rem--
				}
			}
		}
	}
	return tbl, nil
}

// canonicalizeActions mirrors gotreesitter internal/ccore/tables.go prepareActions:
// in a multi-action shift/reduce entry with a single shift, stably move the
// single shift after reductions so reductions fork first and the shift retains
// the earlier GLR version. Also records extraNonterminals.
func canonicalizeActions(lang *gts.Language) ([][]gts.ParseAction, []bool) {
	out := make([][]gts.ParseAction, len(lang.ParseActions))
	extraNT := make([]bool, lang.SymbolCount)
	for i, entry := range lang.ParseActions {
		acts := make([]gts.ParseAction, len(entry.Actions))
		copy(acts, entry.Actions)
		if len(acts) > 1 {
			shiftCount := 0
			needsOrder := false
			onlyShiftReduce := true
			for j := range acts {
				switch acts[j].Type {
				case gts.ParseActionShift:
					shiftCount++
				case gts.ParseActionReduce:
					if shiftCount > 0 {
						needsOrder = true
					}
				default:
					onlyShiftReduce = false
				}
			}
			if onlyShiftReduce && needsOrder && shiftCount == 1 {
				for j := 1; j < len(acts); j++ {
					if acts[j].Type != gts.ParseActionShift {
						a := acts[j]
						k := j
						for k > 0 && acts[k-1].Type == gts.ParseActionShift {
							acts[k] = acts[k-1]
							k--
						}
						acts[k] = a
					}
				}
			}
		}
		for _, a := range acts {
			if a.Type == gts.ParseActionReduce && a.Extra && uint32(a.Symbol) >= lang.TokenCount && uint32(a.Symbol) < lang.SymbolCount {
				extraNT[a.Symbol] = true
			}
		}
		out[i] = acts
	}
	return out, extraNT
}

// Emit exports lang's compiled lex DFA + LR/GLR parse tables as compact
// static const C23 arrays together with a zero-dependency, arena-allocated
// C23 batch CST parser and tree-sitter S-expression emitter.
func Emit(lang *gts.Language) (string, TableStats, error) {
	if lang == nil {
		return "", TableStats{}, fmt.Errorf("nil language")
	}
	if len(lang.ExternalSymbols) > 0 {
		return "", TableStats{}, fmt.Errorf("external scanner grammars not supported in standalone table emitter")
	}

	mainAscii, err := buildAscii16Table(lang.LexStates)
	if err != nil {
		return "", TableStats{}, err
	}
	kwAscii, err := buildAscii16Table(lang.KeywordLexStates)
	if err != nil {
		return "", TableStats{}, err
	}
	canonActions, extraNT := canonicalizeActions(lang)

	denseLimit := int(lang.LargeStateCount)
	if denseLimit == 0 && len(lang.ParseTable) > 0 {
		denseLimit = len(lang.ParseTable)
	}
	smallCount := int(lang.StateCount) - denseLimit
	if smallCount < 0 {
		smallCount = 0
	}

	var b strings.Builder
	b.Grow(256 * 1024)

	b.WriteString(`// Code generated by github.com/odvcencio/kuda/emit/c23parser from *gotreesitter.Language; DO NOT EDIT.
// Standalone C23 Table-Driven Lexer + LR/GLR Arena CST Batch Parser (zero external dependencies, zero engine heap malloc/free).
#define _GNU_SOURCE
#include <stdint.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <fcntl.h>
#include <unistd.h>
#include <sys/mman.h>
#include <sys/stat.h>

`)

	fmt.Fprintf(&b, "static constexpr uint32_t GTS_LANGUAGE_VERSION = %du;\n", lang.LanguageVersion)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_SYMBOL_COUNT = %du;\n", lang.SymbolCount)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_TOKEN_COUNT = %du;\n", lang.TokenCount)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_EXTERNAL_TOKEN_COUNT = %du;\n", lang.ExternalTokenCount)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_STATE_COUNT = %du;\n", lang.StateCount)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_LARGE_STATE_COUNT = %du;\n", denseLimit)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_SMALL_STATE_COUNT = %du;\n", smallCount)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_FIELD_COUNT = %du;\n", lang.FieldCount)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_PRODUCTION_ID_COUNT = %du;\n", lang.ProductionIDCount)
	initState := uint32(lang.InitialState)
	if initState == 0 {
		initState = 1
	}
	fmt.Fprintf(&b, "static constexpr uint16_t GTS_INITIAL_STATE = %du;\n", initState)
	fmt.Fprintf(&b, "static constexpr uint16_t GTS_KEYWORD_CAPTURE_TOKEN = %du;\n", lang.KeywordCaptureToken)
	fmt.Fprintf(&b, "static constexpr uint16_t GTS_MAX_RESERVED_WORD_SET_SIZE = %du;\n", lang.MaxReservedWordSetSize)
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_LEX_STATE_COUNT = %du;\n", len(lang.LexStates))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_KW_LEX_STATE_COUNT = %du;\n", len(lang.KeywordLexStates))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_LEX_MODE_COUNT = %du;\n", len(lang.LexModes))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_PARSE_ACTION_ENTRY_COUNT = %du;\n", len(lang.ParseActions))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_IMMEDIATE_TOKEN_COUNT = %du;\n", len(lang.ImmediateTokens))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_RESERVED_WORD_COUNT = %du;\n", len(lang.ReservedWords))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_SMALL_PARSE_TABLE_LEN = %du;\n", len(lang.SmallParseTable))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_SMALL_PARSE_TABLE_MAP_LEN = %du;\n", len(lang.SmallParseTableMap))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_FIELD_MAP_SLICE_COUNT = %du;\n", len(lang.FieldMapSlices))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_FIELD_MAP_ENTRY_COUNT = %du;\n", len(lang.FieldMapEntries))
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_ALIAS_SEQ_SLICE_COUNT = %du;\n\n", len(lang.AliasSequences))

	b.WriteString(`typedef struct {
    uint8_t visible;
    uint8_t named;
    uint8_t supertype;
} gts_symbol_meta_t;

typedef struct {
    uint16_t start;
    uint16_t length;
} gts_slice16_t;

typedef struct {
    uint16_t field_id;
    uint8_t  child_index;
    uint8_t  inherited;
} gts_field_map_entry_t;

typedef struct {
    uint32_t lex_state;
    uint32_t after_ws_lex_state;
    uint16_t external_lex_state;
    uint16_t reserved_word_set_id;
    uint8_t  no_lookahead;
} gts_lex_mode_t;

static constexpr uint8_t GTS_LEX_FLAG_SKIP       = 1u << 0;
static constexpr uint8_t GTS_LEX_FLAG_ACCEPT_EOF = 1u << 1;
static constexpr uint8_t GTS_LEX_FLAG_ACCEPT_END = 1u << 2;

typedef struct {
    int32_t  lo;
    int32_t  hi;
    int32_t  next_state;
    uint8_t  skip;
} gts_lex_trans_t;

typedef struct {
    uint32_t trans_start;
    uint32_t trans_len;
    int32_t  default_state;
    int32_t  eof_state;
    uint16_t accept_token;
    int16_t  accept_priority;
    uint8_t  flags;
} gts_lex_state_t;

static constexpr uint8_t GTS_ACTION_SHIFT   = 0u;
static constexpr uint8_t GTS_ACTION_REDUCE  = 1u;
static constexpr uint8_t GTS_ACTION_ACCEPT  = 2u;
static constexpr uint8_t GTS_ACTION_RECOVER = 3u;

typedef struct {
    uint8_t  type;
    uint8_t  child_count;
    uint8_t  extra;
    uint8_t  repetition;
    uint16_t symbol;
    uint16_t production_id;
    int16_t  dynamic_precedence;
    uint32_t state;
} gts_parse_action_t;

typedef struct {
    uint16_t start;
    uint8_t  count;
    uint8_t  reusable;
} gts_parse_action_entry_t;

typedef struct {
    uint64_t key;
    uint32_t target;
} gts_large_goto_t;

`)

	staticTableBytes := 0

	// 1. SymbolNames
	fmt.Fprintf(&b, "static const char *const gts_symbol_names[%d] = {\n", maxInt(1, int(lang.SymbolCount)))
	for i := 0; i < int(lang.SymbolCount); i++ {
		name := ""
		if i < len(lang.SymbolNames) {
			name = unescapeSymbolName(lang.SymbolNames[i])
		}
		staticTableBytes += 8 + len(name) + 1
		fmt.Fprintf(&b, "    %s,\n", cEscapeString(name))
	}
	b.WriteString("};\n\n")

	// 2. SymbolMetadata
	fmt.Fprintf(&b, "static const gts_symbol_meta_t gts_symbol_metadata[%d] = {\n", maxInt(1, int(lang.SymbolCount)))
	for i := 0; i < int(lang.SymbolCount); i++ {
		var m gts.SymbolMetadata
		if i < len(lang.SymbolMetadata) {
			m = lang.SymbolMetadata[i]
		}
		vis, nam, sup := 0, 0, 0
		if m.Visible {
			vis = 1
		}
		if m.Named {
			nam = 1
		}
		if m.Supertype {
			sup = 1
		}
		staticTableBytes += 3
		fmt.Fprintf(&b, "    {%d, %d, %d},\n", vis, nam, sup)
	}
	b.WriteString("};\n\n")

	// 3. Extra nonterminals bitset
	fmt.Fprintf(&b, "static const uint8_t gts_extra_nonterminals[%d] = {", maxInt(1, int(lang.SymbolCount)))
	for i := 0; i < int(lang.SymbolCount); i++ {
		if i%32 == 0 {
			b.WriteString("\n   ")
		}
		v := 0
		if i < len(extraNT) && extraNT[i] {
			v = 1
		}
		staticTableBytes++
		fmt.Fprintf(&b, " %d,", v)
	}
	b.WriteString("\n};\n\n")

	// 4. FieldNames, FieldMapSlices, FieldMapEntries
	fnLen := len(lang.FieldNames)
	fmt.Fprintf(&b, "static const char *const gts_field_names[%d] = {\n", maxInt(1, fnLen))
	if fnLen == 0 {
		b.WriteString("    \"\",\n")
	} else {
		for _, fn := range lang.FieldNames {
			staticTableBytes += 8 + len(fn) + 1
			fmt.Fprintf(&b, "    %s,\n", cEscapeString(fn))
		}
	}
	b.WriteString("};\n\n")

	fmt.Fprintf(&b, "static const gts_slice16_t gts_field_map_slices[%d] = {\n", maxInt(1, len(lang.FieldMapSlices)))
	if len(lang.FieldMapSlices) == 0 {
		b.WriteString("    {0, 0},\n")
	} else {
		for _, sl := range lang.FieldMapSlices {
			staticTableBytes += 4
			fmt.Fprintf(&b, "    {%du, %du},\n", sl[0], sl[1])
		}
	}
	b.WriteString("};\n\n")

	fmt.Fprintf(&b, "static const gts_field_map_entry_t gts_field_map_entries[%d] = {\n", maxInt(1, len(lang.FieldMapEntries)))
	if len(lang.FieldMapEntries) == 0 {
		b.WriteString("    {0, 0, 0},\n")
	} else {
		for _, fe := range lang.FieldMapEntries {
			inh := 0
			if fe.Inherited {
				inh = 1
			}
			staticTableBytes += 4
			fmt.Fprintf(&b, "    {%du, %du, %du},\n", fe.FieldID, fe.ChildIndex, inh)
		}
	}
	b.WriteString("};\n\n")

	// 5. AliasSequences
	var aliasFlat []uint16
	aliasSlices := make([][2]uint16, len(lang.AliasSequences))
	for pid, seq := range lang.AliasSequences {
		hasNonZero := false
		for _, sym := range seq {
			if sym != 0 {
				hasNonZero = true
				break
			}
		}
		if !hasNonZero {
			continue
		}
		start := uint16(len(aliasFlat))
		for _, sym := range seq {
			aliasFlat = append(aliasFlat, uint16(sym))
		}
		aliasSlices[pid] = [2]uint16{start, uint16(len(seq))}
	}
	fmt.Fprintf(&b, "static const gts_slice16_t gts_alias_seq_slices[%d] = {\n", maxInt(1, len(aliasSlices)))
	if len(aliasSlices) == 0 {
		b.WriteString("    {0, 0},\n")
	} else {
		for _, sl := range aliasSlices {
			staticTableBytes += 4
			fmt.Fprintf(&b, "    {%du, %du},\n", sl[0], sl[1])
		}
	}
	b.WriteString("};\n\n")

	fmt.Fprintf(&b, "static const uint16_t gts_alias_seq_entries[%d] = {", maxInt(1, len(aliasFlat)))
	if len(aliasFlat) == 0 {
		b.WriteString(" 0")
	} else {
		for i, sym := range aliasFlat {
			if i%16 == 0 {
				b.WriteString("\n   ")
			}
			staticTableBytes += 2
			fmt.Fprintf(&b, " %du,", sym)
		}
	}
	b.WriteString("\n};\n\n")

	// 6. ImmediateTokens & ReservedWords
	fmt.Fprintf(&b, "static const uint8_t gts_immediate_tokens[%d] = {", maxInt(1, len(lang.ImmediateTokens)))
	if len(lang.ImmediateTokens) == 0 {
		b.WriteString(" 0")
	} else {
		for i, im := range lang.ImmediateTokens {
			if i%32 == 0 {
				b.WriteString("\n   ")
			}
			v := 0
			if im {
				v = 1
			}
			staticTableBytes++
			fmt.Fprintf(&b, " %d,", v)
		}
	}
	b.WriteString("\n};\n\n")

	fmt.Fprintf(&b, "static const uint16_t gts_reserved_words[%d] = {", maxInt(1, len(lang.ReservedWords)))
	if len(lang.ReservedWords) == 0 {
		b.WriteString(" 0")
	} else {
		for i, rw := range lang.ReservedWords {
			if i%16 == 0 {
				b.WriteString("\n   ")
			}
			staticTableBytes += 2
			fmt.Fprintf(&b, " %du,", rw)
		}
	}
	b.WriteString("\n};\n\n")

	// 7. LexModes
	fmt.Fprintf(&b, "static const gts_lex_mode_t gts_lex_modes[%d] = {\n", maxInt(1, len(lang.LexModes)))
	if len(lang.LexModes) == 0 {
		b.WriteString("    {0, 0, 0, 0, 0},\n")
	} else {
		for _, m := range lang.LexModes {
			ls := m.LexStateIndex()
			noLA := 0
			if m.LexState == 0xFFFF || ls == ^uint32(0) {
				noLA = 1
				ls = 0
			}
			aws := m.AfterWhitespaceLexStateIndex()
			if aws == ^uint32(0) {
				aws = 0
			}
			staticTableBytes += 16
			fmt.Fprintf(&b, "    {%du, %du, %du, %du, %du},\n", ls, aws, m.ExternalLexState, m.ReservedWordSetID, noLA)
		}
	}
	b.WriteString("};\n\n")

	emitLexGroup := func(prefix string, states []gts.LexState, ascii [][128]int16, checkEndBeforeEOF bool) int {
		var flatTrans []gts.LexTransition
		type stateSpan struct{ start, count uint32 }
		spans := make([]stateSpan, len(states))
		for i, st := range states {
			spans[i] = stateSpan{start: uint32(len(flatTrans)), count: uint32(len(st.Transitions))}
			flatTrans = append(flatTrans, st.Transitions...)
		}

		fmt.Fprintf(&b, "static const gts_lex_trans_t %s_trans[%d] = {\n", prefix, maxInt(1, len(flatTrans)))
		if len(flatTrans) == 0 {
			b.WriteString("    {0, 0, -1, 0},\n")
		} else {
			for _, tr := range flatTrans {
				sk := 0
				if tr.Skip {
					sk = 1
				}
				staticTableBytes += 16
				fmt.Fprintf(&b, "    {%d, %d, %d, %d},\n", int32(tr.Lo), int32(tr.Hi), int32(tr.NextState), sk)
			}
		}
		b.WriteString("};\n\n")

		fmt.Fprintf(&b, "static const gts_lex_state_t %s_states[%d] = {\n", prefix, maxInt(1, len(states)))
		if len(states) == 0 {
			b.WriteString("    {0, 0, -1, -1, 0, 0, 0},\n")
		} else {
			for i, st := range states {
				var fl uint8
				if st.Skip {
					fl |= 1 << 0
				}
				if st.AcceptEOF {
					fl |= 1 << 1
				}
				if checkEndBeforeEOF && lang.LexerStateAcceptsEndBeforeEOF(i) {
					fl |= 1 << 2
				}
				staticTableBytes += 24
				fmt.Fprintf(&b, "    {%du, %du, %d, %d, %du, %d, %du},\n",
					spans[i].start, spans[i].count, int32(st.Default), int32(st.EOF),
					uint16(st.AcceptToken), st.AcceptPriority, fl)
			}
		}
		b.WriteString("};\n\n")

		fmt.Fprintf(&b, "static const int16_t %s_ascii[%d][128] = {\n", prefix, maxInt(1, len(ascii)))
		if len(ascii) == 0 {
			b.WriteString("    {0},\n")
		} else {
			for _, row := range ascii {
				b.WriteString("    {")
				for c := 0; c < 128; c++ {
					if c > 0 {
						b.WriteByte(',')
					}
					staticTableBytes += 2
					fmt.Fprintf(&b, "%d", row[c])
				}
				b.WriteString("},\n")
			}
		}
		b.WriteString("};\n\n")
		return len(flatTrans)
	}

	mainTransCount := emitLexGroup("gts_lex", lang.LexStates, mainAscii, true)
	_ = emitLexGroup("gts_kw_lex", lang.KeywordLexStates, kwAscii, false)

	// 9. ParseActions & ParseActionEntries
	var flatActions []gts.ParseAction
	actionSpans := make([][2]int, len(canonActions))
	for i, acts := range canonActions {
		actionSpans[i] = [2]int{len(flatActions), len(acts)}
		flatActions = append(flatActions, acts...)
	}

	fmt.Fprintf(&b, "static const gts_parse_action_t gts_parse_actions[%d] = {\n", maxInt(1, len(flatActions)))
	if len(flatActions) == 0 {
		b.WriteString("    {0, 0, 0, 0, 0, 0, 0, 0},\n")
	} else {
		for _, a := range flatActions {
			ex, rep := 0, 0
			if a.Extra {
				ex = 1
			}
			if a.Repetition {
				rep = 1
			}
			staticTableBytes += 16
			fmt.Fprintf(&b, "    {%du, %du, %du, %du, %du, %du, %d, %du},\n",
				uint8(a.Type), a.ChildCount, ex, rep, uint16(a.Symbol), a.ProductionID, a.DynamicPrecedence, uint32(a.State))
		}
	}
	b.WriteString("};\n\n")

	fmt.Fprintf(&b, "static const gts_parse_action_entry_t gts_parse_action_entries[%d] = {\n", maxInt(1, len(lang.ParseActions)))
	if len(lang.ParseActions) == 0 {
		b.WriteString("    {0, 0, 0},\n")
	} else {
		for i, entry := range lang.ParseActions {
			reus := 0
			if entry.Reusable {
				reus = 1
			}
			staticTableBytes += 4
			fmt.Fprintf(&b, "    {%du, %du, %du},\n", actionSpans[i][0], actionSpans[i][1], reus)
		}
	}
	b.WriteString("};\n\n")

	// 10. ParseTable, SmallParseTable, SmallParseTableMap, LargeStateGotos
	fmt.Fprintf(&b, "static const uint16_t gts_parse_table[%d][%d] = {\n", maxInt(1, denseLimit), maxInt(1, int(lang.SymbolCount)))
	if denseLimit == 0 {
		b.WriteString("    {0},\n")
	} else {
		for s := 0; s < denseLimit; s++ {
			b.WriteString("    {")
			var row []uint16
			if s < len(lang.ParseTable) {
				row = lang.ParseTable[s]
			}
			for sym := 0; sym < int(lang.SymbolCount); sym++ {
				if sym > 0 {
					b.WriteByte(',')
				}
				var v uint16
				if sym < len(row) {
					v = row[sym]
				}
				staticTableBytes += 2
				fmt.Fprintf(&b, "%du", v)
			}
			b.WriteString("},\n")
		}
	}
	b.WriteString("};\n\n")

	fmt.Fprintf(&b, "static const uint16_t gts_small_parse_table[%d] = {", maxInt(1, len(lang.SmallParseTable)))
	if len(lang.SmallParseTable) == 0 {
		b.WriteString(" 0")
	} else {
		for i, w := range lang.SmallParseTable {
			if i%20 == 0 {
				b.WriteString("\n   ")
			}
			staticTableBytes += 2
			fmt.Fprintf(&b, " %du,", w)
		}
	}
	b.WriteString("\n};\n\n")

	fmt.Fprintf(&b, "static const uint32_t gts_small_parse_table_map[%d] = {", maxInt(1, len(lang.SmallParseTableMap)))
	if len(lang.SmallParseTableMap) == 0 {
		b.WriteString(" 0")
	} else {
		for i, off := range lang.SmallParseTableMap {
			if i%16 == 0 {
				b.WriteString("\n   ")
			}
			staticTableBytes += 4
			fmt.Fprintf(&b, " %du,", off)
		}
	}
	b.WriteString("\n};\n\n")

	type lgPair struct {
		key    uint64
		target uint32
	}
	var lgPairs []lgPair
	for k, v := range lang.LargeStateGotos {
		lgPairs = append(lgPairs, lgPair{key: k, target: uint32(v)})
	}
	sort.Slice(lgPairs, func(i, j int) bool { return lgPairs[i].key < lgPairs[j].key })
	fmt.Fprintf(&b, "static constexpr uint32_t GTS_LARGE_GOTO_COUNT = %du;\n", len(lgPairs))
	fmt.Fprintf(&b, "static const gts_large_goto_t gts_large_state_gotos[%d] = {\n", maxInt(1, len(lgPairs)))
	if len(lgPairs) == 0 {
		b.WriteString("    {0ull, 0u},\n")
	} else {
		for _, p := range lgPairs {
			staticTableBytes += 16
			fmt.Fprintf(&b, "    {0x%xull, %du},\n", p.key, p.target)
		}
	}
	b.WriteString("};\n\n")

	b.WriteString(c23RuntimeDriverSource)

	code := b.String()
	stats := TableStats{
		GrammarName:            lang.Name,
		LanguageVersion:        lang.LanguageVersion,
		SymbolCount:            lang.SymbolCount,
		TokenCount:             lang.TokenCount,
		ExternalTokenCount:     lang.ExternalTokenCount,
		StateCount:             lang.StateCount,
		LargeStateCount:        uint32(denseLimit),
		SmallStateCount:        uint32(smallCount),
		FieldCount:             lang.FieldCount,
		ProductionIDCount:      lang.ProductionIDCount,
		LexStateCount:          len(lang.LexStates),
		LexTransitionCount:     mainTransCount,
		KeywordLexStateCount:   len(lang.KeywordLexStates),
		ParseActionGroupCount:  len(lang.ParseActions),
		ParseActionTotalCount:  len(flatActions),
		SmallParseTableWords:   len(lang.SmallParseTable),
		FieldMapEntryCount:     len(lang.FieldMapEntries),
		GeneratedC23Bytes:      len(code),
		EstimatedStaticTableKB: float64(staticTableBytes) / 1024.0,
	}
	return code, stats, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

const c23RuntimeDriverSource = `
// ── Flat Lookup Cache (populated once at startup from ParseTable + SmallParseTable) ──

static uint16_t gts_flat_table[GTS_STATE_COUNT > 0 ? GTS_STATE_COUNT : 1][GTS_SYMBOL_COUNT > 0 ? GTS_SYMBOL_COUNT : 1];
static bool gts_tables_ready = false;

static uint16_t gts_lookup_small_raw(uint32_t state, uint16_t sym) {
    if (state < GTS_LARGE_STATE_COUNT) {
        return 0;
    }
    uint32_t small_idx = state - GTS_LARGE_STATE_COUNT;
    if (small_idx >= GTS_SMALL_PARSE_TABLE_MAP_LEN) {
        return 0;
    }
    uint32_t offset = gts_small_parse_table_map[small_idx];
    if (offset >= GTS_SMALL_PARSE_TABLE_LEN) {
        return 0;
    }
    uint16_t group_count = gts_small_parse_table[offset];
    uint32_t pos = offset + 1u;
    for (uint16_t g = 0; g < group_count; g++) {
        if (pos + 1u >= GTS_SMALL_PARSE_TABLE_LEN) {
            break;
        }
        uint16_t val = gts_small_parse_table[pos];
        uint16_t count = gts_small_parse_table[pos + 1u];
        pos += 2u;
        for (uint16_t j = 0; j < count; j++) {
            if (pos >= GTS_SMALL_PARSE_TABLE_LEN) {
                break;
            }
            if (gts_small_parse_table[pos] == sym) {
                return val;
            }
            pos++;
        }
    }
    return 0;
}

static void gts_tables_init(void) {
    if (gts_tables_ready) {
        return;
    }
    memset(gts_flat_table, 0, sizeof(gts_flat_table));
    for (uint32_t s = 0; s < GTS_LARGE_STATE_COUNT && s < GTS_STATE_COUNT; s++) {
        memcpy(gts_flat_table[s], gts_parse_table[s], GTS_SYMBOL_COUNT * sizeof(uint16_t));
    }
    for (uint32_t small_idx = 0; small_idx < GTS_SMALL_PARSE_TABLE_MAP_LEN; small_idx++) {
        uint32_t state = GTS_LARGE_STATE_COUNT + small_idx;
        if (state >= GTS_STATE_COUNT) {
            break;
        }
        uint32_t offset = gts_small_parse_table_map[small_idx];
        if (offset >= GTS_SMALL_PARSE_TABLE_LEN) {
            continue;
        }
        uint16_t group_count = gts_small_parse_table[offset];
        uint32_t pos = offset + 1u;
        for (uint16_t g = 0; g < group_count; g++) {
            if (pos + 1u >= GTS_SMALL_PARSE_TABLE_LEN) {
                break;
            }
            uint16_t val = gts_small_parse_table[pos];
            uint16_t count = gts_small_parse_table[pos + 1u];
            pos += 2u;
            for (uint16_t j = 0; j < count; j++) {
                if (pos >= GTS_SMALL_PARSE_TABLE_LEN) {
                    break;
                }
                uint16_t sym = gts_small_parse_table[pos++];
                if (sym < GTS_SYMBOL_COUNT && gts_flat_table[state][sym] == 0) {
                    gts_flat_table[state][sym] = val;
                }
            }
        }
    }
    gts_tables_ready = true;
}

static inline uint16_t gts_action_index(uint32_t state, uint16_t sym) {
    if (state < GTS_STATE_COUNT && sym < GTS_SYMBOL_COUNT) {
        return gts_flat_table[state][sym];
    }
    return 0;
}

static inline gts_parse_action_entry_t gts_table_entry(uint16_t state, uint16_t sym) {
    uint16_t idx = gts_action_index(state, sym);
    if (idx < GTS_PARSE_ACTION_ENTRY_COUNT) {
        return gts_parse_action_entries[idx];
    }
    return (gts_parse_action_entry_t){0, 0, 0};
}

static inline uint32_t gts_lookup_large_goto(uint32_t state, uint16_t sym) {
    uint32_t count = GTS_LARGE_GOTO_COUNT;
    if (count == 0) {
        return 0;
    }
    uint64_t key = ((uint64_t)state << 32) | (uint64_t)sym;
    uint32_t lo = 0, hi = count;
    while (lo < hi) {
        uint32_t mid = lo + ((hi - lo) >> 1);
        if (gts_large_state_gotos[mid].key < key) {
            lo = mid + 1u;
        } else {
            hi = mid;
        }
    }
    if (lo < count && gts_large_state_gotos[lo].key == key) {
        return gts_large_state_gotos[lo].target;
    }
    return 0;
}

static inline uint16_t gts_next_state(uint16_t state, uint16_t sym) {
    if (sym >= 0xFFFEu) {
        return 0;
    }
    if (sym < GTS_TOKEN_COUNT) {
        gts_parse_action_entry_t e = gts_table_entry(state, sym);
        if (e.count > 0) {
            gts_parse_action_t a = gts_parse_actions[e.start + e.count - 1u];
            if (a.type == GTS_ACTION_SHIFT) {
                return a.extra ? state : (uint16_t)a.state;
            }
        }
        return 0;
    }
    uint32_t wide = gts_lookup_large_goto(state, sym);
    if (wide != 0) {
        return (uint16_t)wide;
    }
    uint16_t g = gts_action_index(state, sym);
    if (g == 0 && sym < GTS_SYMBOL_COUNT && gts_extra_nonterminals[sym]) {
        return state;
    }
    return g;
}

static inline bool gts_has_actions(uint16_t state, uint16_t sym) {
    return gts_action_index(state, sym) != 0;
}

static inline bool gts_is_reserved(uint16_t state, uint16_t sym) {
    if (state >= GTS_LEX_MODE_COUNT || GTS_MAX_RESERVED_WORD_SET_SIZE == 0) {
        return false;
    }
    uint32_t set_id = gts_lex_modes[state].reserved_word_set_id;
    if (set_id == 0) {
        return false;
    }
    uint32_t start = set_id * (uint32_t)GTS_MAX_RESERVED_WORD_SET_SIZE;
    uint32_t end = start + (uint32_t)GTS_MAX_RESERVED_WORD_SET_SIZE;
    if (end > GTS_RESERVED_WORD_COUNT) {
        end = GTS_RESERVED_WORD_COUNT;
    }
    for (uint32_t i = start; i < end; i++) {
        uint16_t w = gts_reserved_words[i];
        if (w == sym) {
            return true;
        }
        if (w == 0) {
            break;
        }
    }
    return false;
}

// ── Contiguous Arena Allocator (mmap-backed, O(1) reset, zero engine malloc/free) ──

static constexpr uint16_t GTS_SYM_ERROR        = 0xFFFFu;
static constexpr uint16_t GTS_SYM_ERROR_REPEAT = 0xFFFEu;

static constexpr uint16_t GTS_NODE_VISIBLE = 1u << 0;
static constexpr uint16_t GTS_NODE_NAMED   = 1u << 1;
static constexpr uint16_t GTS_NODE_EXTRA   = 1u << 2;
static constexpr uint16_t GTS_NODE_KEYWORD = 1u << 3;
static constexpr uint16_t GTS_NODE_MISSING = 1u << 4;

typedef struct {
    uint32_t padding;
    uint32_t size;
    uint32_t children_start;
    uint32_t child_count;
    uint32_t visible_child_count;
    uint32_t named_child_count;
    uint32_t visible_descendant_count;
    uint32_t error_cost;
    int32_t  dyn_prec;
    uint16_t symbol;
    uint16_t production_id;
    uint16_t parse_state;
    uint16_t flags;
} gts_cst_node_t;

static constexpr uint32_t GTS_MAX_LINKS   = 8u;
static constexpr uint32_t GTS_MAX_HEADS   = 32u;
static constexpr uint32_t GTS_MAX_SLICES  = 64u;
static constexpr uint32_t GTS_MAX_ITERS   = 64u;
static constexpr uint32_t GTS_MAX_VER_CAP = 6u;

typedef struct {
    uint32_t sub;
    int32_t  node;
} gts_stack_link_t;

typedef struct {
    gts_stack_link_t extra[GTS_MAX_LINKS - 1u];
} gts_link_overflow_t;

typedef struct {
    uint32_t link0_sub;
    int32_t  link0_node;
    uint32_t position;
    uint32_t error_cost;
    uint32_t node_count;
    int32_t  dyn_prec;
    int32_t  extra_links;
    uint16_t state;
    uint8_t  link_count;
    uint8_t  pad;
} gts_stack_node_t;

static constexpr uint8_t GTS_HEAD_ACTIVE  = 0u;
static constexpr uint8_t GTS_HEAD_HALTED  = 1u;
static constexpr uint8_t GTS_HEAD_SHIFTED = 2u;

typedef struct {
    int32_t  node;
    uint32_t node_count_at_last_error;
    uint8_t  status;
} gts_stack_head_t;

typedef struct {
    uint32_t sub_start;
    uint32_t sub_count;
    int32_t  version;
} gts_stack_slice_t;

typedef struct {
    int32_t  node;
    uint32_t sub_start;
    uint32_t sub_count;
    uint32_t non_extra_count;
} gts_stack_iter_t;

typedef struct {
    uint32_t node_id;
    uint16_t alias;
    uint8_t  is_close;
    uint8_t  need_space;
} gts_sexpr_frame_t;

typedef struct {
    uint8_t            *slab;
    size_t              slab_bytes;

    gts_cst_node_t     *nodes;
    uint32_t            node_cap;
    uint32_t            node_count;

    uint32_t           *kids;
    uint32_t            kid_cap;
    uint32_t            kid_count;

    gts_stack_node_t   *stack_nodes;
    uint32_t            stack_cap;
    uint32_t            stack_count;

    gts_link_overflow_t *link_pool;
    uint32_t             link_cap;
    uint32_t             link_count;

    uint32_t           *scratch_handles;
    uint32_t            scratch_cap;
    uint32_t            scratch_count;

    gts_sexpr_frame_t  *sexpr_stack;
    uint32_t            sexpr_stack_cap;

    char               *out_buf;
    size_t              out_cap;
    size_t              out_len;

    gts_stack_head_t    heads[GTS_MAX_HEADS];
    uint32_t            head_count;

    uint32_t            cache_tok;
    uint32_t            cache_at;
    uint32_t            finished;
    size_t              peak_used_bytes;
} gts_arena_parser_t;

static bool gts_arena_init(gts_arena_parser_t *p, uint32_t max_nodes) {
    memset(p, 0, sizeof(*p));
    p->node_cap        = max_nodes;
    p->kid_cap         = max_nodes * 3u;
    p->stack_cap       = max_nodes * 2u;
    p->link_cap        = max_nodes / 4u + 1024u;
    p->scratch_cap     = max_nodes * 2u + 4096u;
    p->sexpr_stack_cap = max_nodes + 4096u;
    p->out_cap         = (size_t)max_nodes * 24ull;

    size_t off = 0;
    #define GTS_ALIGN64(x) (((size_t)(x) + 63ull) & ~63ull)

    size_t off_nodes   = off; off = GTS_ALIGN64(off + (size_t)p->node_cap * sizeof(gts_cst_node_t));
    size_t off_kids    = off; off = GTS_ALIGN64(off + (size_t)p->kid_cap * sizeof(uint32_t));
    size_t off_stack   = off; off = GTS_ALIGN64(off + (size_t)p->stack_cap * sizeof(gts_stack_node_t));
    size_t off_links   = off; off = GTS_ALIGN64(off + (size_t)p->link_cap * sizeof(gts_link_overflow_t));
    size_t off_scratch = off; off = GTS_ALIGN64(off + (size_t)p->scratch_cap * sizeof(uint32_t));
    size_t off_sexpr   = off; off = GTS_ALIGN64(off + (size_t)p->sexpr_stack_cap * sizeof(gts_sexpr_frame_t));
    size_t off_out     = off; off = GTS_ALIGN64(off + p->out_cap);
    #undef GTS_ALIGN64

    void *mem = mmap(nullptr, off, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (mem == MAP_FAILED) {
        return false;
    }
    p->slab            = (uint8_t *)mem;
    p->slab_bytes      = off;
    p->nodes           = (gts_cst_node_t *)(p->slab + off_nodes);
    p->kids            = (uint32_t *)(p->slab + off_kids);
    p->stack_nodes     = (gts_stack_node_t *)(p->slab + off_stack);
    p->link_pool       = (gts_link_overflow_t *)(p->slab + off_links);
    p->scratch_handles = (uint32_t *)(p->slab + off_scratch);
    p->sexpr_stack     = (gts_sexpr_frame_t *)(p->slab + off_sexpr);
    p->out_buf         = (char *)(p->slab + off_out);
    p->node_count      = 1u;
    return true;
}

static void gts_arena_destroy(gts_arena_parser_t *p) {
    if (p->slab && p->slab_bytes > 0) {
        munmap(p->slab, p->slab_bytes);
    }
    memset(p, 0, sizeof(*p));
}

static inline void gts_arena_reset(gts_arena_parser_t *p) {
    size_t used = (size_t)p->node_count * sizeof(gts_cst_node_t) +
                  (size_t)p->kid_count * sizeof(uint32_t) +
                  (size_t)p->stack_count * sizeof(gts_stack_node_t) +
                  (size_t)p->link_count * sizeof(gts_link_overflow_t) +
                  p->out_len;
    if (used > p->peak_used_bytes) {
        p->peak_used_bytes = used;
    }
    p->node_count    = 1u;
    p->kid_count     = 0u;
    p->stack_count   = 0u;
    p->link_count    = 0u;
    p->scratch_count = 0u;
    p->out_len       = 0u;
    p->head_count    = 0u;
    p->cache_tok     = 0u;
    p->cache_at      = UINT32_MAX;
    p->finished      = 0u;
}

static inline gts_symbol_meta_t gts_meta(uint16_t sym) {
    if (sym == GTS_SYM_ERROR) {
        return (gts_symbol_meta_t){1, 1, 0};
    }
    if (sym == GTS_SYM_ERROR_REPEAT || sym >= GTS_SYMBOL_COUNT) {
        return (gts_symbol_meta_t){0, 0, 0};
    }
    return gts_symbol_metadata[sym];
}

static inline uint16_t gts_alias_at(uint16_t prod_id, uint32_t structural_idx) {
    uint32_t slice_cnt = GTS_ALIAS_SEQ_SLICE_COUNT;
    if (prod_id == 0 || (uint32_t)prod_id >= slice_cnt) {
        return 0;
    }
    gts_slice16_t sl = gts_alias_seq_slices[prod_id];
    if (structural_idx >= sl.length) {
        return 0;
    }
    return gts_alias_seq_entries[sl.start + structural_idx];
}

static inline uint32_t gts_new_leaf(gts_arena_parser_t *p, uint16_t sym, uint32_t padding, uint32_t size, uint16_t parse_state, bool is_keyword) {
    if (p->node_count >= p->node_cap) {
        return 0;
    }
    uint32_t id = p->node_count++;
    gts_symbol_meta_t m = gts_meta(sym);
    uint16_t fl = 0;
    if (m.visible) fl |= GTS_NODE_VISIBLE;
    if (m.named)   fl |= GTS_NODE_NAMED;
    if (sym == 0)  fl |= GTS_NODE_EXTRA;
    if (is_keyword) fl |= GTS_NODE_KEYWORD;
    p->nodes[id] = (gts_cst_node_t){
        .padding     = padding,
        .size        = size,
        .symbol      = sym,
        .parse_state = parse_state,
        .flags       = fl,
    };
    return id;
}

static inline uint32_t gts_clone_leaf_with_extra(gts_arena_parser_t *p, uint32_t h, bool extra) {
    if (h == 0) return 0;
    const gts_cst_node_t *src = &p->nodes[h];
    bool cur_extra = (src->flags & GTS_NODE_EXTRA) != 0;
    if (src->child_count != 0 || cur_extra == extra) {
        return h;
    }
    if (p->node_count >= p->node_cap) return h;
    uint32_t id = p->node_count++;
    p->nodes[id] = *src;
    if (extra) {
        p->nodes[id].flags |= GTS_NODE_EXTRA;
    } else {
        p->nodes[id].flags &= (uint16_t)~GTS_NODE_EXTRA;
    }
    return id;
}

static inline uint32_t gts_clone_leaf_with_sym(gts_arena_parser_t *p, uint32_t h, uint16_t sym) {
    if (h == 0 || p->node_count >= p->node_cap) return h;
    uint32_t id = p->node_count++;
    p->nodes[id] = p->nodes[h];
    p->nodes[id].symbol = sym;
    gts_symbol_meta_t m = gts_meta(sym);
    p->nodes[id].flags &= (uint16_t)~(GTS_NODE_VISIBLE | GTS_NODE_NAMED);
    if (m.visible) p->nodes[id].flags |= GTS_NODE_VISIBLE;
    if (m.named)   p->nodes[id].flags |= GTS_NODE_NAMED;
    return id;
}

static void gts_summarize_children(const gts_arena_parser_t *p, gts_cst_node_t *self, const uint32_t *kids, uint32_t count) {
    self->visible_child_count = 0;
    self->named_child_count = 0;
    self->visible_descendant_count = 0;
    self->error_cost = 0;
    self->dyn_prec = 0;
    if (count == 0) {
        self->padding = 0;
        self->size = 0;
        return;
    }
    uint32_t structural = 0;
    for (uint32_t i = 0; i < count; i++) {
        const gts_cst_node_t *c = &p->nodes[kids[i]];
        if (i == 0) {
            self->padding = c->padding;
            self->size = c->size;
        } else {
            self->size += c->padding + c->size;
        }
        self->error_cost += c->error_cost;
        if (c->child_count > 0) {
            self->dyn_prec += c->dyn_prec;
            self->visible_descendant_count += c->visible_descendant_count;
        }
        bool cextra = (c->flags & GTS_NODE_EXTRA) != 0;
        uint16_t alias = (!cextra && c->symbol != 0) ? gts_alias_at(self->production_id, structural) : 0;
        if (alias != 0) {
            self->visible_descendant_count++;
            self->visible_child_count++;
            if (gts_meta(alias).named) {
                self->named_child_count++;
            }
        } else if (c->flags & GTS_NODE_VISIBLE) {
            self->visible_descendant_count++;
            self->visible_child_count++;
            if (c->flags & GTS_NODE_NAMED) {
                self->named_child_count++;
            }
        } else if (c->child_count > 0) {
            self->visible_child_count += c->visible_child_count;
            self->named_child_count += c->named_child_count;
        }
        if (!cextra) {
            structural++;
        }
    }
}

static uint32_t gts_new_node(gts_arena_parser_t *p, uint16_t sym, const uint32_t *children, uint32_t count, uint16_t prod_id) {
    if (p->node_count >= p->node_cap || p->kid_count + count > p->kid_cap) {
        return 0;
    }
    uint32_t id = p->node_count++;
    uint32_t start = p->kid_count;
    if (count > 0) {
        memcpy(&p->kids[start], children, count * sizeof(uint32_t));
        p->kid_count += count;
    }
    gts_symbol_meta_t m = gts_meta(sym);
    uint16_t fl = 0;
    if (m.visible) fl |= GTS_NODE_VISIBLE;
    if (m.named)   fl |= GTS_NODE_NAMED;
    gts_cst_node_t *nd = &p->nodes[id];
    *nd = (gts_cst_node_t){
        .children_start = start,
        .child_count    = count,
        .symbol         = sym,
        .production_id  = prod_id,
        .flags          = fl,
    };
    gts_summarize_children(p, nd, children, count);
    return id;
}

// ── UTF-8 Decoder & Table-Driven Lexer DFA (Main + Keyword DFA) ──

typedef struct {
    uint16_t symbol;
    bool     builtin_end;
    bool     dropped_immediate;
    uint32_t start_byte;
    uint32_t end_byte;
} gts_lex_tok_t;

static inline int32_t gts_decode_utf8(const uint8_t *s, size_t rem, uint32_t *out_len) {
    uint8_t b0 = s[0];
    if (b0 < 0x80u) {
        *out_len = 1u;
        return (int32_t)b0;
    }
    if ((b0 & 0xE0u) == 0xC0u && rem >= 2u) {
        uint8_t b1 = s[1];
        if ((b1 & 0xC0u) == 0x80u) {
            int32_t cp = ((int32_t)(b0 & 0x1Fu) << 6) | (int32_t)(b1 & 0x3Fu);
            if (cp >= 0x80) { *out_len = 2u; return cp; }
        }
    } else if ((b0 & 0xF0u) == 0xE0u && rem >= 3u) {
        uint8_t b1 = s[1], b2 = s[2];
        if ((b1 & 0xC0u) == 0x80u && (b2 & 0xC0u) == 0x80u) {
            int32_t cp = ((int32_t)(b0 & 0x0Fu) << 12) | ((int32_t)(b1 & 0x3Fu) << 6) | (int32_t)(b2 & 0x3Fu);
            if (cp >= 0x800 && (cp < 0xD800 || cp > 0xDFFF)) { *out_len = 3u; return cp; }
        }
    } else if ((b0 & 0xF8u) == 0xF0u && rem >= 4u) {
        uint8_t b1 = s[1], b2 = s[2], b3 = s[3];
        if ((b1 & 0xC0u) == 0x80u && (b2 & 0xC0u) == 0x80u && (b3 & 0xC0u) == 0x80u) {
            int32_t cp = ((int32_t)(b0 & 0x07u) << 18) | ((int32_t)(b1 & 0x3Fu) << 12) | ((int32_t)(b2 & 0x3Fu) << 6) | (int32_t)(b3 & 0x3Fu);
            if (cp >= 0x10000 && cp <= 0x10FFFF) { *out_len = 4u; return cp; }
        }
    }
    *out_len = 1u;
    return -1;
}

static bool gts_scan_dfa(
    const gts_lex_state_t *states,
    uint32_t state_count,
    const gts_lex_trans_t *trans,
    const int16_t (*ascii)[128],
    const uint8_t *src,
    uint32_t len,
    uint32_t start_state,
    uint32_t start_pos,
    bool allow_bom,
    bool check_immediate,
    bool disallow_immediate,
    gts_lex_tok_t *out
) {
    if (state_count == 0 || start_state >= state_count) {
        *out = (gts_lex_tok_t){0};
        return false;
    }
    int32_t cur_state = (int32_t)start_state;
    uint32_t scan_pos = start_pos;
    if (allow_bom && start_pos == 0 && len >= 3u && src[0] == 0xEFu && src[1] == 0xBBu && src[2] == 0xBFu) {
        scan_pos = 3u;
    }
    uint32_t token_start_pos = scan_pos;

    int64_t  accept_pos = -1;
    uint32_t accept_start_pos = 0;
    uint16_t accept_sym = 0;
    bool     accept_skip = false;
    bool     accept_end = false;
    int16_t  best_prio = 32767;
    bool     dropped_imm = false;
    uint32_t eof_hops = 0;

    while (cur_state >= 0 && (uint32_t)cur_state < state_count) {
        const gts_lex_state_t *st = &states[cur_state];
        uint8_t fl = st->flags;
        if (st->accept_token > 0 || (fl & (GTS_LEX_FLAG_SKIP | GTS_LEX_FLAG_ACCEPT_END)) != 0 ||
            ((fl & GTS_LEX_FLAG_ACCEPT_EOF) != 0 && scan_pos >= len)) {
            uint32_t imm_cnt = GTS_IMMEDIATE_TOKEN_COUNT;
            bool is_imm = check_immediate && st->accept_token > 0 &&
                          (uint32_t)st->accept_token < imm_cnt &&
                          gts_immediate_tokens[st->accept_token] != 0;
            int16_t prio = st->accept_priority;
            bool wins = (accept_pos < 0) ||
                        ((uint32_t)accept_pos == accept_start_pos && scan_pos > token_start_pos) ||
                        (prio < best_prio) ||
                        (prio == best_prio && scan_pos >= (uint32_t)accept_pos);
            if (is_imm && (disallow_immediate || token_start_pos > start_pos)) {
                if (wins && token_start_pos > start_pos) {
                    dropped_imm = true;
                }
            } else if (wins) {
                accept_pos       = (int64_t)scan_pos;
                accept_start_pos = token_start_pos;
                accept_sym       = st->accept_token;
                accept_skip      = (fl & GTS_LEX_FLAG_SKIP) != 0;
                accept_end       = (fl & GTS_LEX_FLAG_ACCEPT_END) != 0;
                best_prio        = prio;
            }
        }

        if (scan_pos >= len) {
            if (eof_hops > state_count) {
                break;
            }
            if (st->eof_state >= 0) {
                cur_state = st->eof_state;
                eof_hops++;
                if (cur_state >= 0 && (uint32_t)cur_state < state_count) {
                    const gts_lex_state_t *tg = &states[cur_state];
                    if (tg->accept_token == 0 && (tg->flags & GTS_LEX_FLAG_SKIP) == 0) {
                        accept_pos       = (int64_t)scan_pos;
                        accept_start_pos = token_start_pos;
                        accept_sym       = 0;
                        accept_skip      = false;
                        accept_end       = (tg->flags & GTS_LEX_FLAG_ACCEPT_END) != 0;
                        best_prio        = tg->accept_priority;
                    }
                }
                continue;
            }
            int32_t nul_next = -1;
            for (uint32_t ti = 0; ti < st->trans_len; ti++) {
                const gts_lex_trans_t *tr = &trans[st->trans_start + ti];
                if (0 >= tr->lo && 0 <= tr->hi) {
                    if (!tr->skip) nul_next = tr->next_state;
                    break;
                }
            }
            if (nul_next < 0) {
                nul_next = st->default_state;
            }
            if (nul_next < 0) {
                break;
            }
            eof_hops++;
            cur_state = nul_next;
            continue;
        }

        eof_hops = 0;
        uint8_t b0 = src[scan_pos];
        int32_t next_state = -1;
        bool skip_trans = false;
        uint32_t char_len = 1u;

        if (b0 < 0x80u) {
            int16_t v = ascii[cur_state][b0];
            if (v != 0x7fff) {
                next_state = (int32_t)(v & 0x7fff);
                skip_trans = (v < 0);
            }
            if (next_state < 0 && st->default_state >= 0) {
                next_state = st->default_state;
                skip_trans = false;
            }
            if (next_state < 0) {
                break;
            }
            scan_pos++;
            if (next_state == cur_state && v != 0x7fff &&
                (!skip_trans || (st->accept_token == 0 && (fl & (GTS_LEX_FLAG_SKIP | GTS_LEX_FLAG_ACCEPT_END)) == 0))) {
                const int16_t *row = ascii[cur_state];
                while (scan_pos < len) {
                    uint8_t nb = src[scan_pos];
                    if (nb >= 0x80u || row[nb] != v) {
                        break;
                    }
                    scan_pos++;
                }
            }
        } else {
            int32_t cp = gts_decode_utf8(src + scan_pos, len - scan_pos, &char_len);
            for (uint32_t ti = 0; ti < st->trans_len; ti++) {
                const gts_lex_trans_t *tr = &trans[st->trans_start + ti];
                if (cp >= tr->lo && cp <= tr->hi) {
                    next_state = tr->next_state;
                    skip_trans = (tr->skip != 0);
                    break;
                }
            }
            if (next_state < 0 && cp < 0) {
                for (uint32_t ti = 0; ti < st->trans_len; ti++) {
                    const gts_lex_trans_t *tr = &trans[st->trans_start + ti];
                    if (tr->hi >= 0x10ffff) {
                        next_state = tr->next_state;
                        skip_trans = (tr->skip != 0);
                        break;
                    }
                }
            }
            if (next_state < 0 && st->default_state >= 0) {
                next_state = st->default_state;
                skip_trans = false;
            }
            if (next_state < 0) {
                break;
            }
            scan_pos += char_len;
        }

        if (skip_trans) {
            token_start_pos = scan_pos;
            if (accept_skip) {
                accept_pos  = -1;
                accept_sym  = 0;
                accept_skip = false;
                accept_end  = false;
            } else if (accept_pos >= 0) {
                accept_start_pos = (uint32_t)accept_pos;
            }
        }
        cur_state = next_state;
    }

    if (accept_pos < 0 && eof_hops > 0) {
        accept_pos       = (int64_t)scan_pos;
        accept_start_pos = token_start_pos;
        accept_sym       = 0;
        accept_skip      = true;
    }
    if (accept_pos < 0) {
        *out = (gts_lex_tok_t){0};
        return false;
    }
    *out = (gts_lex_tok_t){
        .symbol            = accept_skip ? (uint16_t)0 : accept_sym,
        .builtin_end       = accept_end,
        .dropped_immediate = dropped_imm,
        .start_byte        = accept_start_pos,
        .end_byte          = (uint32_t)accept_pos,
    };
    return true;
}

static bool gts_follows_whitespace(const gts_arena_parser_t *p, uint32_t version, const uint8_t *src, uint32_t len, uint32_t pos) {
    if (pos == 0 || pos > len) {
        return false;
    }
    uint8_t ch = src[pos - 1u];
    if (ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' && ch != '\v' && ch != '\f') {
        return false;
    }
    for (int32_t n = p->heads[version].node; n >= 0 && p->stack_nodes[n].link_count > 0; n = p->stack_nodes[n].link0_node) {
        uint32_t sub = p->stack_nodes[n].link0_sub;
        if (sub == 0) return false;
        const gts_cst_node_t *nd = &p->nodes[sub];
        if (nd->size > 0) {
            return (nd->flags & GTS_NODE_EXTRA) != 0;
        }
        if (nd->padding > 0) {
            return false;
        }
    }
    return false;
}

static bool gts_lex(gts_arena_parser_t *p, uint32_t version, uint16_t parse_state, const uint8_t *src, uint32_t len, uint32_t *out_handle) {
    if (parse_state >= GTS_LEX_MODE_COUNT) {
        return false;
    }
    gts_lex_mode_t mode = gts_lex_modes[parse_state];
    if (mode.no_lookahead) {
        *out_handle = 0;
        return true;
    }
    uint32_t start_pos = p->stack_nodes[p->heads[version].node].position;
    uint32_t pos = start_pos;
    bool error_mode = (parse_state == 0);
    gts_lex_tok_t tok = {0};

retry:
    for (;;) {
        uint32_t after_ws = mode.after_ws_lex_state;
        uint32_t imm_cnt  = GTS_IMMEDIATE_TOKEN_COUNT;
        bool followed_ws  = (after_ws != 0 || imm_cnt > 0) &&
                            (pos > start_pos || gts_follows_whitespace(p, version, src, len, pos));
        uint32_t lex_idx = (after_ws != 0 && followed_ws) ? after_ws : mode.lex_state;
        bool lexed = gts_scan_dfa(
            gts_lex_states, GTS_LEX_STATE_COUNT, gts_lex_trans, gts_lex_ascii,
            src, len, lex_idx, pos, true, true, followed_ws, &tok
        );

        if (after_ws != 0 && !followed_ws) {
            if (lexed && (tok.start_byte > pos || tok.dropped_immediate)) {
                gts_lex_tok_t after_tok = {0};
                bool after_ok = gts_scan_dfa(
                    gts_lex_states, GTS_LEX_STATE_COUNT, gts_lex_trans, gts_lex_ascii,
                    src, len, after_ws, pos, true, true, followed_ws, &after_tok
                );
                if (tok.start_byte > pos) {
                    if (after_ok) {
                        tok = after_tok;
                    } else {
                        lexed = false;
                    }
                } else if (after_ok && (after_tok.end_byte > after_tok.start_byte || after_tok.builtin_end)) {
                    tok = after_tok;
                }
            } else if (!lexed) {
                gts_lex_tok_t after_tok = {0};
                bool after_ok = gts_scan_dfa(
                    gts_lex_states, GTS_LEX_STATE_COUNT, gts_lex_trans, gts_lex_ascii,
                    src, len, after_ws, pos, true, true, followed_ws, &after_tok
                );
                if (after_ok && after_tok.start_byte > pos) {
                    tok = after_tok;
                    lexed = true;
                }
            }
        }

        if (lexed && (uint32_t)tok.symbol < imm_cnt && gts_immediate_tokens[tok.symbol] &&
            (tok.start_byte > start_pos || followed_ws)) {
            lexed = false;
        }
        if (!lexed && error_mode && pos >= len) {
            lexed = true;
            tok = (gts_lex_tok_t){ .start_byte = pos, .end_byte = pos };
        }
        if (lexed && pos >= len) {
            if (tok.symbol == 0) {
                tok = (gts_lex_tok_t){ .start_byte = pos, .end_byte = pos };
            }
            break;
        }
        if (!lexed) {
            if (!error_mode) {
                error_mode = true;
                mode = gts_lex_modes[0];
                pos = start_pos;
                goto retry;
            }
            return false;
        }
        if (tok.symbol == 0 && !tok.builtin_end) {
            if (tok.end_byte <= pos) {
                return false;
            }
            pos = tok.end_byte;
            continue;
        }
        break;
    }

    uint16_t sym = tok.symbol;
    bool is_keyword = false;
    if (sym == GTS_KEYWORD_CAPTURE_TOKEN && sym != 0 && GTS_KW_LEX_STATE_COUNT > 0) {
        gts_lex_tok_t kw_tok = {0};
        bool kw_ok = gts_scan_dfa(
            gts_kw_lex_states, GTS_KW_LEX_STATE_COUNT, gts_kw_lex_trans, gts_kw_lex_ascii,
            src, len, 0, tok.start_byte, false, false, false, &kw_tok
        );
        if (kw_ok && (kw_tok.symbol != 0 || kw_tok.builtin_end)) {
            is_keyword = true;
            if (kw_tok.end_byte == tok.end_byte && (gts_has_actions(parse_state, kw_tok.symbol) || gts_is_reserved(parse_state, kw_tok.symbol))) {
                sym = kw_tok.symbol;
            }
        }
    }

    uint32_t padding = tok.start_byte - start_pos;
    uint32_t size    = tok.end_byte - tok.start_byte;
    uint32_t leaf    = gts_new_leaf(p, sym, padding, size, parse_state, is_keyword);
    if (leaf == 0) {
        return false;
    }
    *out_handle = leaf;
    return true;
}

// ── Graph-Structured Stack (GSS) & Fast Single-Head LR/GLR Parser ──

static inline gts_stack_link_t gts_stack_get_link(const gts_arena_parser_t *p, int32_t node_id, uint8_t idx) {
    const gts_stack_node_t *n = &p->stack_nodes[node_id];
    if (idx == 0) {
        return (gts_stack_link_t){ .sub = n->link0_sub, .node = n->link0_node };
    }
    return p->link_pool[n->extra_links - 1].extra[idx - 1u];
}

static inline uint32_t gts_subtree_node_count(const gts_arena_parser_t *p, uint32_t sub) {
    if (sub == 0) return 0;
    const gts_cst_node_t *r = &p->nodes[sub];
    uint32_t c = (r->child_count > 0) ? r->visible_descendant_count : 0u;
    if (r->flags & GTS_NODE_VISIBLE) c++;
    if (r->symbol == GTS_SYM_ERROR_REPEAT) c++;
    return c;
}

static int32_t gts_stack_node_new(gts_arena_parser_t *p, int32_t prev, uint32_t sub, uint16_t state) {
    if (p->stack_count >= p->stack_cap) {
        return -1;
    }
    int32_t id = (int32_t)p->stack_count++;
    gts_stack_node_t *nd = &p->stack_nodes[id];
    nd->state = state;
    nd->extra_links = 0;
    if (prev < 0) {
        nd->link_count = 0;
        nd->link0_sub  = 0;
        nd->link0_node = -1;
        nd->position   = 0;
        nd->error_cost = 0;
        nd->node_count = 0;
        nd->dyn_prec   = 0;
    } else {
        const gts_stack_node_t *pn = &p->stack_nodes[prev];
        nd->link_count = 1;
        nd->link0_sub  = sub;
        nd->link0_node = prev;
        nd->position   = pn->position;
        nd->error_cost = pn->error_cost;
        nd->node_count = pn->node_count;
        nd->dyn_prec   = pn->dyn_prec;
        if (sub != 0) {
            const gts_cst_node_t *r = &p->nodes[sub];
            nd->position   += r->padding + r->size;
            nd->error_cost += r->error_cost;
            nd->node_count += gts_subtree_node_count(p, sub);
            if (r->child_count > 0) {
                nd->dyn_prec += r->dyn_prec;
            }
        }
    }
    return id;
}

static bool gts_stack_push(gts_arena_parser_t *p, uint32_t version, uint32_t sub, uint16_t state) {
    int32_t n = gts_stack_node_new(p, p->heads[version].node, sub, state);
    if (n < 0) return false;
    if (sub == 0) {
        p->heads[version].node_count_at_last_error = p->stack_nodes[n].node_count;
    }
    p->heads[version].node = n;
    return true;
}

static bool gts_subtree_equiv(const gts_arena_parser_t *p, uint32_t left, uint32_t right) {
    if (left == right) return true;
    if (left == 0 || right == 0) return false;
    const gts_cst_node_t *l = &p->nodes[left];
    const gts_cst_node_t *r = &p->nodes[right];
    if (l->symbol != r->symbol) return false;
    if (l->error_cost > 0 && r->error_cost > 0) return true;
    return l->padding == r->padding && l->size == r->size &&
           l->child_count == r->child_count &&
           ((l->flags & GTS_NODE_EXTRA) == (r->flags & GTS_NODE_EXTRA));
}

static void gts_stack_add_link(gts_arena_parser_t *p, int32_t self_id, gts_stack_link_t link) {
    if (link.node == self_id) return;
    gts_stack_node_t *self = &p->stack_nodes[self_id];
    for (uint8_t i = 0; i < self->link_count; i++) {
        gts_stack_link_t ex = gts_stack_get_link(p, self_id, i);
        if (gts_subtree_equiv(p, ex.sub, link.sub)) {
            if (ex.node == link.node) {
                int32_t ldp = (link.sub != 0) ? p->nodes[link.sub].dyn_prec : 0;
                int32_t edp = (ex.sub != 0) ? p->nodes[ex.sub].dyn_prec : 0;
                if (ldp > edp) {
                    if (i == 0) {
                        self->link0_sub = link.sub;
                    } else {
                        p->link_pool[self->extra_links - 1].extra[i - 1u].sub = link.sub;
                    }
                    self->dyn_prec = p->stack_nodes[link.node].dyn_prec + ldp;
                }
                return;
            }
            const gts_stack_node_t *en = &p->stack_nodes[ex.node];
            const gts_stack_node_t *ln = &p->stack_nodes[link.node];
            if (en->state == ln->state && en->position == ln->position && en->error_cost == ln->error_cost) {
                uint8_t lc = ln->link_count;
                for (uint8_t j = 0; j < lc; j++) {
                    gts_stack_add_link(p, ex.node, gts_stack_get_link(p, link.node, j));
                }
                int32_t dp = p->stack_nodes[link.node].dyn_prec + ((link.sub != 0) ? p->nodes[link.sub].dyn_prec : 0);
                if (dp > p->stack_nodes[self_id].dyn_prec) {
                    p->stack_nodes[self_id].dyn_prec = dp;
                }
                return;
            }
        }
    }
    if (self->link_count >= GTS_MAX_LINKS) return;
    uint32_t nc = p->stack_nodes[link.node].node_count + gts_subtree_node_count(p, link.sub);
    int32_t  dp = p->stack_nodes[link.node].dyn_prec + ((link.sub != 0) ? p->nodes[link.sub].dyn_prec : 0);
    if (self->link_count == 0) {
        self->link0_sub  = link.sub;
        self->link0_node = link.node;
    } else {
        if (self->extra_links == 0) {
            if (p->link_count >= p->link_cap) return;
            self->extra_links = (int32_t)(++p->link_count);
        }
        p->link_pool[self->extra_links - 1].extra[self->link_count - 1u] = link;
    }
    self->link_count++;
    if (nc > self->node_count) self->node_count = nc;
    if (dp > self->dyn_prec)   self->dyn_prec = dp;
}

static void gts_remove_version(gts_arena_parser_t *p, uint32_t v) {
    if (v >= p->head_count) return;
    for (uint32_t i = v + 1u; i < p->head_count; i++) {
        p->heads[i - 1u] = p->heads[i];
    }
    p->head_count--;
}

static void gts_renumber_version(gts_arena_parser_t *p, uint32_t v1, uint32_t v2) {
    if (v1 == v2 || v1 >= p->head_count || v2 >= p->head_count) return;
    p->heads[v2] = p->heads[v1];
    gts_remove_version(p, v1);
}

static int32_t gts_add_version(gts_arena_parser_t *p, uint32_t orig, int32_t node) {
    if (p->head_count >= GTS_MAX_HEADS) return -1;
    uint32_t idx = p->head_count++;
    p->heads[idx] = (gts_stack_head_t){
        .node = node,
        .node_count_at_last_error = p->heads[orig].node_count_at_last_error,
        .status = GTS_HEAD_ACTIVE,
    };
    return (int32_t)idx;
}

static bool gts_merge_versions(gts_arena_parser_t *p, uint32_t v1, uint32_t v2) {
    gts_stack_head_t *h1 = &p->heads[v1];
    gts_stack_head_t *h2 = &p->heads[v2];
    if (h1->status != GTS_HEAD_ACTIVE || h2->status != GTS_HEAD_ACTIVE) return false;
    const gts_stack_node_t *n1 = &p->stack_nodes[h1->node];
    const gts_stack_node_t *n2 = &p->stack_nodes[h2->node];
    if (n1->state != n2->state || n1->position != n2->position || n1->error_cost != n2->error_cost) {
        return false;
    }
    int32_t id1 = h1->node, id2 = h2->node;
    uint8_t lc2 = n2->link_count;
    for (uint8_t i = 0; i < lc2; i++) {
        gts_stack_add_link(p, id1, gts_stack_get_link(p, id2, i));
    }
    if (p->stack_nodes[id1].state == 0) {
        h1->node_count_at_last_error = p->stack_nodes[id1].node_count;
    }
    gts_remove_version(p, v2);
    return true;
}

static int gts_compare_trees(const gts_arena_parser_t *p, uint32_t left, uint32_t right) {
    uint32_t pair_stack[256];
    uint32_t sp = 0;
    pair_stack[sp++] = left;
    pair_stack[sp++] = right;
    while (sp >= 2u) {
        uint32_t r = pair_stack[--sp];
        uint32_t l = pair_stack[--sp];
        if (l == r) continue;
        const gts_cst_node_t *ln = &p->nodes[l];
        const gts_cst_node_t *rn = &p->nodes[r];
        if (ln->symbol < rn->symbol) return -1;
        if (rn->symbol < ln->symbol) return 1;
        if (ln->child_count < rn->child_count) return -1;
        if (rn->child_count < ln->child_count) return 1;
        for (uint32_t i = ln->child_count; i > 0; i--) {
            if (sp + 2u <= 256u) {
                pair_stack[sp++] = p->kids[ln->children_start + i - 1u];
                pair_stack[sp++] = p->kids[rn->children_start + i - 1u];
            }
        }
    }
    return 0;
}

static bool gts_select_tree(const gts_arena_parser_t *p, uint32_t left, uint32_t right) {
    if (left == 0) return true;
    if (right == 0) return false;
    const gts_cst_node_t *ln = &p->nodes[left];
    const gts_cst_node_t *rn = &p->nodes[right];
    if (rn->error_cost < ln->error_cost) return true;
    if (ln->error_cost < rn->error_cost) return false;
    if (rn->dyn_prec > ln->dyn_prec) return true;
    if (ln->dyn_prec > rn->dyn_prec) return false;
    if (ln->error_cost > 0) return true;
    return gts_compare_trees(p, left, right) == 1;
}

static uint32_t gts_stack_iter(gts_arena_parser_t *p, uint32_t version, bool pop_all, uint32_t goal, gts_stack_slice_t *slices) {
    uint32_t slice_count = 0;
    gts_stack_iter_t iters[GTS_MAX_ITERS];
    uint32_t iter_count = 1u;
    iters[0] = (gts_stack_iter_t){
        .node = p->heads[version].node,
        .sub_start = p->scratch_count,
        .sub_count = 0,
        .non_extra_count = 0,
    };

    while (iter_count > 0) {
        uint32_t size = iter_count;
        for (uint32_t i = 0; i < size; i++) {
            int32_t node = iters[i].node;
            bool pop  = pop_all ? (p->stack_nodes[node].link_count == 0) : (iters[i].non_extra_count == goal);
            bool stop = pop || (p->stack_nodes[node].link_count == 0);
            if (pop && slice_count < GTS_MAX_SLICES) {
                uint32_t cnt = iters[i].sub_count;
                uint32_t rev_start = p->scratch_count;
                if (rev_start + cnt <= p->scratch_cap) {
                    for (uint32_t k = 0; k < cnt; k++) {
                        p->scratch_handles[rev_start + k] = p->scratch_handles[iters[i].sub_start + cnt - 1u - k];
                    }
                    p->scratch_count += cnt;
                    int32_t found_pos = -1;
                    int32_t found_ver = -1;
                    for (int32_t s = (int32_t)slice_count - 1; s >= 0; s--) {
                        int32_t sv = slices[s].version;
                        if (p->heads[sv].node == node) {
                            found_pos = s;
                            found_ver = sv;
                            break;
                        }
                    }
                    if (found_pos >= 0) {
                        for (int32_t s = (int32_t)slice_count; s > found_pos + 1; s--) {
                            slices[s] = slices[s - 1];
                        }
                        slices[found_pos + 1] = (gts_stack_slice_t){ .sub_start = rev_start, .sub_count = cnt, .version = found_ver };
                        slice_count++;
                    } else {
                        int32_t nv = gts_add_version(p, version, node);
                        if (nv >= 0) {
                            slices[slice_count++] = (gts_stack_slice_t){ .sub_start = rev_start, .sub_count = cnt, .version = nv };
                        }
                    }
                }
            }
            if (stop) {
                for (uint32_t k = i + 1u; k < iter_count; k++) {
                    iters[k - 1u] = iters[k];
                }
                iter_count--;
                i--;
                size--;
                continue;
            }
            uint8_t lc = p->stack_nodes[node].link_count;
            gts_stack_iter_t base_it = iters[i];
            for (uint8_t j = 1u; j <= lc; j++) {
                gts_stack_iter_t *next_it = nullptr;
                gts_stack_link_t link;
                if (j == lc) {
                    link = gts_stack_get_link(p, node, 0);
                    next_it = &iters[i];
                    *next_it = base_it;
                } else {
                    if (iter_count >= GTS_MAX_ITERS) continue;
                    link = gts_stack_get_link(p, node, j);
                    next_it = &iters[iter_count++];
                    *next_it = base_it;
                }
                uint32_t new_start = p->scratch_count;
                if (new_start + next_it->sub_count + 1u > p->scratch_cap) continue;
                if (next_it->sub_count > 0) {
                    memcpy(&p->scratch_handles[new_start], &p->scratch_handles[next_it->sub_start], next_it->sub_count * sizeof(uint32_t));
                }
                next_it->sub_start = new_start;
                next_it->node = link.node;
                if (link.sub != 0) {
                    p->scratch_handles[new_start + next_it->sub_count] = link.sub;
                    next_it->sub_count++;
                    if ((p->nodes[link.sub].flags & GTS_NODE_EXTRA) == 0) {
                        next_it->non_extra_count++;
                    }
                } else {
                    next_it->non_extra_count++;
                }
                p->scratch_count = new_start + next_it->sub_count;
            }
        }
    }
    return slice_count;
}

static bool gts_reduce_linear_inplace(
    gts_arena_parser_t *p,
    uint16_t sym,
    uint32_t count,
    int16_t dyn_prec,
    uint16_t prod_id,
    bool end_of_nt_extra
) {
    if (count == 0) return false;
    int32_t node = p->heads[0].node;
    uint32_t local_buf[32];
    uint32_t *subs = local_buf;
    uint32_t cap_subs = 32u;
    uint32_t scratch_mark = p->scratch_count;
    uint32_t n_subs = 0;

    for (uint32_t non_extra = 0; non_extra < count; ) {
        const gts_stack_node_t *nd = &p->stack_nodes[node];
        if (nd->link_count != 1u || nd->link0_sub == 0) {
            p->scratch_count = scratch_mark;
            return false;
        }
        uint32_t sub = nd->link0_sub;
        if (n_subs >= cap_subs) {
            if (subs == local_buf) {
                uint32_t rem = p->scratch_cap - p->scratch_count;
                if (rem < 256u) { p->scratch_count = scratch_mark; return false; }
                subs = &p->scratch_handles[p->scratch_count];
                memcpy(subs, local_buf, n_subs * sizeof(uint32_t));
                cap_subs = rem;
            } else {
                p->scratch_count = scratch_mark;
                return false;
            }
        }
        subs[n_subs++] = sub;
        if ((p->nodes[sub].flags & GTS_NODE_EXTRA) == 0) {
            non_extra++;
        }
        node = nd->link0_node;
    }

    for (uint32_t a = 0, b = n_subs - 1u; a < b; a++, b--) {
        uint32_t tmp = subs[a];
        subs[a] = subs[b];
        subs[b] = tmp;
    }

    uint32_t child_len = n_subs;
    while (child_len > 0 && (p->nodes[subs[child_len - 1u]].flags & GTS_NODE_EXTRA) != 0) {
        child_len--;
    }
    uint32_t trailing_start = child_len;
    uint32_t trailing_count = n_subs - child_len;

    uint16_t base_state = p->stack_nodes[node].state;
    uint16_t next = gts_next_state(base_state, sym);

    uint32_t parent = gts_new_node(p, sym, subs, child_len, prod_id);
    if (parent == 0) {
        p->scratch_count = scratch_mark;
        return false;
    }
    gts_cst_node_t *pr = &p->nodes[parent];
    pr->parse_state = base_state;
    pr->dyn_prec += dyn_prec;
    if (end_of_nt_extra && next == base_state) {
        pr->flags |= GTS_NODE_EXTRA;
    }

    p->heads[0].node = node;
    if (!gts_stack_push(p, 0, parent, next)) {
        p->scratch_count = scratch_mark;
        return false;
    }
    for (uint32_t t = 0; t < trailing_count; t++) {
        if (!gts_stack_push(p, 0, subs[trailing_start + t], next)) {
            p->scratch_count = scratch_mark;
            return false;
        }
    }
    p->scratch_count = scratch_mark;
    return true;
}

static int32_t gts_reduce_gss(
    gts_arena_parser_t *p,
    uint32_t version,
    uint16_t sym,
    uint32_t count,
    int16_t dyn_prec,
    uint16_t prod_id,
    bool end_of_nt_extra
) {
    uint32_t initial_heads = p->head_count;
    uint32_t scratch_mark = p->scratch_count;
    gts_stack_slice_t slices[GTS_MAX_SLICES];
    uint32_t slice_count = gts_stack_iter(p, version, false, count, slices);
    uint32_t removed = 0;

    for (uint32_t i = 0; i < slice_count; i++) {
        gts_stack_slice_t sl = slices[i];
        uint32_t slice_ver = (uint32_t)sl.version - removed;
        uint16_t state = p->stack_nodes[p->heads[slice_ver].node].state;
        uint16_t next  = gts_next_state(state, sym);

        uint32_t *subs = &p->scratch_handles[sl.sub_start];
        uint32_t child_len = sl.sub_count;
        while (child_len > 0 && (p->nodes[subs[child_len - 1u]].flags & GTS_NODE_EXTRA) != 0) {
            child_len--;
        }
        uint32_t best_trail_start = sl.sub_start + child_len;
        uint32_t best_trail_count = sl.sub_count - child_len;

        uint32_t parent = gts_new_node(p, sym, subs, child_len, prod_id);
        if (parent == 0) {
            p->scratch_count = scratch_mark;
            return -1;
        }

        while (i + 1u < slice_count && slices[i + 1u].version == sl.version) {
            i++;
            gts_stack_slice_t nsl = slices[i];
            uint32_t *nsubs = &p->scratch_handles[nsl.sub_start];
            uint32_t nchild_len = nsl.sub_count;
            while (nchild_len > 0 && (p->nodes[nsubs[nchild_len - 1u]].flags & GTS_NODE_EXTRA) != 0) {
                nchild_len--;
            }
            uint32_t cand = gts_new_node(p, sym, nsubs, nchild_len, prod_id);
            if (cand != 0 && gts_select_tree(p, parent, cand)) {
                parent = cand;
                best_trail_start = nsl.sub_start + nchild_len;
                best_trail_count = nsl.sub_count - nchild_len;
            }
        }

        gts_cst_node_t *pr = &p->nodes[parent];
        pr->parse_state = state;
        pr->dyn_prec += dyn_prec;
        if (end_of_nt_extra && next == state) {
            pr->flags |= GTS_NODE_EXTRA;
        }

        gts_stack_push(p, slice_ver, parent, next);
        for (uint32_t t = 0; t < best_trail_count; t++) {
            gts_stack_push(p, slice_ver, p->scratch_handles[best_trail_start + t], next);
        }

        for (uint32_t j = 0; j < slice_ver; j++) {
            if (j == version) continue;
            if (gts_merge_versions(p, j, slice_ver)) {
                removed++;
                break;
            }
        }
    }
    p->scratch_count = scratch_mark;
    return (p->head_count > initial_heads) ? (int32_t)initial_heads : -1;
}

static void gts_accept_gss(gts_arena_parser_t *p, uint32_t version, uint32_t lookahead) {
    if (lookahead != 0 && p->nodes[lookahead].symbol == 0) {
        gts_stack_push(p, version, lookahead, 1u);
    }
    uint32_t scratch_mark = p->scratch_count;
    gts_stack_slice_t slices[GTS_MAX_SLICES];
    uint32_t slice_count = gts_stack_iter(p, version, true, 0, slices);

    for (uint32_t i = 0; i < slice_count; i++) {
        uint32_t *trees = &p->scratch_handles[slices[i].sub_start];
        uint32_t tcount = slices[i].sub_count;
        uint32_t root = 0;

        for (int64_t j = (int64_t)tcount - 1; j >= 0; j--) {
            uint32_t tr = trees[j];
            if ((p->nodes[tr].flags & GTS_NODE_EXTRA) == 0) {
                const gts_cst_node_t *rn = &p->nodes[tr];
                uint32_t total_kids = (tcount - 1u) + rn->child_count;
                if (p->scratch_count + total_kids <= p->scratch_cap) {
                    uint32_t *spliced = &p->scratch_handles[p->scratch_count];
                    uint32_t k = 0;
                    for (int64_t a = 0; a < j; a++) {
                        spliced[k++] = trees[a];
                    }
                    for (uint32_t a = 0; a < rn->child_count; a++) {
                        spliced[k++] = p->kids[rn->children_start + a];
                    }
                    for (uint32_t a = (uint32_t)j + 1u; a < tcount; a++) {
                        spliced[k++] = trees[a];
                    }
                    root = gts_new_node(p, rn->symbol, spliced, k, rn->production_id);
                }
                break;
            }
        }
        if (root != 0) {
            if (p->finished != 0) {
                uint32_t fin_bytes  = p->nodes[p->finished].padding + p->nodes[p->finished].size;
                uint32_t root_bytes = p->nodes[root].padding + p->nodes[root].size;
                if (root_bytes > fin_bytes || (root_bytes == fin_bytes && gts_select_tree(p, p->finished, root))) {
                    p->finished = root;
                }
            } else {
                p->finished = root;
            }
        }
    }
    if (slice_count > 0) {
        gts_remove_version(p, (uint32_t)slices[0].version);
    }
    if (version < p->head_count) {
        p->heads[version].status = GTS_HEAD_HALTED;
    }
    p->scratch_count = scratch_mark;
}

static bool gts_can_reuse_cached_tok(uint16_t state, const gts_cst_node_t *leaf, gts_parse_action_entry_t entry) {
    if (state >= GTS_LEX_MODE_COUNT || leaf->parse_state >= GTS_LEX_MODE_COUNT) return false;
    gts_lex_mode_t cur = gts_lex_modes[state];
    gts_lex_mode_t lf  = gts_lex_modes[leaf->parse_state];
    if (cur.no_lookahead) return false;
    bool modes_eq = (cur.lex_state == lf.lex_state) &&
                    (cur.after_ws_lex_state == lf.after_ws_lex_state) &&
                    (cur.external_lex_state == lf.external_lex_state) &&
                    (cur.reserved_word_set_id == lf.reserved_word_set_id);
    bool is_kw = (leaf->flags & GTS_NODE_KEYWORD) != 0;
    if (entry.count > 0 && modes_eq &&
        (leaf->symbol != GTS_KEYWORD_CAPTURE_TOKEN || (!is_kw && leaf->parse_state == state))) {
        return true;
    }
    if (leaf->size == 0 && leaf->symbol != 0) {
        return false;
    }
    return cur.external_lex_state == 0 && entry.reusable != 0;
}

static bool gts_advance(gts_arena_parser_t *p, uint32_t version, const uint8_t *src, uint32_t len) {
    uint16_t state    = p->stack_nodes[p->heads[version].node].state;
    uint32_t position = p->stack_nodes[p->heads[version].node].position;

    uint32_t lookahead = 0;
    uint16_t la_sym = 0;
    gts_parse_action_entry_t entry = {0, 0, 0};

    if (p->cache_tok != 0 && p->cache_at == position) {
        const gts_cst_node_t *leaf = &p->nodes[p->cache_tok];
        gts_parse_action_entry_t cand_entry = gts_table_entry(state, leaf->symbol);
        if (gts_can_reuse_cached_tok(state, leaf, cand_entry)) {
            lookahead = p->cache_tok;
            la_sym    = leaf->symbol;
            entry     = cand_entry;
        }
    }

    bool needs_lex = (lookahead == 0);
    for (;;) {
        if (needs_lex) {
            needs_lex = false;
            if (!gts_lex(p, version, state, src, len, &lookahead)) {
                return false;
            }
            if (lookahead != 0) {
                p->cache_tok = lookahead;
                p->cache_at  = position;
                la_sym = p->nodes[lookahead].symbol;
                entry  = gts_table_entry(state, la_sym);
            } else {
                la_sym = 0;
                entry  = gts_table_entry(state, 0);
            }
        }

        if (p->head_count == 1u) {
            if (entry.count == 1u) {
                gts_parse_action_t a = gts_parse_actions[entry.start];
                if (a.type == GTS_ACTION_SHIFT && !a.repetition) {
                    uint16_t next = a.extra ? state : (uint16_t)a.state;
                    uint32_t sh = gts_clone_leaf_with_extra(p, lookahead, a.extra != 0);
                    return gts_stack_push(p, 0, sh, next);
                }
                if (a.type == GTS_ACTION_REDUCE && a.child_count > 0) {
                    if (gts_reduce_linear_inplace(p, a.symbol, a.child_count, a.dynamic_precedence, a.production_id, (lookahead == 0 || a.extra != 0))) {
                        state = p->stack_nodes[p->heads[0].node].state;
                        if (lookahead == 0) {
                            needs_lex = true;
                        } else {
                            entry = gts_table_entry(state, la_sym);
                        }
                        continue;
                    }
                }
            } else if (entry.count == 2u) {
                gts_parse_action_t a0 = gts_parse_actions[entry.start];
                gts_parse_action_t a1 = gts_parse_actions[entry.start + 1u];
                bool is_rep_pair = (a0.type == GTS_ACTION_REDUCE && a1.type == GTS_ACTION_SHIFT && a1.repetition) ||
                                   (a1.type == GTS_ACTION_REDUCE && a0.type == GTS_ACTION_SHIFT && a0.repetition);
                if (is_rep_pair) {
                    gts_parse_action_t ra = (a0.type == GTS_ACTION_REDUCE) ? a0 : a1;
                    if (ra.child_count > 0 && gts_reduce_linear_inplace(p, ra.symbol, ra.child_count, ra.dynamic_precedence, ra.production_id, (lookahead == 0 || ra.extra != 0))) {
                        state = p->stack_nodes[p->heads[0].node].state;
                        if (lookahead == 0) {
                            needs_lex = true;
                        } else {
                            entry = gts_table_entry(state, la_sym);
                        }
                        continue;
                    }
                }
            }
        }

        bool did_reduce = false;
        int32_t last_reduction = -1;
        for (uint8_t ai = 0; ai < entry.count; ai++) {
            gts_parse_action_t act = gts_parse_actions[entry.start + ai];
            if (act.type == GTS_ACTION_SHIFT) {
                if (act.repetition) continue;
                bool has_more = false;
                for (uint8_t rem = ai + 1u; rem < entry.count; rem++) {
                    gts_parse_action_t ra = gts_parse_actions[entry.start + rem];
                    if (ra.type == GTS_ACTION_SHIFT && ra.repetition) continue;
                    has_more = true;
                    break;
                }
                uint16_t next = act.extra ? state : (uint16_t)act.state;
                uint32_t sh = gts_clone_leaf_with_extra(p, lookahead, act.extra != 0);
                if (has_more) {
                    int32_t fv = gts_add_version(p, version, p->heads[version].node);
                    if (fv >= 0) {
                        gts_stack_push(p, (uint32_t)fv, sh, next);
                        bool merged = false;
                        for (uint32_t j = 0; j < (uint32_t)fv; j++) {
                            if (j == version) continue;
                            uint8_t orig_st = p->heads[j].status;
                            if (orig_st != GTS_HEAD_ACTIVE && orig_st != GTS_HEAD_SHIFTED) continue;
                            p->heads[j].status = GTS_HEAD_ACTIVE;
                            bool ok = gts_merge_versions(p, j, (uint32_t)fv);
                            if (orig_st == GTS_HEAD_SHIFTED) p->heads[j].status = GTS_HEAD_SHIFTED;
                            if (ok) { merged = true; break; }
                        }
                        if (!merged) {
                            p->heads[fv].status = GTS_HEAD_SHIFTED;
                        }
                    }
                    continue;
                }
                return gts_stack_push(p, version, sh, next);
            } else if (act.type == GTS_ACTION_REDUCE) {
                int32_t rv = gts_reduce_gss(p, version, act.symbol, act.child_count, act.dynamic_precedence, act.production_id, (lookahead == 0 || act.extra != 0));
                did_reduce = true;
                if (rv >= 0) last_reduction = rv;
            } else if (act.type == GTS_ACTION_ACCEPT) {
                gts_accept_gss(p, version, lookahead);
                return true;
            } else if (act.type == GTS_ACTION_RECOVER) {
                p->heads[version].status = GTS_HEAD_HALTED;
                return true;
            }
        }

        if (last_reduction >= 0) {
            gts_renumber_version(p, (uint32_t)last_reduction, version);
            state = p->stack_nodes[p->heads[version].node].state;
            if (lookahead == 0) {
                needs_lex = true;
            } else {
                entry = gts_table_entry(state, la_sym);
            }
            continue;
        }
        if (did_reduce) {
            p->heads[version].status = GTS_HEAD_HALTED;
            return true;
        }

        if (lookahead != 0 && (p->nodes[lookahead].flags & GTS_NODE_KEYWORD) != 0 &&
            la_sym != GTS_KEYWORD_CAPTURE_TOKEN && !gts_is_reserved(state, la_sym)) {
            gts_parse_action_entry_t kw_entry = gts_table_entry(state, GTS_KEYWORD_CAPTURE_TOKEN);
            if (kw_entry.count > 0) {
                lookahead = gts_clone_leaf_with_sym(p, lookahead, GTS_KEYWORD_CAPTURE_TOKEN);
                la_sym = GTS_KEYWORD_CAPTURE_TOKEN;
                entry  = kw_entry;
                continue;
            }
        }

        p->heads[version].status = GTS_HEAD_HALTED;
        return true;
    }
}

static uint32_t gts_condense(gts_arena_parser_t *p) {
    uint32_t min_cost = UINT32_MAX;
    for (uint32_t i = 0; i < p->head_count; i++) {
        if (p->heads[i].status == GTS_HEAD_HALTED) {
            gts_remove_version(p, i);
            i--;
            continue;
        }
        if (p->heads[i].status == GTS_HEAD_SHIFTED) {
            p->heads[i].status = GTS_HEAD_ACTIVE;
        }
        uint32_t ci = p->stack_nodes[p->heads[i].node].error_cost;
        if (ci < min_cost) min_cost = ci;

        for (uint32_t j = 0; j < i; j++) {
            int32_t dp_j = p->stack_nodes[p->heads[j].node].dyn_prec;
            int32_t dp_i = p->stack_nodes[p->heads[i].node].dyn_prec;
            if (dp_i > dp_j) {
                if (gts_merge_versions(p, j, i)) {
                    i--;
                    break;
                }
                gts_stack_head_t tmp = p->heads[i];
                p->heads[i] = p->heads[j];
                p->heads[j] = tmp;
            } else {
                if (gts_merge_versions(p, j, i)) {
                    i--;
                    break;
                }
            }
        }
    }
    while (p->head_count > GTS_MAX_VER_CAP) {
        gts_remove_version(p, GTS_MAX_VER_CAP);
    }
    return min_cost;
}

static uint32_t gts_c23_parse(gts_arena_parser_t *p, const uint8_t *src, uint32_t len) {
    gts_tables_init();
    gts_arena_reset(p);

    int32_t base = gts_stack_node_new(p, -1, 0, GTS_INITIAL_STATE);
    if (base < 0) return 0;
    p->heads[0] = (gts_stack_head_t){ .node = base, .node_count_at_last_error = 0, .status = GTS_HEAD_ACTIVE };
    p->head_count = 1u;

    uint32_t position = 0, last_position = 0;
    for (;;) {
        uint32_t vcount = 0;
        for (uint32_t version = 0; ; version++) {
            vcount = p->head_count;
            if (version >= vcount) break;
            while (p->heads[version].status == GTS_HEAD_ACTIVE) {
                if (!gts_advance(p, version, src, len)) {
                    return 0;
                }
                if (version >= p->head_count) break;
                position = p->stack_nodes[p->heads[version].node].position;
                if (position > last_position || (version > 0 && position == last_position)) {
                    last_position = position;
                    break;
                }
            }
        }
        if (!(p->finished == 0 && p->head_count == 1u && p->heads[0].status == GTS_HEAD_ACTIVE)) {
            uint32_t min_cost = gts_condense(p);
            if (p->finished != 0 && p->nodes[p->finished].error_cost < min_cost) {
                p->head_count = 0;
                break;
            }
        }
        if (p->head_count == 0 || vcount == 0) {
            break;
        }
    }
    return p->finished;
}

// ── Field Map Query API (gts_field_map_slices + gts_field_map_entries) ──

static uint16_t gts_field_id_by_name(const char *name) {
    for (uint16_t fid = 1u; fid <= GTS_FIELD_COUNT; fid++) {
        if (strcmp(gts_field_names[fid], name) == 0) {
            return fid;
        }
    }
    return 0;
}

static uint32_t gts_node_child_by_field_id(const gts_arena_parser_t *p, uint32_t node_id, uint16_t field_id) {
    if (node_id == 0 || field_id == 0) return 0;
    const gts_cst_node_t *nd = &p->nodes[node_id];
    if (nd->production_id >= GTS_FIELD_MAP_SLICE_COUNT) return 0;
    gts_slice16_t sl = gts_field_map_slices[nd->production_id];
    if (sl.length == 0) return 0;

    for (uint16_t ei = 0; ei < sl.length; ei++) {
        gts_field_map_entry_t fe = gts_field_map_entries[sl.start + ei];
        if (fe.field_id != field_id) continue;
        uint32_t sidx = 0;
        for (uint32_t ci = 0; ci < nd->child_count; ci++) {
            uint32_t ch = p->kids[nd->children_start + ci];
            bool extra = (p->nodes[ch].flags & GTS_NODE_EXTRA) != 0;
            if (extra) continue;
            if (sidx == fe.child_index) {
                if (fe.inherited) {
                    uint32_t sub = gts_node_child_by_field_id(p, ch, field_id);
                    if (sub != 0) return sub;
                } else {
                    uint16_t alias = gts_alias_at(nd->production_id, sidx);
                    if ((p->nodes[ch].flags & GTS_NODE_VISIBLE) != 0 || alias != 0) {
                        return ch;
                    }
                    uint32_t cur = ch;
                    while (cur != 0 && (p->nodes[cur].flags & GTS_NODE_VISIBLE) == 0 && p->nodes[cur].child_count > 0) {
                        uint32_t next_c = 0;
                        for (uint32_t k = 0; k < p->nodes[cur].child_count; k++) {
                            uint32_t gk = p->kids[p->nodes[cur].children_start + k];
                            if ((p->nodes[gk].flags & GTS_NODE_VISIBLE) != 0 || p->nodes[gk].visible_child_count > 0) {
                                next_c = gk;
                                break;
                            }
                        }
                        cur = next_c;
                    }
                    if (cur != 0) return cur;
                }
            }
            sidx++;
        }
    }
    return 0;
}

// ── Iterative S-Expression Emitter (exact parity with gotreesitter Node.SExpr) ──

static inline void gts_out_append(gts_arena_parser_t *p, const char *s, size_t n) {
    if (p->out_len + n <= p->out_cap) {
        memcpy(p->out_buf + p->out_len, s, n);
        p->out_len += n;
    }
}

static inline void gts_out_byte(gts_arena_parser_t *p, char c) {
    if (p->out_len < p->out_cap) {
        p->out_buf[p->out_len++] = c;
    }
}

static void gts_push_visible_named_children_rev(gts_arena_parser_t *p, uint32_t node_id, uint32_t *sp) {
    const gts_cst_node_t *root_nd = &p->nodes[node_id];
    if (root_nd->visible_child_count == 0 || root_nd->child_count == 0) {
        return;
    }

    typedef struct {
        uint32_t h;
        uint16_t prod;
        uint32_t idx;
        uint32_t structural;
    } walk_iter_t;

    walk_iter_t wstack[1024];
    uint32_t wsp = 0;
    wstack[wsp++] = (walk_iter_t){ .h = node_id, .prod = root_nd->production_id, .idx = 0, .structural = 0 };

    uint32_t mark = p->scratch_count;
    while (wsp > 0) {
        walk_iter_t *top = &wstack[wsp - 1u];
        const gts_cst_node_t *cur = &p->nodes[top->h];
        if (top->idx >= cur->child_count) {
            wsp--;
            continue;
        }
        uint32_t child = p->kids[cur->children_start + top->idx];
        top->idx++;

        const gts_cst_node_t *cn = &p->nodes[child];
        bool extra = (cn->flags & GTS_NODE_EXTRA) != 0;
        uint16_t alias = 0;
        if (!extra) {
            alias = gts_alias_at(top->prod, top->structural);
            top->structural++;
        }

        bool is_vis = ((cn->flags & GTS_NODE_VISIBLE) != 0) || (alias != 0);
        if (is_vis) {
            uint16_t eff_sym = (alias != 0) ? alias : cn->symbol;
            bool is_named = (alias != 0) ? (gts_meta(alias).named != 0) : ((cn->flags & GTS_NODE_NAMED) != 0);
            if (is_named || eff_sym == GTS_SYM_ERROR) {
                if (p->scratch_count + 2u <= p->scratch_cap) {
                    p->scratch_handles[p->scratch_count++] = child;
                    p->scratch_handles[p->scratch_count++] = (uint32_t)alias;
                }
            }
        } else if (cn->visible_child_count > 0 && wsp < 1024u) {
            wstack[wsp++] = (walk_iter_t){ .h = child, .prod = cn->production_id, .idx = 0, .structural = 0 };
        }
    }

    uint32_t pair_bytes = p->scratch_count - mark;
    for (int64_t k = (int64_t)pair_bytes - 2; k >= 0; k -= 2) {
        if (*sp < p->sexpr_stack_cap) {
            p->sexpr_stack[(*sp)++] = (gts_sexpr_frame_t){
                .node_id    = p->scratch_handles[mark + (uint32_t)k],
                .alias      = (uint16_t)p->scratch_handles[mark + (uint32_t)k + 1u],
                .is_close   = 0,
                .need_space = 1,
            };
        }
    }
    p->scratch_count = mark;
}

static size_t gts_write_sexpr(gts_arena_parser_t *p, uint32_t root_id) {
    p->out_len = 0;
    if (root_id == 0) return 0;
    const gts_cst_node_t *rn = &p->nodes[root_id];
    if ((rn->flags & GTS_NODE_NAMED) == 0 && rn->symbol != GTS_SYM_ERROR) {
        return 0;
    }

    uint32_t sp = 0;
    p->sexpr_stack[sp++] = (gts_sexpr_frame_t){ .node_id = root_id, .alias = 0, .is_close = 0, .need_space = 0 };

    while (sp > 0) {
        gts_sexpr_frame_t f = p->sexpr_stack[--sp];
        if (f.is_close) {
            gts_out_byte(p, ')');
            continue;
        }
        if (f.need_space) {
            gts_out_byte(p, ' ');
        }
        gts_out_byte(p, '(');
        uint16_t sym = (f.alias != 0) ? f.alias : p->nodes[f.node_id].symbol;
        const char *name = (sym == GTS_SYM_ERROR) ? "ERROR" : ((sym < GTS_SYMBOL_COUNT) ? gts_symbol_names[sym] : "");
        gts_out_append(p, name, strlen(name));

        if (sp < p->sexpr_stack_cap) {
            p->sexpr_stack[sp++] = (gts_sexpr_frame_t){ .is_close = 1 };
        }
        gts_push_visible_named_children_rev(p, f.node_id, &sp);
    }
    return p->out_len;
}

// ── File Mapping & Batch Benchmark / Differential Parity CLI ──

typedef struct {
    const uint8_t *data;
    size_t         size;
} gts_mapped_file_t;

static bool gts_map_file(const char *path, gts_mapped_file_t *out) {
    int fd = open(path, O_RDONLY);
    if (fd < 0) return false;
    struct stat st;
    if (fstat(fd, &st) != 0) {
        close(fd);
        return false;
    }
    if (st.st_size == 0) {
        close(fd);
        out->data = (const uint8_t *)"";
        out->size = 0;
        return true;
    }
    void *m = mmap(nullptr, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    close(fd);
    if (m == MAP_FAILED) return false;
    out->data = (const uint8_t *)m;
    out->size = (size_t)st.st_size;
    return true;
}

static void gts_unmap_file(gts_mapped_file_t *f) {
    if (f->data && f->size > 0) {
        munmap((void *)f->data, f->size);
    }
    f->data = nullptr;
    f->size = 0;
}

static void gts_write_all(int fd, const char *buf, size_t len) {
    size_t off = 0;
    while (off < len) {
        ssize_t w = write(fd, buf + off, len - off);
        if (w <= 0) break;
        off += (size_t)w;
    }
}

static inline uint64_t gts_now_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}

int main(int argc, char **argv) {
    if (argc < 2) {
        fprintf(stderr, "Usage:\n  %s <file>\n  %s --info\n  %s --batch-sexpr <file1> [file2 ...]\n  %s --field-check <file>\n  %s --bench <iters> [--with-sexpr] <file1> [file2 ...]\n",
                argv[0], argv[0], argv[0], argv[0], argv[0]);
        return 2;
    }

    gts_arena_parser_t parser;
    if (!gts_arena_init(&parser, 524288u)) {
        fprintf(stderr, "gts_c23_parse: failed to mmap arena\n");
        return 1;
    }

    gts_tables_init();
    if (GTS_SMALL_STATE_COUNT > 0) {
        uint32_t sample_state = GTS_LARGE_STATE_COUNT;
        for (uint16_t sym = 0; sym < GTS_SYMBOL_COUNT; sym++) {
            if (gts_lookup_small_raw(sample_state, sym) != gts_flat_table[sample_state][sym]) {
                fprintf(stderr, "gts_c23_parse: small parse table unpack mismatch\n");
                gts_arena_destroy(&parser);
                return 1;
            }
        }
    }

    if (strcmp(argv[1], "--info") == 0) {
        uint32_t supertypes = 0;
        for (uint32_t s = 0; s < GTS_SYMBOL_COUNT; s++) {
            if (gts_symbol_metadata[s].supertype) supertypes++;
        }
        printf("{\"language_version\":%u,\"symbols\":%u,\"tokens\":%u,\"external_tokens\":%u,"
               "\"states\":%u,\"large_states\":%u,\"small_states\":%u,\"fields\":%u,"
               "\"field_map_entries\":%u,\"productions\":%u,\"supertypes\":%u,\"missing_flag\":%u}\n",
               GTS_LANGUAGE_VERSION, GTS_SYMBOL_COUNT, GTS_TOKEN_COUNT, GTS_EXTERNAL_TOKEN_COUNT,
               GTS_STATE_COUNT, GTS_LARGE_STATE_COUNT, GTS_SMALL_STATE_COUNT, GTS_FIELD_COUNT,
               GTS_FIELD_MAP_ENTRY_COUNT, GTS_PRODUCTION_ID_COUNT, supertypes, (uint32_t)GTS_NODE_MISSING);
        gts_arena_destroy(&parser);
        return 0;
    }

    if (strcmp(argv[1], "--batch-sexpr") == 0) {
        for (int i = 2; i < argc; i++) {
            gts_mapped_file_t mf = {0};
            if (!gts_map_file(argv[i], &mf)) {
                fprintf(stderr, "gts_c23_parse: failed to open %s\n", argv[i]);
                gts_arena_destroy(&parser);
                return 1;
            }
            uint32_t root = gts_c23_parse(&parser, mf.data, (uint32_t)mf.size);
            if (root == 0) {
                fprintf(stderr, "gts_c23_parse: parse failed on %s\n", argv[i]);
                gts_unmap_file(&mf);
                gts_arena_destroy(&parser);
                return 1;
            }
            size_t slen = gts_write_sexpr(&parser, root);
            const char *hdr1 = "=== ";
            const char *hdr2 = " ===\n";
            gts_write_all(STDOUT_FILENO, hdr1, 4);
            gts_write_all(STDOUT_FILENO, argv[i], strlen(argv[i]));
            gts_write_all(STDOUT_FILENO, hdr2, 5);
            gts_write_all(STDOUT_FILENO, parser.out_buf, slen);
            gts_write_all(STDOUT_FILENO, "\n", 1);
            gts_unmap_file(&mf);
        }
        gts_arena_destroy(&parser);
        return 0;
    }

    if (strcmp(argv[1], "--field-check") == 0 && argc >= 3) {
        gts_mapped_file_t mf = {0};
        if (!gts_map_file(argv[2], &mf)) {
            fprintf(stderr, "gts_c23_parse: failed to open %s\n", argv[2]);
            gts_arena_destroy(&parser);
            return 1;
        }
        uint32_t root = gts_c23_parse(&parser, mf.data, (uint32_t)mf.size);
        if (root == 0) {
            gts_unmap_file(&mf);
            gts_arena_destroy(&parser);
            return 1;
        }
        uint16_t fid_decl   = gts_field_id_by_name("decl");
        uint16_t fid_name   = gts_field_id_by_name("name");
        uint16_t fid_body   = gts_field_id_by_name("body");
        uint16_t fid_params = gts_field_id_by_name("params");
        uint32_t vis_children = 0, named_decls = 0, fn_with_body = 0;

        typedef struct { uint32_t h; uint16_t prod; uint32_t idx; uint32_t sidx; } viter_t;
        viter_t vst[1024];
        uint32_t vsp = 0;
        vst[vsp++] = (viter_t){ .h = root, .prod = parser.nodes[root].production_id, .idx = 0, .sidx = 0 };
        while (vsp > 0) {
            viter_t *top = &vst[vsp - 1u];
            const gts_cst_node_t *cur = &parser.nodes[top->h];
            if (top->idx >= cur->child_count) { vsp--; continue; }
            uint32_t ch = parser.kids[cur->children_start + top->idx++];
            const gts_cst_node_t *cn = &parser.nodes[ch];
            uint16_t alias = 0;
            if ((cn->flags & GTS_NODE_EXTRA) == 0) {
                alias = gts_alias_at(top->prod, top->sidx++);
            }
            if ((cn->flags & GTS_NODE_VISIBLE) != 0 || alias != 0) {
                vis_children++;
                uint32_t target = ch;
                if (fid_decl != 0) {
                    uint32_t inner = gts_node_child_by_field_id(&parser, ch, fid_decl);
                    if (inner != 0) target = inner;
                }
                if (gts_node_child_by_field_id(&parser, target, fid_name) != 0) named_decls++;
                if (gts_node_child_by_field_id(&parser, target, fid_body) != 0 &&
                    gts_node_child_by_field_id(&parser, target, fid_params) != 0) {
                    fn_with_body++;
                }
            } else if (cn->visible_child_count > 0 && vsp < 1024u) {
                vst[vsp++] = (viter_t){ .h = ch, .prod = cn->production_id, .idx = 0, .sidx = 0 };
            }
        }
        printf("{\"root_children\":%u,\"named_decls\":%u,\"fn_with_body\":%u}\n",
               vis_children, named_decls, fn_with_body);
        gts_unmap_file(&mf);
        gts_arena_destroy(&parser);
        return 0;
    }

    if (strcmp(argv[1], "--bench") == 0 && argc >= 4) {
        int iters = atoi(argv[2]);
        if (iters <= 0) iters = 1;
        int first_file = 3;
        bool with_sexpr = false;
        if (first_file < argc && strcmp(argv[first_file], "--with-sexpr") == 0) {
            with_sexpr = true;
            first_file++;
        }
        int nfiles = argc - first_file;
        if (nfiles <= 0 || nfiles > 1024) {
            fprintf(stderr, "gts_c23_parse: invalid file count %d\n", nfiles);
            gts_arena_destroy(&parser);
            return 2;
        }
        gts_mapped_file_t files[1024];
        memset(files, 0, sizeof(files));
        size_t corpus_bytes = 0;
        for (int i = 0; i < nfiles; i++) {
            if (!gts_map_file(argv[first_file + i], &files[i])) {
                fprintf(stderr, "gts_c23_parse: failed to map %s\n", argv[first_file + i]);
                gts_arena_destroy(&parser);
                return 1;
            }
            corpus_bytes += files[i].size;
        }

        for (int i = 0; i < nfiles; i++) {
            uint32_t r = gts_c23_parse(&parser, files[i].data, (uint32_t)files[i].size);
            if (r == 0 || parser.nodes[r].error_cost > 0) {
                fprintf(stderr, "gts_c23_parse: warmup parse failed on %s\n", argv[first_file + i]);
                gts_arena_destroy(&parser);
                return 1;
            }
            if (with_sexpr) {
                (void)gts_write_sexpr(&parser, r);
            }
        }

        uint64_t total_cst_nodes = 0;
        uint64_t sexpr_bytes_acc = 0;
        uint64_t t0 = gts_now_ns();
        for (int it = 0; it < iters; it++) {
            for (int i = 0; i < nfiles; i++) {
                uint32_t r = gts_c23_parse(&parser, files[i].data, (uint32_t)files[i].size);
                if (r == 0) {
                    fprintf(stderr, "gts_c23_parse: benchmark parse failed\n");
                    gts_arena_destroy(&parser);
                    return 1;
                }
                total_cst_nodes += (parser.node_count - 1u);
                if (with_sexpr) {
                    sexpr_bytes_acc += gts_write_sexpr(&parser, r);
                }
            }
        }
        uint64_t t1 = gts_now_ns();
        double elapsed_sec = (double)(t1 - t0) / 1e9;
        double total_bytes = (double)corpus_bytes * (double)iters;
        double total_files = (double)nfiles * (double)iters;
        double mb_per_sec  = (total_bytes / (1024.0 * 1024.0)) / elapsed_sec;
        double files_per_sec = total_files / elapsed_sec;

        printf("{\"engine\":\"gts_c23_parse\",\"with_sexpr\":%s,\"iters\":%d,\"corpus_files\":%d,\"corpus_bytes\":%zu,"
               "\"total_files_parsed\":%.0f,\"total_bytes_parsed\":%.0f,\"elapsed_ms\":%.3f,"
               "\"mb_per_sec\":%.2f,\"files_per_sec\":%.1f,\"total_cst_nodes\":%llu,\"sexpr_bytes\":%llu,\"arena_peak_bytes\":%zu}\n",
               with_sexpr ? "true" : "false", iters, nfiles, corpus_bytes,
               total_files, total_bytes, elapsed_sec * 1000.0,
               mb_per_sec, files_per_sec,
               (unsigned long long)total_cst_nodes,
               (unsigned long long)sexpr_bytes_acc,
               parser.peak_used_bytes);

        for (int i = 0; i < nfiles; i++) {
            gts_unmap_file(&files[i]);
        }
        gts_arena_destroy(&parser);
        return 0;
    }

    gts_mapped_file_t mf = {0};
    if (!gts_map_file(argv[1], &mf)) {
        fprintf(stderr, "gts_c23_parse: failed to open %s\n", argv[1]);
        gts_arena_destroy(&parser);
        return 1;
    }
    uint32_t root = gts_c23_parse(&parser, mf.data, (uint32_t)mf.size);
    if (root == 0) {
        fprintf(stderr, "gts_c23_parse: parse failed on %s\n", argv[1]);
        gts_unmap_file(&mf);
        gts_arena_destroy(&parser);
        return 1;
    }
    size_t slen = gts_write_sexpr(&parser, root);
    gts_write_all(STDOUT_FILENO, parser.out_buf, slen);
    gts_write_all(STDOUT_FILENO, "\n", 1);

    gts_unmap_file(&mf);
    gts_arena_destroy(&parser);
    return 0;
}
`
