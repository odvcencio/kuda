package entity

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

// Exercise complete source files as well as the small merge fixtures. The
// import set may be reordered, but every declaration must survive unchanged.
func TestSourceRoundTrip(t *testing.T) {
	for _, dir := range []string{"bench", "examples", "kudac", "selfhost", "slides", "stdlib", "x"} {
		err := filepath.WalkDir("../../"+dir, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(path, ".kd") {
				return err
			}
			t.Run(filepath.Base(path), func(t *testing.T) {
				src, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				m, err := Extract(path, src)
				if err != nil {
					t.Fatal(err)
				}
				out, err := Render(m)
				if err != nil {
					t.Fatal(err)
				}
				formatted(t, out)
				expected, err := frontend.Format(src)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(expected, out) {
					again, err := Extract(path, out)
					if err != nil {
						t.Fatal(err)
					}
					diff, err := Diff(m.Decls, again.Decls)
					if err != nil || len(diff) != 0 {
						t.Fatalf("round trip changed declarations: %+v (%v)", diff, err)
					}
				}
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
