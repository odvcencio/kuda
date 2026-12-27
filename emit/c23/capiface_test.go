package c23

import (
	"context"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestCapBindingStructZeroImplicitPadding(t *testing.T) {
	mod := &ir.Module{
		CapBindings: []*ir.CapBinding{
			{ID: 1, Path: "/clock/mono", Mode: ir.CapRO, VerbMask: 1},
		},
	}
	var b strings.Builder
	emitGrantRuntime(&b, mod)
	src := b.String()

	const wantDecl = "typedef struct { const char *path; uint32_t id; uint8_t mode; uint8_t verbs; uint16_t _pad; } kd_cap_binding_t;"
	if !strings.Contains(src, wantDecl) {
		t.Fatalf("missing packed kd_cap_binding_t definition:\n%s", src)
	}
	if !strings.Contains(src, `{ "/clock/mono", 1u, 2u, 1u, 0u }`) {
		t.Fatalf("missing reordered binding initializer:\n%s", src)
	}
	if !strings.Contains(src, `{ "", 0u, 0u, 0u, 0u }`) {
		t.Fatalf("missing reordered sentinel initializer:\n%s", src)
	}

	// Verify with ftlc -Wpadded if available.
	if ftlc, err := FindFTLC(); err == nil {
		harness := "#include <stddef.h>\n#include <stdint.h>\n" + src +
			"\nint main(void) { return (int)(sizeof(kd_cap_binding_t) != 16u); }\n"
		out := t.TempDir() + "/cap_pad"
		if _, err := BuildCSource(context.Background(), harness, BuildOptions{
			FTLCPath:   ftlc,
			OutputPath: out,
			NoCache:    true,
		}); err != nil {
			t.Fatalf("ftlc build of kd_cap_binding_t failed: %v", err)
		}
	}
}
