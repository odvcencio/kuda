package check

import (
	"bytes"
	"fmt"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

type SyntheticProject struct {
	Files      map[string][]byte
	FileOrder  []string
	TotalLines int
	TotalBytes int
	NumModules int
}

// GenerateSyntheticWorkspace creates a deterministic, clean-typechecking multi-module
// Kuda (.kd) project (default 250 files / ~50,000 lines across 25 layered packages)
// exercising @wire structs, unboxed enums + match, Plan 9 `uses /path:mode` capability
// lattices, private fn capability/return inference, physical units, and test/verify blocks.
func GenerateSyntheticWorkspace(numFiles int) *SyntheticProject {
	if numFiles <= 0 {
		numFiles = 250
	}
	const filesPerPkg = 10
	numPkgs := (numFiles + filesPerPkg - 1) / filesPerPkg
	caps := []string{"/fs", "/net", "/gpu", "/clock", "/dom"}

	proj := &SyntheticProject{
		Files:      make(map[string][]byte, numFiles),
		FileOrder:  make([]string, 0, numFiles),
		NumModules: numPkgs,
	}

	for fIdx := 0; fIdx < numFiles; fIdx++ {
		pkgIdx := fIdx / filesPerPkg
		subIdx := fIdx % filesPerPkg
		pkgName := fmt.Sprintf("pkg_%02d", pkgIdx)
		filePath := fmt.Sprintf("%s/unit_%02d.kd", pkgName, subIdx)
		capPrimary := caps[pkgIdx%len(caps)]
		capSecondary := caps[(pkgIdx+1)%len(caps)]

		var b bytes.Buffer
		fmt.Fprintf(&b, "// Kuda Plan 9 systems package %s unit %02d (UTF-8 witness: λ — café)\n", pkgName, subIdx)
		fmt.Fprintf(&b, "// Capability domain: primary=%s secondary=%s\n", capPrimary, capSecondary)
		fmt.Fprintf(&b, "pkg %s\n", pkgName)

		var dep1, dep2 int
		hasDep1, hasDep2 := false, false
		if pkgIdx >= 1 {
			dep1, hasDep1 = pkgIdx-1, true
			fmt.Fprintf(&b, "import pkg_%02d\n", dep1)
		}
		if pkgIdx >= 5 && pkgIdx-5 != dep1 {
			dep2, hasDep2 = pkgIdx-5, true
			fmt.Fprintf(&b, "import pkg_%02d\n", dep2)
		}
		b.WriteByte('\n')

		structName := fmt.Sprintf("Frame_%03d", fIdx)
		enumName := fmt.Sprintf("State_%03d", fIdx)

		fmt.Fprintf(&b, "@wire(size = 12, align = 4)\n")
		fmt.Fprintf(&b, "struct %s {\n", structName)
		fmt.Fprintf(&b, "    seq: i32le,\n")
		fmt.Fprintf(&b, "    weight: i32le,\n")
		fmt.Fprintf(&b, "    flags: u32le,\n")
		fmt.Fprintf(&b, "}\n\n")

		fmt.Fprintf(&b, "enum %s : u8 {\n", enumName)
		fmt.Fprintf(&b, "    Idle(0),\n")
		fmt.Fprintf(&b, "    Busy(i32),\n")
		fmt.Fprintf(&b, "    Done(i32),\n")
		fmt.Fprintf(&b, "}\n\n")

		for fnIdx := 0; fnIdx < 10; fnIdx++ {
			fnName := fmt.Sprintf("Compute_%02d_fn%d", subIdx, fnIdx)
			if fnIdx == 9 {
				fnName = fmt.Sprintf("compute_%02d_fn%d", subIdx, fnIdx)
			}
			req := map[string]bool{capPrimary + ":rw": true}
			if fnIdx%2 == 1 {
				req[capSecondary+":ro"] = true
			}
			callDep1 := hasDep1 && (fnIdx == 2 || fnIdx == 5)
			callDep2 := hasDep2 && fnIdx == 6
			if callDep1 {
				req[caps[dep1%len(caps)]+":rw"] = true
			}
			if callDep2 {
				req[caps[dep2%len(caps)]+":rw"] = true
			}
			uList := sortedBoolKeys(req)

			// fnIdx == 9 is a module-private helper omitting explicit `-> i32` and `uses`
			// so both return-type inference and Plan 9 capability inference are exercised!
			if fnIdx == 9 {
				fmt.Fprintf(&b, "func %s(seed: i32, delta: i32) {\n", fnName)
			} else {
				fmt.Fprintf(&b, "func %s(seed: i32, delta: i32) -> i32 uses %s {\n", fnName, strings.Join(uList, ", "))
			}
			fmt.Fprintf(&b, "    let budget: Duration = 10ms\n")
			fmt.Fprintf(&b, "    let frame: %s = %s.{ seq: seed, weight: delta + %d, flags: 1 }\n", structName, structName, fnIdx+1)
			fmt.Fprintf(&b, "    var acc: i32 = frame.seq + frame.weight\n")

			if fnIdx > 0 && (fnIdx%3 == 0) && !callDep2 {
				fmt.Fprintf(&b, "    let step: i32 = Compute_%02d_fn0(acc, %d)\n", subIdx, fnIdx)
				fmt.Fprintf(&b, "    acc = acc + step\n")
			} else if callDep1 && dep1*filesPerPkg+subIdx < fIdx {
				fmt.Fprintf(&b, "    let up1: i32 = pkg_%02d.Compute_%02d_fn0(acc, delta)\n", dep1, subIdx)
				fmt.Fprintf(&b, "    acc = acc + up1\n")
			} else if callDep2 && dep2*filesPerPkg+subIdx < fIdx {
				fmt.Fprintf(&b, "    let up2: i32 = pkg_%02d.Compute_%02d_fn0(acc, seed)\n", dep2, subIdx)
				fmt.Fprintf(&b, "    acc = acc + up2\n")
			} else {
				fmt.Fprintf(&b, "    let st: %s = %s.Busy(acc)\n", enumName, enumName)
				fmt.Fprintf(&b, "    let adj: i32 = match st {\n")
				fmt.Fprintf(&b, "        %s.Busy(v) => v + %d,\n", enumName, fnIdx+3)
				fmt.Fprintf(&b, "        _ => acc - 1,\n")
				fmt.Fprintf(&b, "    }\n")
				fmt.Fprintf(&b, "    acc = adj\n")
			}

			fmt.Fprintf(&b, "    if budget == 10ms && acc > 0 {\n")
			fmt.Fprintf(&b, "        return acc + %d\n", fIdx%17+1)
			fmt.Fprintf(&b, "    } else {\n")
			fmt.Fprintf(&b, "        return seed - delta\n")
			fmt.Fprintf(&b, "    }\n")
			fmt.Fprintf(&b, "}\n\n")
		}

		for tIdx := 0; tIdx < 4; tIdx++ {
			kw := "test"
			if tIdx == 3 {
				kw = "verify"
			}
			targetFn := tIdx * 2
			nextFn := targetFn + 1
			if tIdx == 3 {
				nextFn = 9
			}
			targetPrefix := "Compute"
			nextPrefix := "Compute"
			if nextFn == 9 {
				nextPrefix = "compute"
			}
			req := map[string]bool{capPrimary + ":rw": true, capSecondary + ":ro": true}
			if hasDep1 {
				req[caps[dep1%len(caps)]+":rw"] = true
			}
			if hasDep2 {
				req[caps[dep2%len(caps)]+":rw"] = true
			}
			uList := sortedBoolKeys(req)
			fmt.Fprintf(&b, "%s \"%s_u%02d_suite_%d\" uses %s {\n", kw, pkgName, subIdx, tIdx, strings.Join(uList, ", "))
			fmt.Fprintf(&b, "    let res: i32 = %s_%02d_fn%d(%d, %d)\n", targetPrefix, subIdx, targetFn, tIdx+10, tIdx+3)
			fmt.Fprintf(&b, "    let chk: i32 = %s_%02d_fn%d(res, 1)\n", nextPrefix, subIdx, nextFn)
			fmt.Fprintf(&b, "    let ok: bool = chk != -999999\n")
			fmt.Fprintf(&b, "}\n\n")
		}

		raw := append([]byte(nil), b.Bytes()...)
		proj.Files[filePath] = raw
		proj.FileOrder = append(proj.FileOrder, filePath)
		proj.TotalBytes += len(raw)
		proj.TotalLines += bytes.Count(raw, []byte{'\n'})
	}
	return proj
}

func PopulateOverlay(lang *gts.Language, proj *SyntheticProject) (*overlay.Layer, error) {
	if lang == nil {
		var err error
		lang, err = grammar.Language()
		if err != nil {
			return nil, err
		}
	}
	root := overlay.New()
	for _, p := range proj.FileOrder {
		if err := root.Put(p, overlay.Document{Language: lang, Source: frontend.InsertSemicolons(proj.Files[p])}); err != nil {
			root.Close()
			return nil, err
		}
	}
	return root, nil
}

func sortedBoolKeys(m map[string]bool) []string {
	s := make(map[string]struct{}, len(m))
	for k, v := range m {
		if v {
			s[k] = struct{}{}
		}
	}
	return sortedKeys(s)
}
