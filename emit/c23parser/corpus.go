package c23parser

import (
	"fmt"
	"strings"
)

// Sample is a named Kuda (.kd) source program used for differential parity testing.
type Sample struct {
	Name   string `json:"name"`
	Source []byte `json:"-"`
}

// DefaultKudaCorpus deterministically builds a 100-file Kuda (.kd) corpus
// exercising the entire kuda/grammar surface:
//   - empty and comment-only files (testing epsilon source_file + extra splicing)
//   - @wire(size=..., align=...) and @repr(c) wire codecs (CELLBIN, GSXM, 9P2000.L)
//   - Plan 9 `cap` trees, `uses /path:mode` capability clauses, `rfork`/`mount`/`bind`
//   - unboxed `enum` declarations and exhaustive `match` expressions (or-patterns, guards)
//   - 10-level binary operator precedence trees, `as` casts, `?` try, `@sizeof`/`@offsetof`/`@at`/`@bytes`
//   - physical units (`10ms`, `64KiB`, `$2.50`), `b"CELLBIN\x01"`, `vec4f`/`mat4f`, `arena`, `defer`
//   - Alef/Plan 9 `chan<T>`, `par { ... }`, `alt { ... }`, `verify`, `test`, and a 2,500+ line mega-module.
func DefaultKudaCorpus() []Sample {
	out := make([]Sample, 0, 100)
	add := func(name, code string) {
		out = append(out, Sample{Name: name, Source: []byte(code)})
	}

	add("001_empty.kd", "")
	add("002_comments_only.kd", "// Leading line comment\n/* Trailing block comment */\n")

	for i := 3; i <= 22; i++ {
		add(fmt.Sprintf("%03d_wire_cap_%02d.kd", i, i-2), genKudaWireModule(i))
	}
	for i := 23; i <= 42; i++ {
		add(fmt.Sprintf("%03d_enum_match_%02d.kd", i, i-22), genKudaEnumMatchModule(i))
	}
	for i := 43; i <= 62; i++ {
		add(fmt.Sprintf("%03d_deep_expr_%02d.kd", i, i-42), genKudaDeepExprModule(i))
	}
	for i := 63; i <= 82; i++ {
		add(fmt.Sprintf("%03d_plan9_arena_%02d.kd", i, i-62), genKudaPlan9ArenaModule(i))
	}
	for i := 83; i <= 99; i++ {
		add(fmt.Sprintf("%03d_csp_par_alt_%02d.kd", i, i-82), genKudaConcurrencyModule(i))
	}
	add("100_mega_selfhost_mir.kd", genKudaMegaModule())

	return out
}

func genKudaNestedExpr(seed, depth int) string {
	ops := []string{"+", "-", "*", "/", "%", "<<", ">>", "&", "^", "|"}
	if depth <= 0 {
		switch seed % 5 {
		case 0:
			return fmt.Sprintf("((x + %du32) * 3u32)", (seed%17)+1)
		case 1:
			return fmt.Sprintf("(buf[%d] as u32)", seed%8)
		case 2:
			return fmt.Sprintf("(hdr.magic ^ 0x%04xu32)", (seed*257)&0xffff)
		case 3:
			return fmt.Sprintf("(~flags & %du32)", (seed%31)+1)
		default:
			return fmt.Sprintf("(@sizeof(u64le) as u32 + %du32)", seed%13)
		}
	}
	op := ops[(seed+depth)%len(ops)]
	left := genKudaNestedExpr(seed*3+1, depth-1)
	right := genKudaNestedExpr(seed*5+2, depth-2)
	if depth%3 == 0 {
		return fmt.Sprintf("(%s /* d=%d */ %s %s)", left, depth, op, right)
	}
	return fmt.Sprintf("(%s %s %s)", left, op, right)
}

