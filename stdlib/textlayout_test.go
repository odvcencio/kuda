package stdlib_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/stdlib"
)

const textlayoutTestDriver = `
func tl_bytes_eq(a: []u8, b: []u8) -> bool {
    if a.len != b.len {
        return false
    }
    var i: usize = 0
    while i < a.len {
        if a[i] != b[i] {
            return false
        }
        i = i + 1
    }
    return true
}

func tl_abs(x: f64) -> f64 {
    if x < 0.0 {
        return -x
    }
    return x
}

func tl_check_wrap_case(text: []u8, max_w: f64, want_n: usize, w0: []u8, w1: []u8, w2: []u8, w3: []u8, w4: []u8, mut toks: []mut LayoutToken, mut lines: []mut LineRange, mut line_buf: []mut u8) -> u32 {
    let pr: PrepareResult = PrepareTokens(text, PrepareOptions.{ white_space: WS_NORMAL, tab_size: 8 }, toks)
    if pr.err != TL_OK {
        return 1u32
    }
    // Monotonic token spans.
    var prev_b: usize = 0
    var prev_r: usize = 0
    var ti: usize = 0
    while ti < pr.token_count {
        let tk: LayoutToken = toks[ti]
        if tk.byte_start < prev_b || tk.byte_end < tk.byte_start || tk.byte_end > text.len {
            return 2u32
        }
        if tk.rune_start < prev_r || tk.rune_end < tk.rune_start || tk.rune_end > pr.rune_count {
            return 3u32
        }
        prev_b = tk.byte_end
        prev_r = tk.rune_end
        ti = ti + 1
    }
    MeasureTokensMonospace(text, 1.0, WS_NORMAL, toks, pr.token_count)
    let opts: LayoutOptions = LayoutOptions.{ max_width: max_w, line_height: 1.0, max_lines: 0, overflow: OVERFLOW_CLIP, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0, white_space: WS_NORMAL, tab_size: 8 }
    let lr: LayoutResult = LayoutRanges(text, toks, pr.token_count, opts, lines)
    if lr.err != TL_OK || lr.metrics.line_count != want_n {
        return 4u32
    }
    // Monotonic line spans.
    prev_b = 0
    prev_r = 0
    var li: usize = 0
    while li < lr.metrics.line_count {
        let ln: LineRange = lines[li]
        if ln.byte_start < prev_b || ln.byte_end < ln.byte_start || ln.byte_end > text.len {
            return 5u32
        }
        if ln.rune_start < prev_r || ln.rune_end < ln.rune_start || ln.rune_end > pr.rune_count {
            return 6u32
        }
        let n_out: usize = FormatLineText(text, &ln, toks, WS_NORMAL, line_buf)
        if li == 0 && !tl_bytes_eq(line_buf[0..n_out], w0) { return 10u32 }
        if li == 1 && !tl_bytes_eq(line_buf[0..n_out], w1) { return 11u32 }
        if li == 2 && !tl_bytes_eq(line_buf[0..n_out], w2) { return 12u32 }
        if li == 3 && !tl_bytes_eq(line_buf[0..n_out], w3) { return 13u32 }
        if li == 4 && !tl_bytes_eq(line_buf[0..n_out], w4) { return 14u32 }
        prev_b = ln.byte_end
        prev_r = ln.rune_end
        li = li + 1
    }
    return 0u32
}

@target(c23)
func VerifyTextlayout(
    ubuntu_b: []u8,
    dejavu_b: []u8,
    ubuntu_mono: []u8,
    mut pts: []mut OutlinePoint,
    mut contours: []mut OutlineContour,
    mut glyphs: []mut ShapedGlyph,
    mut toks: []mut LayoutToken,
    mut lines: []mut LineRange,
    mut atlas_entries: []mut AtlasEntry,
    mut pixels: []mut u8,
    mut line_buf: []mut u8,
) -> u32 {
    // 1. Invalid SFNT rejections.
    if ParseFont(b"short").err != TL_ERR_TRUNCATED { return 101u32 }
    if ParseFont(b"ttcf0123456789").err != TL_ERR_TTC { return 102u32 }
    if ParseFont(b"\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00").err != TL_ERR_TABLE_DIR { return 103u32 }
    if ParseFont(b"\x00\x01\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00head\x00\x00\x00\x00\x00\x00\x00\x1c\x00\x00\x00\x64").err != TL_ERR_TABLE_OOB { return 104u32 }
    if ParseFont(b"\x00\x01\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00foo \x00\x00\x00\x00\x00\x00\x00\x0c\x00\x00\x00\x04").err != TL_ERR_MISSING_TABLE { return 105u32 }

    // 2. Real system TTF parsing: Ubuntu-B (loca=0, GPOS ext->1 & 2, GSUB, δ).
    let ub_res: FontParseResult = ParseFont(ubuntu_b)
    if ub_res.err != TL_OK || !ub_res.face.valid { return 110u32 }
    if ub_res.face.units_per_em != 1000u16 || ub_res.face.index_to_loc_format != 0i16 { return 111u32 }
    if ub_res.face.num_glyphs < 1000u16 || ub_res.face.gpos_len == 0u32 || ub_res.face.gsub_len == 0u32 { return 112u32 }
    let ub_a: u16 = LookupGlyph(&ub_res.face, ubuntu_b, 65u32)
    let ub_v: u16 = LookupGlyph(&ub_res.face, ubuntu_b, 86u32)
    let ub_delta: u16 = LookupGlyph(&ub_res.face, ubuntu_b, 0x03b4u32)
    if ub_a == 0u16 || ub_v == 0u16 || ub_delta == 0u16 { return 113u32 }
    let ub_av_kern: i16 = LookupKernUnits(&ub_res.face, ubuntu_b, ub_a, ub_v)
    if ub_av_kern >= 0i16 { return 114u32 }
    let ub_gm_a: GlyphMetrics = GetGlyphMetrics(&ub_res.face, ubuntu_b, ub_a)
    if ub_gm_a.advance_width == 0u16 || ub_gm_a.advance_em <= 0.2 || ub_gm_a.advance_em >= 1.5 { return 115u32 }

    // 3. Real system TTF parsing: DejaVuSans-Bold (loca=1, legacy kern + GPOS fmt 2, GSUB, δ).
    let dv_res: FontParseResult = ParseFont(dejavu_b)
    if dv_res.err != TL_OK || !dv_res.face.valid { return 120u32 }
    if dv_res.face.units_per_em != 2048u16 || dv_res.face.index_to_loc_format != 1i16 { return 121u32 }
    if dv_res.face.kern_len == 0u32 || dv_res.face.gpos_len == 0u32 || dv_res.face.gsub_len == 0u32 { return 122u32 }
    let dv_a: u16 = LookupGlyph(&dv_res.face, dejavu_b, 65u32)
    let dv_v: u16 = LookupGlyph(&dv_res.face, dejavu_b, 86u32)
    let dv_delta: u16 = LookupGlyph(&dv_res.face, dejavu_b, 0x03b4u32)
    if dv_a == 0u16 || dv_v == 0u16 || dv_delta == 0u16 { return 123u32 }
    let dv_av_kern: i16 = LookupKernUnits(&dv_res.face, dejavu_b, dv_a, dv_v)
    if dv_av_kern >= 0i16 { return 124u32 }

    // 4. Real system TTF parsing: UbuntuMono-R (monospace equal advances + δ).
    let um_res: FontParseResult = ParseFont(ubuntu_mono)
    if um_res.err != TL_OK || !um_res.face.valid { return 130u32 }
    if um_res.face.units_per_em != 1000u16 { return 131u32 }
    let um_i: u16 = LookupGlyph(&um_res.face, ubuntu_mono, 105u32)
    let um_w: u16 = LookupGlyph(&um_res.face, ubuntu_mono, 87u32)
    let um_delta: u16 = LookupGlyph(&um_res.face, ubuntu_mono, 0x03b4u32)
    if um_i == 0u16 || um_w == 0u16 || um_delta == 0u16 { return 132u32 }
    if GetGlyphMetrics(&um_res.face, ubuntu_mono, um_i).advance_width != GetGlyphMetrics(&um_res.face, ubuntu_mono, um_w).advance_width {
        return 133u32
    }

    // 5. Simple & composite glyph outline extraction (both loca formats).
    let out_ub_a: OutlineExtractResult = ExtractGlyphOutline(&ub_res.face, ubuntu_b, ub_a, 0.04, 4, pts, contours)
    if out_ub_a.err != TL_OK || out_ub_a.empty || out_ub_a.contour_count < 2u32 || out_ub_a.point_count < 6u32 {
        return 140u32
    }
    let dv_e_acute: u16 = LookupGlyph(&dv_res.face, dejavu_b, 0x00e9u32)
    if dv_e_acute == 0u16 { return 141u32 }
    let out_dv_comp: OutlineExtractResult = ExtractGlyphOutline(&dv_res.face, dejavu_b, dv_e_acute, 0.02, 4, pts, contours)
    if out_dv_comp.err != TL_OK || out_dv_comp.empty || out_dv_comp.contour_count < 2u32 {
        return 142u32
    }
    // Extract 'O' from DejaVuSans-Bold for SDF/MSDF check below (outer + inner counter).
    let dv_o: u16 = LookupGlyph(&dv_res.face, dejavu_b, 79u32)
    let out_dv_o: OutlineExtractResult = ExtractGlyphOutline(&dv_res.face, dejavu_b, dv_o, 0.015, 4, pts, contours)
    if out_dv_o.err != TL_OK || out_dv_o.contour_count < 2u32 { return 143u32 }

    // 6. UTF-8 decoding & validation (incl. δ U+03B4, … U+2026, invalid sequences).
    let delta_utf8: []u8 = b"a\xce\xb4b"
    if !IsValidUtf8(delta_utf8) || CountUtf8Runes(delta_utf8) != 3 { return 150u32 }
    let d_r: Utf8Rune = DecodeUtf8(delta_utf8, 1)
    if !d_r.ok || d_r.cp != 0x03b4u32 || d_r.size != 2 { return 151u32 }
    let ell_r: Utf8Rune = DecodeUtf8(b"\xe2\x80\xa6", 0)
    if !ell_r.ok || ell_r.cp != 0x2026u32 || ell_r.size != 3 { return 152u32 }
    let emoji_r: Utf8Rune = DecodeUtf8(b"\xf0\x9f\x98\x80", 0)
    if !emoji_r.ok || emoji_r.cp != 0x1f600u32 || emoji_r.size != 4 { return 153u32 }
    if IsValidUtf8(b"\xc0\xaf") || IsValidUtf8(b"\xed\xa0\x80") || IsValidUtf8(b"\xe2\x80") { return 154u32 }

    // 7. Shaping, separate kerning, clusters, fallback, GSUB ligature, MeasureTextWidth.
    let sr: ShapeResult = ShapeText(&dv_res.face, dejavu_b, b"AV\xce\xb4", false, true, glyphs)
    if sr.err != TL_OK || sr.glyph_count != 3 || sr.direction != DIR_LTR { return 160u32 }
    if glyphs[1].kerning_x >= 0.0 || glyphs[0].advance_x <= 0.0 { return 161u32 }
    if glyphs[2].cluster.byte_start != 2 || glyphs[2].cluster.byte_end != 4 || glyphs[2].cluster.rune_start != 2 || glyphs[2].cluster.rune_end != 3 {
        return 162u32
    }
    let w_kern: f64 = MeasureTextWidth(&dv_res.face, dejavu_b, b"AVAVAV", 32.0, true)
    let w_nokern: f64 = MeasureTextWidth(&dv_res.face, dejavu_b, b"AVAVAV", 32.0, false)
    if !(w_kern < w_nokern) { return 163u32 }
    let w_ub_kern: f64 = MeasureTextWidth(&ub_res.face, ubuntu_b, b"AVAVAV", 32.0, true)
    let w_ub_nokern: f64 = MeasureTextWidth(&ub_res.face, ubuntu_b, b"AVAVAV", 32.0, false)
    if !(w_ub_kern < w_ub_nokern) { return 164u32 }

    // RTL direction detection (Hebrew Alef U+05D0 = D7 90).
    let sr_rtl: ShapeResult = ShapeText(&dv_res.face, dejavu_b, b"\xd7\x90\xd7\x91", false, false, glyphs)
    if sr_rtl.err != TL_OK || sr_rtl.direction != DIR_RTL { return 165u32 }

    // Fallback face selection: a glyph missing in UbuntuMono but present in DejaVuSans-Bold (e.g. U+2603 snowman E2 98 83).
    if LookupGlyphFallback(&um_res.face, ubuntu_mono, &dv_res.face, dejavu_b, 0x2603u32) == 0u32 { return 165u32 }
    if LookupGlyph(&um_res.face, ubuntu_mono, 0x2603u32) == 0u16 && LookupGlyph(&dv_res.face, dejavu_b, 0x2603u32) != 0u16 {
        let fb_sr: ShapeResult = ShapeTextFallback(&um_res.face, ubuntu_mono, &dv_res.face, dejavu_b, b"A\xe2\x98\x83", false, false, glyphs)
        if fb_sr.err != TL_OK || fb_sr.glyph_count != 2 || glyphs[0].face_index != 0u16 || glyphs[1].face_index != 1u16 {
            return 166u32
        }
        let fb_w: f64 = MeasureTextWidthFallback(&um_res.face, ubuntu_mono, &dv_res.face, dejavu_b, b"A\xe2\x98\x83", 24.0, true)
        if fb_w <= 0.0 { return 166u32 }
    }
    let fb_w2: f64 = MeasureTextWidthFallback(&um_res.face, ubuntu_mono, &dv_res.face, dejavu_b, b"AV", 24.0, true)
    if fb_w2 <= 0.0 { return 166u32 }
    let fp_res: PrepareResult = PrepareTokens(b"AV \xe2\x98\x83", PrepareOptions.{ white_space: WS_NORMAL, tab_size: 4 }, toks)
    MeasureTokensFont(&dv_res.face, dejavu_b, b"AV \xe2\x98\x83", 16.0, WS_NORMAL, true, toks, fp_res.token_count)
    if fp_res.token_count == 0 || toks[0].width <= 0.0 { return 166u32 }
    MeasureTokensFontFallback(&um_res.face, ubuntu_mono, &dv_res.face, dejavu_b, b"AV \xe2\x98\x83", 16.0, WS_NORMAL, true, toks, fp_res.token_count)
    if toks[0].width <= 0.0 { return 166u32 }
    // Invalid UTF-8 rejected by ShapeText.
    if ShapeText(&dv_res.face, dejavu_b, b"\xff", false, false, glyphs).err != TL_ERR_INVALID_UTF8 { return 167u32 }

    // GSUB ligature check on DejaVuSans-Bold "fi" (when present in font).
    let dv_f: u16 = LookupGlyph(&dv_res.face, dejavu_b, 102u32)
    let dv_i: u16 = LookupGlyph(&dv_res.face, dejavu_b, 105u32)
    var fi_pair: [2]u16
    fi_pair[0] = dv_f
    fi_pair[1] = dv_i
    let fi_lig: LigatureMatch = LookupLigature(&dv_res.face, dejavu_b, fi_pair[0..2], 0)
    if fi_lig.matched {
        let lsr: ShapeResult = ShapeText(&dv_res.face, dejavu_b, b"fi", true, false, glyphs)
        if lsr.err != TL_OK || lsr.glyph_count != 1 || glyphs[0].cluster.byte_start != 0 || glyphs[0].cluster.byte_end != 2 || glyphs[0].cluster.rune_end != 2 {
            return 168u32
        }
    }

    // 8. CSS-grade line breaking: ALL 10 GoSX commit 6a9849d79a cases!
    if tl_check_wrap_case(b"Sticky header, oklch() & color-mix() surfaces", 99.0, 1, b"Sticky header, oklch() & color-mix() surfaces", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 201u32 }
    if tl_check_wrap_case(b"Sticky header, oklch() & color-mix() surfaces", 11.0, 5, b"Sticky", b"header,", b"oklch() &", b"color-mix()", b"surfaces", toks, lines, line_buf) != 0u32 { return 202u32 }
    if tl_check_wrap_case(b"foo()", 99.0, 1, b"foo()", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 203u32 }
    if tl_check_wrap_case(b"()", 99.0, 1, b"()", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 204u32 }
    if tl_check_wrap_case(b"((a))", 99.0, 1, b"((a))", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 205u32 }
    if tl_check_wrap_case(b"foo(())", 99.0, 1, b"foo(())", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 206u32 }
    if tl_check_wrap_case(b"foo()bar", 99.0, 1, b"foo()bar", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 207u32 }
    if tl_check_wrap_case(b"foo([]bar)", 99.0, 1, b"foo([]bar)", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 208u32 }
    if tl_check_wrap_case(b"a[] b{}", 99.0, 1, b"a[] b{}", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 209u32 }
    if tl_check_wrap_case(b")(", 99.0, 1, b")(", b"", b"", b"", b"", toks, lines, line_buf) != 0u32 { return 210u32 }

    // 9. All whitespace modes + ellipsis clamping + soft hyphen + tabs + trailing newline.
    let ws_in: []u8 = b"  alpha   beta\r\n\tgamma  "
    let p_norm: PrepareResult = PrepareTokens(ws_in, PrepareOptions.{ white_space: WS_NORMAL, tab_size: 4 }, toks)
    MeasureTokensMonospace(ws_in, 1.0, WS_NORMAL, toks, p_norm.token_count)
    let l_norm: LayoutResult = LayoutRanges(ws_in, toks, p_norm.token_count, LayoutOptions.{ max_width: 99.0, line_height: 2.0, white_space: WS_NORMAL, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_norm.err != TL_OK || l_norm.metrics.line_count != 1 || l_norm.metrics.height != 2.0 { return 220u32 }
    let n_norm: usize = FormatLineText(ws_in, &lines[0], toks, WS_NORMAL, line_buf)
    if !tl_bytes_eq(line_buf[0..n_norm], b"alpha beta gamma") { return 221u32 }

    // WS_NOWRAP never wraps.
    let l_nw: LayoutResult = LayoutRanges(ws_in, toks, p_norm.token_count, LayoutOptions.{ max_width: 5.0, line_height: 1.0, white_space: WS_NOWRAP, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_nw.err != TL_OK || l_nw.metrics.line_count != 1 { return 222u32 }

    // WS_PRE preserves spaces & newlines and never wraps.
    let pre_in: []u8 = b"a  b\nc  d\n"
    let p_pre: PrepareResult = PrepareTokens(pre_in, PrepareOptions.{ white_space: WS_PRE, tab_size: 4 }, toks)
    MeasureTokensMonospace(pre_in, 1.0, WS_PRE, toks, p_pre.token_count)
    let l_pre: LayoutResult = LayoutRanges(pre_in, toks, p_pre.token_count, LayoutOptions.{ max_width: 2.0, line_height: 1.0, white_space: WS_PRE, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_pre.err != TL_OK || l_pre.metrics.line_count != 3 { return 223u32 }
    let n_pre0: usize = FormatLineText(pre_in, &lines[0], toks, WS_PRE, line_buf)
    if !tl_bytes_eq(line_buf[0..n_pre0], b"a  b") { return 224u32 }

    // WS_PRE_WRAP preserves spaces and wraps on max_width.
    let pw_in: []u8 = b"aa  bb cc"
    let p_pw: PrepareResult = PrepareTokens(pw_in, PrepareOptions.{ white_space: WS_PRE_WRAP, tab_size: 4 }, toks)
    MeasureTokensMonospace(pw_in, 1.0, WS_PRE_WRAP, toks, p_pw.token_count)
    let l_pw: LayoutResult = LayoutRanges(pw_in, toks, p_pw.token_count, LayoutOptions.{ max_width: 6.0, line_height: 1.0, white_space: WS_PRE_WRAP, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_pw.err != TL_OK || l_pw.metrics.line_count != 2 { return 225u32 }

    // WS_PRE_LINE preserves newlines while collapsing spaces.
    let pl_in: []u8 = b"  one   two\n   three   four"
    let p_pl: PrepareResult = PrepareTokens(pl_in, PrepareOptions.{ white_space: WS_PRE_LINE, tab_size: 4 }, toks)
    MeasureTokensMonospace(pl_in, 1.0, WS_PRE_LINE, toks, p_pl.token_count)
    let l_pl: LayoutResult = LayoutRanges(pl_in, toks, p_pl.token_count, LayoutOptions.{ max_width: 99.0, line_height: 1.0, white_space: WS_PRE_LINE, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_pl.err != TL_OK || l_pl.metrics.line_count != 2 { return 226u32 }
    let n_pl0: usize = FormatLineText(pl_in, &lines[0], toks, WS_PRE_LINE, line_buf)
    if !tl_bytes_eq(line_buf[0..n_pl0], b"one two") { return 227u32 }

    // OVERFLOW_ELLIPSIS clamps max_lines and appends UTF-8 ellipsis.
    let el_in: []u8 = b"hello world again"
    let p_el: PrepareResult = PrepareTokens(el_in, PrepareOptions.{ white_space: WS_NORMAL, tab_size: 4 }, toks)
    MeasureTokensMonospace(el_in, 1.0, WS_NORMAL, toks, p_el.token_count)
    let l_el: LayoutResult = LayoutRanges(el_in, toks, p_el.token_count, LayoutOptions.{ max_width: 8.0, line_height: 1.0, max_lines: 1, overflow: OVERFLOW_ELLIPSIS, white_space: WS_NORMAL, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_el.err != TL_OK || !l_el.metrics.truncated || !lines[0].ellipsis || l_el.metrics.line_count != 1 { return 228u32 }
    if lines[0].width > 8.0 { return 229u32 }
    let n_el: usize = FormatLineText(el_in, &lines[0], toks, WS_NORMAL, line_buf)
    if !tl_bytes_eq(line_buf[0..n_el], b"hello\xe2\x80\xa6") { return 230u32 }

    // Soft hyphen breaks with '-' when hyphen fits.
    let sh_in: []u8 = b"hi\xc2\xadthere"
    let p_sh: PrepareResult = PrepareTokens(sh_in, PrepareOptions.{ white_space: WS_NORMAL, tab_size: 4 }, toks)
    MeasureTokensMonospace(sh_in, 1.0, WS_NORMAL, toks, p_sh.token_count)
    let l_sh: LayoutResult = LayoutRanges(sh_in, toks, p_sh.token_count, LayoutOptions.{ max_width: 5.0, line_height: 1.0, white_space: WS_NORMAL, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_sh.err != TL_OK || l_sh.metrics.line_count != 2 || !lines[0].soft_break { return 231u32 }
    let n_sh0: usize = FormatLineText(sh_in, &lines[0], toks, WS_NORMAL, line_buf)
    if !tl_bytes_eq(line_buf[0..n_sh0], b"hi-") { return 232u32 }

    // 10. Shelf-packing GPU GlyphAtlas.
    var atlas: GlyphAtlas = GlyphAtlas.{}
    AtlasInit(&mut atlas, 32, 32, 1, atlas_entries)
    let k1: GlyphKey = GlyphKey.{ font_id: 1u32, glyph_id: 10u32 }
    let k2: GlyphKey = GlyphKey.{ font_id: 1u32, glyph_id: 20u32 }
    let k3: GlyphKey = GlyphKey.{ font_id: 1u32, glyph_id: 30u32 }
    let k_big: GlyphKey = GlyphKey.{ font_id: 1u32, glyph_id: 99u32 }
    let r1: AtlasPackResult = AtlasPack(&mut atlas, atlas_entries, k1, 14, 10)
    if r1.err != TL_OK || r1.rect.x != 1 || r1.rect.y != 1 { return 301u32 }
    if tl_abs(r1.rect.u0 - 1.0 / 32.0) > 0.0001 || tl_abs(r1.rect.v1 - 11.0 / 32.0) > 0.0001 { return 302u32 }
    // Idempotent re-pack & mismatched dimension rejection.
    let r1_dup: AtlasPackResult = AtlasPack(&mut atlas, atlas_entries, k1, 14, 10)
    if r1_dup.err != TL_OK || r1_dup.rect.x != r1.rect.x { return 303u32 }
    if AtlasPack(&mut atlas, atlas_entries, k1, 12, 10).err != TL_ERR_INVALID_ARG { return 304u32 }
    let r2: AtlasPackResult = AtlasPack(&mut atlas, atlas_entries, k2, 14, 12)
    if r2.err != TL_OK || r2.rect.x != 17 || r2.rect.y != 1 { return 305u32 }
    // Wraps to row 2 (y = 1 + 14 + 1 = 15).
    let r3: AtlasPackResult = AtlasPack(&mut atlas, atlas_entries, k3, 14, 10)
    if r3.err != TL_OK || r3.rect.x != 1 || r3.rect.y != 15 { return 306u32 }
    // Overflow increments counter.
    if AtlasPack(&mut atlas, atlas_entries, k_big, 40, 10).err != TL_ERR_ATLAS_FULL { return 307u32 }
    if AtlasOverflowCount(&atlas) != 1u64 || AtlasLen(&atlas) != 3 { return 308u32 }
    // Evict compacts remaining entries.
    if !AtlasEvict(&mut atlas, atlas_entries, k1) || AtlasEvict(&mut atlas, atlas_entries, k1) { return 309u32 }
    if AtlasLookup(&atlas, atlas_entries, k1).found || AtlasLen(&atlas) != 2 { return 310u32 }
    let lk2: AtlasLookupResult = AtlasLookup(&atlas, atlas_entries, k2)
    if !lk2.found || lk2.rect.x != 1 || lk2.rect.y != 1 { return 311u32 }
    AtlasReset(&mut atlas, atlas_entries)
    if AtlasLen(&atlas) != 0 || AtlasOverflowCount(&atlas) != 0u64 { return 312u32 }

    // 11. SDF & MSDF rasterizer + Median3 + SignedDistance.
    if Median3(3.0, 1.0, 2.0) != 2.0 || DecodeMSDF(0.2, 0.8, 0.5) != 0.5 { return 401u32 }
    if Median3Bytes(200u8, 50u8, 120u8) != 120u8 || DecodeMSDFByte(200u8, 50u8, 120u8) != 120u8 { return 402u32 }
    if tl_abs(SignedDistance(0.5, 4.0)) > 0.0001 || tl_abs(SignedDistance(1.0, 4.0) - 4.0) > 0.0001 { return 403u32 }

    // Square outline (4 edges exercises closing-corner color protection).
    pts[0] = OutlinePoint.{ x: 4.0, y: 4.0 }
    pts[1] = OutlinePoint.{ x: 20.0, y: 4.0 }
    pts[2] = OutlinePoint.{ x: 20.0, y: 20.0 }
    pts[3] = OutlinePoint.{ x: 4.0, y: 20.0 }
    contours[0] = OutlineContour.{ start: 0u32, count: 4u32 }
    let sdf_sq: GlyphBitmapInfo = RasterizeSDF(pts[0..4], contours[0..1], 24, 24, 4.0, pixels)
    if sdf_sq.err != TL_OK || sdf_sq.channels != 1 || sdf_sq.byte_len != 576 { return 404u32 }
    if pixels[12 * 24 + 12] <= 200u8 || pixels[0] >= 120u8 { return 405u32 }
    let msdf_sq: GlyphBitmapInfo = RasterizeMSDF(pts[0..4], contours[0..1], 24, 24, 4.0, pixels)
    if msdf_sq.err != TL_OK || msdf_sq.channels != 3 || msdf_sq.byte_len != 1728 { return 406u32 }
    let ci_mid: usize = (12 * 24 + 12) * 3
    if DecodeMSDFByte(pixels[ci_mid], pixels[ci_mid + 1], pixels[ci_mid + 2]) <= 200u8 { return 407u32 }
    if DecodeMSDFByte(pixels[0], pixels[1], pixels[2]) >= 120u8 { return 408u32 }
    // Verify multi-channel edges carry distinct RGB distances near a corner (x=4, y=4).
    let corner_i: usize = (4 * 24 + 4) * 3
    if pixels[corner_i] == pixels[corner_i + 1] && pixels[corner_i + 1] == pixels[corner_i + 2] {
        return 409u32
    }

    // Donut outline (even-odd hole center must be outside < 128).
    pts[4] = OutlinePoint.{ x: 9.0, y: 9.0 }
    pts[5] = OutlinePoint.{ x: 15.0, y: 9.0 }
    pts[6] = OutlinePoint.{ x: 15.0, y: 15.0 }
    pts[7] = OutlinePoint.{ x: 9.0, y: 15.0 }
    contours[1] = OutlineContour.{ start: 4u32, count: 4u32 }
    let sdf_donut: GlyphBitmapInfo = RasterizeSDF(pts[0..8], contours[0..2], 24, 24, 4.0, pixels)
    if sdf_donut.err != TL_OK || pixels[12 * 24 + 12] >= 128u8 || pixels[6 * 24 + 12] <= 128u8 {
        return 410u32
    }

    // Real error checks for RasterizeSDF.
    if RasterizeSDF(pts[0..4], contours[0..1], 24, 24, 0.0, pixels).err != TL_ERR_INVALID_RANGE { return 411u32 }
    if RasterizeSDF(pts[0..4], contours[0..0], 24, 24, 4.0, pixels).err != TL_ERR_INVALID_OUTLINE { return 412u32 }
    if RasterizeSDF(pts[0..4], contours[0..1], 24, 24, 4.0, pixels[0..10]).err != TL_ERR_BUFFER_FULL { return 413u32 }

    // Real extracted 'O' glyph from DejaVuSans-Bold -> SDF + MSDF with inner counter hole.
    let o_res: OutlineExtractResult = ExtractGlyphOutline(&dv_res.face, dejavu_b, dv_o, 0.012, 3, pts, contours)
    if o_res.err != TL_OK || o_res.contour_count < 2u32 { return 420u32 }
    var opi: u32 = 0u32
    while opi < o_res.point_count {
        pts[opi as usize] = OutlinePoint.{ x: pts[opi as usize].x + 2.0, y: pts[opi as usize].y + 2.0 }
        opi = opi + 1u32
    }
    let o_sdf: GlyphBitmapInfo = RasterizeSDF(pts[0..o_res.point_count as usize], contours[0..o_res.contour_count as usize], 24, 24, 4.0, pixels)
    if o_sdf.err != TL_OK { return 421u32 }
    var seen_in: bool = false
    var seen_out: bool = false
    var opx: usize = 0
    while opx < o_sdf.byte_len {
        if pixels[opx] > 128u8 { seen_in = true }
        if pixels[opx] < 128u8 { seen_out = true }
        opx = opx + 1
    }
    if !seen_in || !seen_out { return 422u32 }
    let o_msdf: GlyphBitmapInfo = RasterizeMSDF(pts[0..o_res.point_count as usize], contours[0..o_res.contour_count as usize], 24, 24, 4.0, pixels)
    if o_msdf.err != TL_OK || o_msdf.channels != 3 { return 423u32 }

    // Tab stop advancement in WS_PRE_WRAP (tab_size = 4, space_width = 1.0).
    let tab_in: []u8 = b"a\tb"
    let p_tab: PrepareResult = PrepareTokens(tab_in, PrepareOptions.{ white_space: WS_PRE_WRAP, tab_size: 4 }, toks)
    MeasureTokensMonospace(tab_in, 1.0, WS_PRE_WRAP, toks, p_tab.token_count)
    let l_tab: LayoutResult = LayoutRanges(tab_in, toks, p_tab.token_count, LayoutOptions.{ max_width: 99.0, line_height: 1.0, white_space: WS_PRE_WRAP, tab_size: 4, space_width: 1.0, hyphen_width: 1.0, ellipsis_width: 1.0 }, lines)
    if l_tab.err != TL_OK || l_tab.metrics.line_count != 1 || tl_abs(lines[0].width - 5.0) > 0.0001 {
        return 424u32
    }

    return 4242u32
}
`

