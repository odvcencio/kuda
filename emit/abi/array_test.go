package abi_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/odvcencio/kuda/emit/abi"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

func TestFixedArrayCABI(t *testing.T) {
	src := []byte(`pkg samples
@export("Shift")
func Shift(mut values:[4]i64, n:i64)->[4]i64 {
  values[0]+=n
  values[3]+=n
  defer {values[0]=0}
  return values
}

@export("Rows")
func Rows(mut m:[2][3]i32)->[2][3]i32 {
   m[1][2]=42i32
   return m
}`)
	mod, ds, err := frontend.Compile("samples.kd", src)
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics(src, ds))
	}
	b, err := abi.Emit(mod, []abi.Target{abi.TargetC, abi.TargetPy})
	if err != nil {
		t.Fatal(err)
	}
	obj, err := c23.Emit(mod, c23.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("samples.h", string(b.Files["samples.h"]))
	write("samples.c", obj.Source)
	write("caller.c", `#include "samples.h"
int main(void) {
    int64_t values[4] = {1,2,3,4};
    struct kd_return_Shift shifted = Shift(values, 5);
    if (values[0] != 1 || values[3] != 4) return 1;
    if (shifted.items[0] != 6 || shifted.items[3] != 9) return 2;
    int32_t input[2][3] = {{1,2,3},{4,5,6}};
    struct kd_return_Rows rows = Rows(input);
    if (rows.items[0][2] != 3 || rows.items[1][2] != 42) return 3;
    return input[1][2] != 6;
}`)
	cc, err := exec.LookPath("clang")
	if err != nil {
		cc, err = exec.LookPath("gcc")
	}
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	for _, opt := range []string{"-O0", "-O3"} {
		path := filepath.Join(dir, "caller")
		cmd := exec.Command(cc, "-std=gnu2x", opt, "-Werror=return-local-addr", "-Werror=incompatible-pointer-types", "samples.c", "caller.c", "-lm", "-o", path)
		cmd.Dir = dir
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", opt, err, data)
		}
		if out, err := exec.Command(path).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", opt, err, out)
		}
	}

	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		return
	}
	write("samples.pyi", string(b.Files["samples.pyi"]))
	libFlag := "-shared"
	if runtime.GOOS == "darwin" {
		libFlag = "-dynamiclib"
	}
	shared := exec.Command(cc, "-std=gnu2x", "-O3", "-fPIC", libFlag, "samples.c", "-lm", "-o", "samples.so")
	shared.Dir = dir
	if out, err := shared.CombinedOutput(); err != nil {
		t.Fatalf("creating library: %v\n%s", err, out)
	}
	python := exec.Command(py, "-c", `import ctypes,runpy
types=runpy.run_path("samples.pyi")
lib=ctypes.CDLL("./samples.so")
array=ctypes.c_int64*4
values=array(1,2,3,4)
lib.Shift.argtypes=[array,ctypes.c_int64]
lib.Shift.restype=types["kd_return_Shift"]
a=lib.Shift(values,5)
b=lib.Shift(values,7)
assert list(values)==[1,2,3,4]
assert list(a.items)==[6,2,3,9] and list(b.items)==[8,2,3,11]
matrix=(ctypes.c_int32*3)*2
lib.Rows.argtypes=[matrix]
lib.Rows.restype=types["kd_return_Rows"]
m=matrix()
assert lib.Rows(m).items[1][2]==42 and m[1][2]==0`)
	python.Dir = dir
	if out, err := python.CombinedOutput(); err != nil {
		t.Fatalf("ctypes: %v\n%s", err, out)
	}
}