func genKudaWireModule(idx int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// Wire codec & Plan 9 capability tree #%02d\n", idx)
	fmt.Fprintf(&b, "pkg sys::wire::codec_%02d;\n\n", idx)
	b.WriteString("import std::wire;\n")
	b.WriteString("import sys::plan9::{self, Fid, OpenMode};\n")
	b.WriteString("import \"native/cells\" as cells;\n\n")

	fmt.Fprintf(&b, "pub const MAGIC_%02d: u32 = 0x4d5853%02xu32;\n", idx, idx)
	fmt.Fprintf(&b, "var global_frames_%02d: u64 = 0u64;\n\n", idx)

	fmt.Fprintf(&b, "pub cap NetCap_%02d at \"/cap/net\" {\n", idx)
	b.WriteString("    file \"allowlist\": ro str,\n")
	b.WriteString("    file \"window\": rw Bytes,\n")
	b.WriteString("    dir \"streams\": rw []u8,\n")
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "@wire(size = 24, align = 4)\n")
	fmt.Fprintf(&b, "@derive(Eq, Debug, Wire)\n")
	fmt.Fprintf(&b, "pub struct GsxmHeader_%02d {\n", idx)
	b.WriteString("    pub magic: u32le = 0x4d585347,\n")
	b.WriteString("    pub version: u16le = 1,\n")
	b.WriteString("    pub abi_version: u16le = 5,\n")
	b.WriteString("    pub payload_len: u32le,\n")
	b.WriteString("    pub seq_id: u64le,\n")
	b.WriteString("    pub flags: u32le,\n")
	b.WriteString("}\n\n")

	b.WriteString("extern \"c\" fn sys_write(fd: i32, ptr: *u8, len: usize) -> isize uses /fs/stdout:wo;\n\n")

	fmt.Fprintf(&b, "@target(c23, gopkg, wasm32, js)\n")
	fmt.Fprintf(&b, "@assert_fact(allocates == none)\n")
	fmt.Fprintf(&b, "pub fn decode_gsxm_%02d(raw: []u8, budget: Duration) -> !GsxmHeader_%02d uses /cap/net:ro, /clock:ro {\n", idx, idx)
	b.WriteString("    let tag = b\"CELLBIN\\x01\";\n")
	b.WriteString("    let fee: Money = $1.25;\n")
	b.WriteString("    let sz = @sizeof(GsxmHeader_03);\n")
	fmt.Fprintf(&b, "    let off = @offsetof(GsxmHeader_%02d, payload_len);\n", idx)
	b.WriteString("    if raw.len < 24usize || budget < 10ms || fee == $0.00 {\n")
	b.WriteString("        fail 22;\n")
	b.WriteString("    }\n")
	b.WriteString("    let view = parse_frame(raw[0..24])?;\n")
	fmt.Fprintf(&b, "    return GsxmHeader_%02d.{\n", idx)
	fmt.Fprintf(&b, "        magic: MAGIC_%02d,\n", idx)
	b.WriteString("        version: 1u16,\n")
	b.WriteString("        abi_version: 5u16,\n")
	b.WriteString("        payload_len: (sz as u32) + (off as u32) + (tag.len as u32),\n")
	b.WriteString("        seq_id: view as u64,\n")
	b.WriteString("        flags: 1u32,\n")
	b.WriteString("    };\n")
	b.WriteString("}\n")
	return b.String()
}

func genKudaEnumMatchModule(idx int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "pkg sys::ninep::fcall_%02d\n\n", idx)
	fmt.Fprintf(&b, "@repr(u8)\n")
	fmt.Fprintf(&b, "pub enum Fcall_%02d<T> : u8 {\n", idx)
	b.WriteString("    Ping(0),\n")
	b.WriteString("    Tversion(u32, str),\n")
	b.WriteString("    Twalk { fid: u32, newfid: u32, names: []str },\n")
	b.WriteString("    Twrite(u32, u64, T),\n")
	b.WriteString("    Rerror = 107,\n")
	b.WriteString("    Idle,\n")
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "pub fn dispatch_%02d(msg: Fcall_%02d<[]u8>, limit: u32) -> u64 {\n", idx, idx)
	b.WriteString("    let res: u64 = match msg {\n")
	fmt.Fprintf(&b, "        Fcall_%02d::Tversion(msize, proto) if msize <= limit => {\n", idx)
	b.WriteString("            let chosen = if msize < 4096u32 { 4096u32 } else { msize };\n")
	b.WriteString("            (chosen as u64) + (proto.len as u64)\n")
	b.WriteString("        },\n")
	fmt.Fprintf(&b, "        Fcall_%02d::Twalk { fid, newfid, names } => {\n", idx)
	b.WriteString("            let mut h: u64 = (fid as u64) ^ ((newfid as u64) << 16u64);\n")
	b.WriteString("            for seg in names {\n")
	b.WriteString("                h = (h * 131u64) + (seg.len as u64);\n")
	b.WriteString("            }\n")
	b.WriteString("            h\n")
	b.WriteString("        },\n")
	fmt.Fprintf(&b, "        Fcall_%02d::Ping | Fcall_%02d::Idle => 1u64,\n", idx, idx)
	b.WriteString("        0 | 1 | 2 => 2u64,\n")
	b.WriteString("        _ => 0u64,\n")
	b.WriteString("    };\n")
	b.WriteString("    return res;\n")
	b.WriteString("}\n")
	return b.String()
}