func TestStdlibTextlayoutEndToEndZeroAlloc(t *testing.T) {
	ftlc, ferr := c23.FindFTLC()
	if ferr != nil {
		t.Fatalf("ftlc required: %v", ferr)
	}
	src, ok := stdlib.Source("textlayout")
	if !ok {
		t.Fatal("stdlib.Source(textlayout) missing")
	}
	fullSrc := string(src) + textlayoutTestDriver
	mod, diags, err := frontend.Compile("textlayout_e2e.kd", []byte(fullSrc))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(fullSrc), diags))
	}
	// Force noinline on every function so ftlc --facts reports every user function individually.
	for _, fn := range mod.Funcs {
		fn.AssertFacts = append(fn.AssertFacts, ir.AssertFact{Field: "allocates", Value: "none"})
	}
	cRes, err := c23.Emit(mod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	entry := cRes.FuncNames["VerifyTextlayout"]
	if entry == "" {
		t.Fatal("missing VerifyTextlayout symbol")
	}

	cDriver := `
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>

static uint8_t g_f1[2 * 1024 * 1024];
static uint8_t g_f2[2 * 1024 * 1024];
static uint8_t g_f3[2 * 1024 * 1024];

static size_t load_file(const char *path, uint8_t *buf, size_t cap) {
    FILE *f = fopen(path, "rb");
    if (!f) return 0;
    size_t got = fread(buf, 1, cap, f);
    fclose(f);
    return got;
}

static kd_OutlinePoint g_pts[4096];
static kd_OutlineContour g_contours[256];
static kd_ShapedGlyph g_glyphs[256];
static kd_LayoutToken g_toks[256];
static kd_LineRange g_lines[64];
static kd_AtlasEntry g_atlas[64];
static uint8_t g_pixels[4096];
static uint8_t g_line_buf[256];

int main(void) {
    size_t n1 = load_file("/usr/share/fonts/truetype/ubuntu/Ubuntu-B.ttf", g_f1, sizeof(g_f1));
    size_t n2 = load_file("/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf", g_f2, sizeof(g_f2));
    size_t n3 = load_file("/usr/share/fonts/truetype/ubuntu/UbuntuMono-R.ttf", g_f3, sizeof(g_f3));
    if (n1 == 0 || n2 == 0 || n3 == 0) {
        fprintf(stderr, "missing system fonts\n");
        return 2;
    }
    uint32_t rc = ` + entry + `(
        (kd_slice_u8){g_f1, n1},
        (kd_slice_u8){g_f2, n2},
        (kd_slice_u8){g_f3, n3},
        (kd_slice_mut_s_OutlinePoint){g_pts, 4096},
        (kd_slice_mut_s_OutlineContour){g_contours, 256},
        (kd_slice_mut_s_ShapedGlyph){g_glyphs, 256},
        (kd_slice_mut_s_LayoutToken){g_toks, 256},
        (kd_slice_mut_s_LineRange){g_lines, 64},
        (kd_slice_mut_s_AtlasEntry){g_atlas, 64},
        (kd_slice_mut_u8){g_pixels, 4096},
        (kd_slice_mut_u8){g_line_buf, 256}
    );
    printf("%u\n", (unsigned)rc);
    return rc == 4242u ? 0 : 1;
}
`
	tmp := t.TempDir()
	cp := filepath.Join(tmp, "textlayout_e2e.c")
	bp := filepath.Join(tmp, "textlayout_e2e")
	fp := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cp, []byte(cRes.Source+cDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+fp, cp, "-o", bp).CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile failed: %v\n%s", err, string(out))
	}
	fraw, err := os.ReadFile(fp)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string          `json:"name"`
			Runtime   bool            `json:"runtime"`
			Allocates json.RawMessage `json:"allocates"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(fraw, &facts); err != nil {
		t.Fatal(err)
	}
	checked := make(map[string]bool)
	for _, fn := range facts.Functions {
		if fn.Runtime || fn.Name == "main" || fn.Name == "load_file" {
			continue
		}
		if string(fn.Allocates) != "null" {
			t.Fatalf("ftlc --facts for %s: expected allocates: null, got %s", fn.Name, fn.Allocates)
		}
		checked[fn.Name] = true
	}
	for _, sym := range cRes.FuncNames {
		if !checked[sym] {
			t.Fatalf("missing ftlc allocation facts for %s (%d checked)", sym, len(checked))
		}
	}
	out, err := exec.Command(bp).CombinedOutput()
	if err != nil {
		t.Fatalf("textlayout_e2e failed (rc=%s): %v", strings.TrimSpace(string(out)), err)
	}
	if got := strings.TrimSpace(string(out)); got != "4242" {
		t.Fatalf("got %s, want 4242", got)
	}
	t.Logf("std.textlayout e2e PASS: rc=4242 | %d/%d Kuda funcs allocates: null (all %d checked funcs zero-alloc)", len(cRes.FuncNames), len(cRes.FuncNames), len(checked))
}
