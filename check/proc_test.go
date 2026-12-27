package check

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

func TestProcRunIncrementalCheckerCapability(t *testing.T) {
	base := `pkg procchk
func Run()%s {
    let args: [1]str = ["ok"];
    var out: [32]u8;
    var n: usize = 0;
    let _rc = proc.run("/bin/echo", args[0..1], b"", out[0..32], &mut n, 500)?;
}
`
	cases := []struct {
		name    string
		uses    string
		wantErr bool
	}{
		{"missing", "", true},
		{"ro_denied", " uses /proc:ro", true},
		{"rw_denied", " uses /proc:rw", true},
		{"exec_ok", " uses /proc:exec", false},
		{"ctl_ok", " uses /proc:ctl", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(base, "%s", tc.uses, 1)
			file, parseDiags, err := frontend.Parse(tc.name+".kd", []byte(src))
			if err != nil || len(parseDiags) > 0 {
				t.Fatalf("parse failed: err=%v diags=%+v", err, parseDiags)
			}
			_, diags := frontend.Check(file)
			hasCapErr := false
			for _, d := range diags {
				if d.Code == "KD4201" {
					hasCapErr = true
				}
			}
			if hasCapErr != tc.wantErr {
				t.Fatalf("got KD4201=%v (diags=%+v), wantErr=%v", hasCapErr, diags, tc.wantErr)
			}
		})
	}
}