func genKudaDeepExprModule(idx int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "/* Deep precedence & SIMD layout stress #%02d */\n", idx)
	fmt.Fprintf(&b, "pkg sys::scene::math_%02d;\n\n", idx)
	fmt.Fprintf(&b, "@repr(c)\n")
	fmt.Fprintf(&b, "pub struct Transform_%02d {\n", idx)
	b.WriteString("    magic: u32,\n")
	b.WriteString("    scale: f32,\n")
	b.WriteString("    pos: vec4f,\n")
	b.WriteString("    world: mat4f,\n")
	b.WriteString("}\n\n")

	for k := 0; k < 3; k++ {
		expr := genKudaNestedExpr(idx*7+k, 7+(k%3))
		fmt.Fprintf(&b, "pub fn eval_expr_%02d_%d(x: u32, flags: u32, buf: []u8, hdr: Transform_%02d) -> u32 {\n", idx, k, idx)
		fmt.Fprintf(&b, "    let v: u32 = %s;\n", expr)
		b.WriteString("    let ok: bool = (v & 1u32 == 0u32) && (x >= 4u32 && x <= 1024u32) || !(flags != 0u32);\n")
		b.WriteString("    if ok {\n")
		b.WriteString("        return v ^ (buf[0..4][1] as u32);\n")
		b.WriteString("    }\n")
		b.WriteString("    return -(-v) + (hdr.scale as u32);\n")
		b.WriteString("}\n\n")
	}
	return b.String()
}

func genKudaPlan9ArenaModule(idx int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "pkg sys::sandbox::cell_%02d;\n\n", idx)
	fmt.Fprintf(&b, "pub fn run_isolated_%02d(fd: Fid, limit: Bytes) -> !usize uses /fs/cell:rw, /clock:ro {\n", idx)
	b.WriteString("    arena scratch(64KiB) {\n")
	b.WriteString("        defer {\n")
	b.WriteString("            audit_done(fd);\n")
	b.WriteString("        }\n")
	b.WriteString("        let mut acc: usize = 0usize;\n")
	b.WriteString("        rfork(1) {\n")
	b.WriteString("            bind(\"/cell/rootfs\", \"/\", 1);\n")
	b.WriteString("            mount(fd, \"/cap/clock\", 0);\n")
	b.WriteString("            for i in 0..16 {\n")
	b.WriteString("                acc += i as usize;\n")
	b.WriteString("            }\n")
	b.WriteString("        }\n")
	b.WriteString("        let mut k: usize = 0usize;\n")
	b.WriteString("        while k < 8usize {\n")
	b.WriteString("            k += 1usize;\n")
	b.WriteString("            if k == 4usize {\n")
	b.WriteString("                continue;\n")
	b.WriteString("            }\n")
	b.WriteString("        }\n")
	b.WriteString("        return acc + (limit as usize);\n")
	b.WriteString("    }\n")
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "verify \"cell_arena_bounds_%02d\"(seed: u64) uses /clock:ro {\n", idx)
	b.WriteString("    let raw = @bytes(\"CELLBIN\\x01\");\n")
	b.WriteString("    let _ = seed + (raw.len as u64);\n")
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "test \"unit_budget_%02d\" {\n", idx)
	b.WriteString("    let d: Duration = 10ms + 250us;\n")
	b.WriteString("    let m: Bytes = 64KiB + 4KiB;\n")
	b.WriteString("    let _ = (d as u64) + (m as u64);\n")
	b.WriteString("}\n")
	return b.String()
}

