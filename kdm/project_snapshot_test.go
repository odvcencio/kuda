package kdm_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
)

func TestSnapshotComposition(t *testing.T) {
	dir := t.TempDir()
	writeComposeFile(t, dir, "voices.kd", `pkg voices
struct Strip { level:i64, label:str }
enum Event { Empty, Note { number:u32, velocity:i64 } }
func Strips(x:i64) -> [2]Strip {
    let rows:[2]Strip = [Strip.{level:x,label:"<lead>"},Strip.{level:x+1,label:"pad"}]
    return rows
}
func Sum(rows:[]Strip) -> i64 {
    var total:i64
    for row in rows { total += row.level }
    return total
}
func Tail(rows:[]Strip) -> []Strip { return rows[1..] }
func Pair(rows:[2]Strip) -> i64 { return rows[0].level*10+rows[1].level }
func Pick(x:i64) -> Event {
    if x==0 {return .Empty}
    return .Note(60,x)
}
func Volume(e:Event) -> i64 { return match e { .Empty=>0, .Note{velocity,number}=>velocity+(number as i64), } }
`)
	page := writeComposeFile(t, dir, "preview.kdm", `package app
import "./voices.kd"

component Preview(input:any) {
    <section>
        @for (row in voices.Strips(8)) key={row.level} {
            <p>{row.label}</p><b>{row.level}</b>
        }
        <i>{voices.Sum(voices.Tail(voices.Strips(5)))}</i>
        <i>{voices.Pair(voices.Strips(4))}</i>
        <i>{voices.Sum(input)}</i>
        <i>{voices.Volume(voices.Pick(11))}</i>
        @match (voices.Pick(12)) {
            Note(number,velocity)=>{<span>{number}</span><span>{velocity}</span>},
            Empty=>{<b>empty</b>}
        }
    </section>
}
`)
	prog, ds, err := kdm.CompileFile(page)
	if err != nil {
		t.Fatalf("%v: %s", err, kdm.RenderDiagnostics(ds))
	}
	item := func(x int64) kdm.Value {
		return kdm.StructVal(map[string]kdm.Value{"level": kdm.IntVal(x), "label": kdm.StrVal("x")})
	}
	props := kdm.Props{"input": kdm.ListVal(item(11), item(14))}
	for range 2 {
		var buf bytes.Buffer
		if err := kdm.RenderSSR(&buf, prog, "Preview", props, nil); err != nil {
			t.Fatal(err)
		}
		html := buf.String()
		for _, want := range []string{`<p data-kd-key="8">&lt;lead&gt;</p>`, "<b>8</b>", `<p data-kd-key="9">pad</p>`, "<b>9</b>", "<i>6</i>", "<i>45</i>", "<i>25</i>", "<i>71</i>", "<span>60</span>", "<span>12</span>"} {
			if !strings.Contains(html, want) {
				t.Errorf("missing %q in %s", want, html)
			}
		}
	}
}
