package stdlib_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	task "github.com/odvcencio/kuda/internal/taskwire"
	"github.com/odvcencio/kuda/stdlib"
)

func TestTaskFTLC(t *testing.T) {
	src, _ := stdlib.Source("task")
	m, d, e := frontend.Compile("task.kd", src)
	if e != nil {
		t.Fatal(e, d)
	}
	opts := c23.DefaultOptions()
	opts.EnableDCE = false
	r, e := c23.Emit(m, opts)
	if e != nil {
		t.Fatal(e)
	}
	p, e := (task.Envelope{FnTableID: 1, Budget: ir.TaskBudget{MaxThreads: 1, TimeoutMillis: 9}, Env: []byte("abc")}).MarshalBinary()
	if e != nil {
		t.Fatal(e)
	}
	q, e := (task.Record{Kind: task.SignalReceived, Seq: 1, Payload: []byte("xyz")}).MarshalBinary()
	if e != nil {
		t.Fatal(e)
	}
	var b strings.Builder
	b.WriteString(r.Source)
	for i, v := range [][]byte{p, q} {
		fmt.Fprintf(&b, "static uint8_t data%d[]={", i)
		for _, x := range v {
			fmt.Fprintf(&b, "%d,", x)
		}
		b.WriteString("};\n")
	}
	b.WriteString(`
int main(void){
    kd_slice_u8 a={data0,sizeof(data0)},b={data1,sizeof(data1)};
    if(std_task_Crc32c((kd_slice_u8){(const uint8_t*)"123456789",9})!=0xe3069283u)return 1;
    if(!std_task_Kdt1ValidateHeader(a))return 2;
    if(!std_task_Kdj1ValidateHeader(b))return 3;
    data0[148]^=1;data1[64]^=1;
    if(std_task_Kdt1ValidateHeader(a)||std_task_Kdj1ValidateHeader(b))return 4;
    double xs[513]={0};xs[0]=1e20;xs[256]=-1e20;xs[257]=1;xs[512]=2;
    if(std_task_ParFoldTreeSumF64((kd_slice_f64){xs,513})!=2)return 5;
    return 0;
}
`)
	dir := t.TempDir()
	c := filepath.Join(dir, "task.c")
	bin := filepath.Join(dir, "task")
	facts := bin + ".json"
	if e = os.WriteFile(c, []byte(b.String()), 0600); e != nil {
		t.Fatal(e)
	}
	if out, e := exec.Command("ftlc", "-O3", "-Werror", "--facts="+facts, c, "-o", bin).CombinedOutput(); e != nil {
		t.Fatalf("%v %.1500s", e, out)
	}
	data, e := os.ReadFile(facts)
	if e != nil {
		t.Fatal(e)
	}
	_, zero, n, e := c23.ParseFTLCFactsDetailed(data)
	if e != nil || !zero || n == 0 {
		t.Fatalf("functions=%d zero=%t %v", n, zero, e)
	}
	if out, e := exec.Command(bin).CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	t.Logf("%d functions, allocates=null", n)
}