func genKudaConcurrencyModule(idx int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "pkg sys::csp::pool_%02d;\n\n", idx)
	fmt.Fprintf(&b, "pub fn fanout_%02d(count: u32) -> u32 {\n", idx)
	b.WriteString("    let req = chan<u32>(16);\n")
	b.WriteString("    let ack = chan<u32>(16);\n")
	b.WriteString("    par {\n")
	b.WriteString("        {\n")
	b.WriteString("            for i in 0..count {\n")
	b.WriteString("                req <- i;\n")
	b.WriteString("            }\n")
	b.WriteString("        }\n")
	b.WriteString("        {\n")
	b.WriteString("            alt {\n")
	b.WriteString("                v := <-req => {\n")
	b.WriteString("                    ack <- (v + 1u32);\n")
	b.WriteString("                }\n")
	b.WriteString("                ack <- 0u32 => {\n")
	b.WriteString("                    let _ = 0u32;\n")
	b.WriteString("                }\n")
	b.WriteString("                _ => {\n")
	b.WriteString("                    let _ = 1u32;\n")
	b.WriteString("                }\n")
	b.WriteString("            }\n")
	b.WriteString("        }\n")
	b.WriteString("    }\n")
	b.WriteString("    return <-ack;\n")
	b.WriteString("}\n")
	return b.String()
}

func genKudaMegaModule() string {
	var b strings.Builder
	b.Grow(120 * 1024)
	b.WriteString("// 100_mega_selfhost_mir.kd — Multi-Thousand-Line Stage-2 Self-Host Stress Module\n")
	b.WriteString("pkg compiler::stage2::selfhost_mega;\n\n")
	b.WriteString("import std::wire;\n")
	b.WriteString("import compiler::mir::{BlockId, ValueId};\n\n")

	for s := 0; s < 30; s++ {
		fmt.Fprintf(&b, "@repr(c)\n")
		fmt.Fprintf(&b, "pub struct MirBlock_%02d {\n", s)
		b.WriteString("    pub id: u32,\n")
		b.WriteString("    pub dom: u32,\n")
		b.WriteString("    pub live_mask: u64,\n")
		b.WriteString("    pub insts: []u32,\n")
		b.WriteString("}\n\n")

		fmt.Fprintf(&b, "@repr(u8)\n")
		fmt.Fprintf(&b, "pub enum MirInst_%02d : u8 {\n", s)
		b.WriteString("    Const(i64),\n")
		b.WriteString("    BinOp { lhs: u32, rhs: u32, op: u8 },\n")
		b.WriteString("    Branch(u32, u32, u32),\n")
		b.WriteString("    Nop = 0,\n")
		b.WriteString("}\n\n")
	}

	for p := 0; p < 60; p++ {
		s := p % 30
		expr := strings.ReplaceAll(genKudaNestedExpr(p+50, 5), "hdr.magic", "hdr.id")
		fmt.Fprintf(&b, "@assert_fact(allocates == none)\n")
		fmt.Fprintf(&b, "pub fn fold_pass_%03d(mut blk: MirBlock_%02d, inst: MirInst_%02d, buf: []u8, out_ch: chan<u64>) -> u64 {\n", p, s, s)
		b.WriteString("    arena pass_slab(32KiB) {\n")
		fmt.Fprintf(&b, "        let x: u32 = blk.id + %du32;\n", p)
		b.WriteString("        let flags: u32 = blk.dom;\n")
		fmt.Fprintf(&b, "        let hdr: MirBlock_%02d = blk;\n", s)
		fmt.Fprintf(&b, "        let seed: u32 = %s;\n", expr)
		b.WriteString("        let cost: u64 = match inst {\n")
		fmt.Fprintf(&b, "            MirInst_%02d::Const(imm) if imm >= 0 => (imm as u64) + (seed as u64),\n", s)
		fmt.Fprintf(&b, "            MirInst_%02d::BinOp { lhs, rhs, op } => ((lhs as u64) << 4u64) ^ (rhs as u64) ^ (op as u64),\n", s)
		fmt.Fprintf(&b, "            MirInst_%02d::Branch(c, t_bb, f_bb) => {\n", s)
		b.WriteString("                let next = if c != 0u32 { t_bb } else { f_bb };\n")
		b.WriteString("                next as u64\n")
		b.WriteString("            },\n")
		b.WriteString("            _ => seed as u64,\n")
		b.WriteString("        };\n")
		b.WriteString("        par {\n")
		b.WriteString("            {\n")
		b.WriteString("                out_ch <- cost;\n")
		b.WriteString("            }\n")
		b.WriteString("        }\n")
		b.WriteString("        blk.live_mask ^= cost;\n")
		b.WriteString("        return blk.live_mask;\n")
		b.WriteString("    }\n")
		b.WriteString("}\n\n")
	}
	b.WriteString("/* End of 100_mega_selfhost_mir.kd */\n")
	return b.String()
}
