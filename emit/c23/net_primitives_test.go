package c23

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNetAddressRoundTrip(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skip(err)
	}
	var b strings.Builder
	b.WriteString(`#include <stdint.h>
#include <stddef.h>
#include <string.h>
typedef struct { const uint8_t *ptr; size_t len; } kd_str_t;
`)
	emitNetIORuntime(&b)
	b.WriteString(`
static int check(const char *input, const char *want) {
    kd_net_addr a;
    kd_str_t s = { (const uint8_t *)input, strlen(input) };
    if (kd_net_parse_addr(s,&a)) return !want;
    if (!want) return 0;
    uint8_t dst[64];
    kd_io_res_usize r = kd_net_format_addr(&a,dst,sizeof(dst),1);
    if (r.err || r.val != strlen(want) || memcmp(dst,want,r.val+1)) return 0;
    return kd_net_format_addr(&a,dst,r.val,1).err == ENOSPC;
}
int main(void) {
    if (!check("127.0.0.1:80","127.0.0.1:80") || !check(":0","0.0.0.0:0")) return 1;
    if (!check("[::1]:0","[::1]:0") || !check("[::]:65535","[::]:65535")) return 2;
    if (!check("[2001:db8:0:0:1:0:0:2]:443","[2001:db8::1:0:0:2]:443")) return 3;
    if (!check("::1:80",NULL) || !check("[::2]:65536",NULL) || !check("bad:1",NULL)) return 4;
    return 0;
}
`)
	out := filepath.Join(t.TempDir(), "address")
	res, err := BuildCSource(t.Context(), b.String(), BuildOptions{OutputPath: out, NoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.AllZeroAlloc {
		t.Fatal("address formatting allocated")
	}
	if err := exec.Command(out).Run(); err != nil {
		t.Fatal(err)
	}
}
