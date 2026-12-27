package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func moduleUsesGrants(mod *ir.Module) bool {
	if mod == nil {
		return false
	}
	if len(mod.CapBindings) > 0 || len(mod.CapInterfaces) > 0 {
		return true
	}
	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		if fn.Ret.Kind == ir.TypeGrant {
			return true
		}
		for _, p := range fn.Params {
			if p.Type.Kind == ir.TypeGrant {
				return true
			}
		}
	}
	return false
}

// emitGrantRuntime emits the fixed 256-entry generational Plan 9 grant table
// outside fiber stacks (zero heap allocation, <= 128 B scratch per call).
func emitGrantRuntime(b *strings.Builder, mod *ir.Module) {
	b.WriteString("/* Wave 4C: fixed 256-entry generational capability grant table */\n")
	b.WriteString("typedef struct { uint32_t slot; uint32_t gen; } kd_grant_t;\n")
	b.WriteString("typedef struct { int32_t err; kd_grant_t val; } kd_res_grant_t;\n")
	b.WriteString("typedef struct { int32_t err; size_t val; } kd_res_grant_sz_t;\n")
	b.WriteString("typedef struct { const char *path; uint32_t id; uint8_t mode; uint8_t verbs; uint16_t _pad; } kd_cap_binding_t;\n")
	b.WriteString("typedef struct {\n")
	b.WriteString("  uint8_t active;\n")
	b.WriteString("  uint8_t revoked;\n")
	b.WriteString("  uint8_t retired;\n")
	b.WriteString("  uint8_t depth;\n")
	b.WriteString("  uint8_t owns_fid;\n")
	b.WriteString("  uint8_t mode;\n")
	b.WriteString("  uint8_t verbs;\n")
	b.WriteString("  uint8_t _pad;\n")
	b.WriteString("  uint32_t gen;\n")
	b.WriteString("  int32_t parent_slot;\n")
	b.WriteString("  uint32_t parent_gen;\n")
	b.WriteString("  uint32_t binding_id;\n")
	b.WriteString("  uint32_t fid;\n")
	b.WriteString("  const char *path;\n")
	b.WriteString("} kd_grant_slot_t;\n")
	b.WriteString("static kd_grant_slot_t kd_grants[256];\n")
	b.WriteString("static uint32_t kd_grant_next_fid = 1u;\n")
	b.WriteString("typedef int32_t (*kd_cap_dispatch_fn)(uint32_t fid, uint8_t verb, uint8_t *buf, size_t len, size_t *out_n);\n")
	b.WriteString("static kd_cap_dispatch_fn kd_cap_dispatch = NULL;\n")
	b.WriteString("static void (*kd_cap_close)(uint32_t fid) = NULL;\n")
	fmt.Fprintf(b, "static const kd_cap_binding_t kd_cap_bindings[] = {\n")
	for _, bind := range mod.CapBindings {
		if bind == nil {
			continue
		}
		fmt.Fprintf(b, "  { %s, %du, %du, %du, 0u },\n", escapeCString(bind.Path), bind.ID, uint8(bind.Mode), uint8(bind.VerbMask))
	}
	b.WriteString("  { \"\", 0u, 0u, 0u, 0u }\n};\n")
	b.WriteString(`static const kd_cap_binding_t *kd_grant_find_binding(uint32_t id) {
  for (size_t i = 0; kd_cap_bindings[i].id != 0u; i++) {
    if (kd_cap_bindings[i].id == id) return &kd_cap_bindings[i];
  }
  return NULL;
}
static int kd_grant_prefix_subsumes(const char *p, const char *c) {
  if (!p || !c) return 0;
  size_t i = 0;
  while (p[i] != '\0') {
    if (p[i] != c[i]) return 0;
    i++;
  }
  return c[i] == '\0' || c[i] == '/' || (i > 0 && p[i-1] == '/');
}
static int kd_grant_mode_subsumes(uint8_t have, uint8_t need) {
  if (need == 0u || have == need) return 1;
  if (have == 5u) return 1;
  if (have == 4u) return need == 1u || need == 2u || need == 3u || need == 4u;
  if (have == 2u || have == 3u) return need == 1u;
  return 0;
}
static int32_t kd_grant_validate(kd_grant_t h) {
  if (h.slot >= 256u || h.gen == 0u) return 9;
  kd_grant_slot_t *s = &kd_grants[h.slot];
  if (!s->active || s->retired || s->gen != h.gen || s->revoked) return 9;
  int32_t ps = s->parent_slot;
  uint32_t pg = s->parent_gen;
  for (int hops = 0; ps >= 0 && hops <= 8; hops++) {
    if (ps >= 256) return 9;
    kd_grant_slot_t *p = &kd_grants[ps];
    if (!p->active || p->retired || p->gen != pg || p->revoked) return 9;
    ps = p->parent_slot;
    pg = p->parent_gen;
  }
  return 0;
}
static kd_res_grant_t kd_grant_acquire(uint32_t binding_id) {
  kd_res_grant_t out = { 0, { 0u, 0u } };
  const kd_cap_binding_t *bind = kd_grant_find_binding(binding_id);
  if (!bind) { out.err = 13; return out; }
  for (uint32_t i = 0; i < 256u; i++) {
    if (!kd_grants[i].active && !kd_grants[i].retired) {
      uint32_t ng = kd_grants[i].gen + 1u;
      if (ng == 0u) { kd_grants[i].retired = 1; continue; }
      kd_grants[i].active = 1;
      kd_grants[i].revoked = 0;
      kd_grants[i].depth = 0;
      kd_grants[i].owns_fid = 1;
      kd_grants[i].mode = bind->mode;
      kd_grants[i].verbs = bind->verbs;
      kd_grants[i].gen = ng;
      kd_grants[i].parent_slot = -1;
      kd_grants[i].parent_gen = 0u;
      kd_grants[i].binding_id = bind->id;
      kd_grants[i].fid = kd_grant_next_fid++;
      kd_grants[i].path = bind->path;
      out.val.slot = i;
      out.val.gen = ng;
      return out;
    }
  }
  out.err = 28;
  return out;
}
static kd_res_grant_t kd_grant_delegate(kd_grant_t parent, uint32_t binding_id) {
  kd_res_grant_t out = { 0, { 0u, 0u } };
  int32_t ve = kd_grant_validate(parent);
  if (ve != 0) { out.err = ve; return out; }
  const kd_cap_binding_t *bind = kd_grant_find_binding(binding_id);
  if (!bind) { out.err = 13; return out; }
  kd_grant_slot_t *p = &kd_grants[parent.slot];
  if (p->depth >= 8u) { out.err = 13; return out; }
  if (!kd_grant_prefix_subsumes(p->path, bind->path) ||
      !kd_grant_mode_subsumes(p->mode, bind->mode) ||
      ((bind->verbs & (uint8_t)(~p->verbs)) != 0u)) {
    out.err = 13;
    return out;
  }
  for (uint32_t i = 0; i < 256u; i++) {
    if (!kd_grants[i].active && !kd_grants[i].retired) {
      uint32_t ng = kd_grants[i].gen + 1u;
      if (ng == 0u) { kd_grants[i].retired = 1; continue; }
      kd_grants[i].active = 1;
      kd_grants[i].revoked = 0;
      kd_grants[i].depth = (uint8_t)(p->depth + 1u);
      kd_grants[i].owns_fid = 0;
      kd_grants[i].mode = bind->mode;
      kd_grants[i].verbs = bind->verbs;
      kd_grants[i].gen = ng;
      kd_grants[i].parent_slot = (int32_t)parent.slot;
      kd_grants[i].parent_gen = parent.gen;
      kd_grants[i].binding_id = bind->id;
      kd_grants[i].fid = p->fid;
      kd_grants[i].path = bind->path;
      out.val.slot = i;
      out.val.gen = ng;
      return out;
    }
  }
  out.err = 28;
  return out;
}
static kd_res_grant_sz_t kd_grant_invoke(kd_grant_t h, uint8_t verb_bit, uint8_t need_mode, uint8_t *buf, size_t len) {
  kd_res_grant_sz_t out = { 0, 0u };
  int32_t ve = kd_grant_validate(h);
  if (ve != 0) { out.err = ve; return out; }
  kd_grant_slot_t *s = &kd_grants[h.slot];
  if ((s->verbs & verb_bit) == 0u || !kd_grant_mode_subsumes(s->mode, need_mode)) {
    out.err = 13;
    return out;
  }
  if (!kd_cap_dispatch) { out.err = 13; return out; }
  size_t n = 0;
  int32_t de = kd_cap_dispatch(s->fid, verb_bit, buf, len, &n);
  if (de != 0) { out.err = de; return out; }
  out.val = n;
  return out;
}
static void kd_grant_revoke(kd_grant_t h) {
  if (h.slot >= 256u || h.gen == 0u) return;
  kd_grant_slot_t *s = &kd_grants[h.slot];
  if (!s->active || s->retired || s->gen != h.gen) return;
  s->revoked = 1;
  int changed = 1;
  while (changed) {
    changed = 0;
    for (uint32_t i = 0; i < 256u; i++) {
      kd_grant_slot_t *c = &kd_grants[i];
      if (!c->active || c->revoked || c->parent_slot < 0) continue;
      kd_grant_slot_t *p = &kd_grants[c->parent_slot];
      if (!p->active || p->gen != c->parent_gen || p->revoked) {
        c->revoked = 1;
        changed = 1;
      }
    }
  }
}
static void kd_grant_clunk(kd_grant_t h) {
  if (h.slot >= 256u || h.gen == 0u) return;
  kd_grant_slot_t *s = &kd_grants[h.slot];
  if (!s->active || s->gen != h.gen) return;
  s->active = 0;
  s->revoked = 1;
  if (s->gen == 0xffffffffu) s->retired = 1;
  if (s->owns_fid) {
    for (uint32_t i = 0; i < 256u; i++) {
      kd_grant_slot_t *c = &kd_grants[i];
      if (c->active && c->parent_slot == (int32_t)h.slot && c->parent_gen == h.gen) {
        c->revoked = 1;
      }
    }
    if (kd_cap_close) kd_cap_close(s->fid);
    s->owns_fid = 0;
  }
  s->parent_slot = -1;
  s->parent_gen = 0u;
}

`)
}
