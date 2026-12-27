package slides_test

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func tool(t *testing.T, name string) string {
	t.Helper()
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	home, err := os.UserHomeDir()
	if err == nil {
		path := filepath.Join(home, ".local", "bin", name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	t.Fatalf("missing %s", name)
	return ""
}

func run(t *testing.T, bin string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("%s %v: %v\n%s\n%s", bin, args, err, stderr.String(), output[:min(512, len(output))])
	}
	return output
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

// A short stereo fixture with opposite channel polarities, followed by EOF.
func track(t *testing.T, path string) {
	b := make([]byte, 44+4800*4)
	copy(b, "RIFF")
	copy(b[8:], "WAVEfmt ")
	copy(b[36:], "data")
	for i, n := range map[int]uint32{4: uint32(len(b) - 8), 16: 16, 24: 48000, 28: 192000, 40: uint32(len(b) - 44)} {
		binary.LittleEndian.PutUint32(b[i:], n)
	}
	for i, n := range map[int]uint16{20: 1, 22: 2, 32: 4, 34: 16} {
		binary.LittleEndian.PutUint16(b[i:], n)
	}
	for i := 44; i < len(b); i += 4 {
		binary.LittleEndian.PutUint16(b[i:], 900)
		binary.LittleEndian.PutUint16(b[i+2:], 65536-900)
	}
	write(t, path, b)
}

func compileStudio(t *testing.T, dir string, fibers bool) string {
	t.Helper()
	files, err := filepath.Glob("*.kd")
	if err != nil {
		t.Fatal(err)
	}
	src := []byte("pkg slides\n")
	for _, f := range files {
		b := read(t, f)
		if !bytes.HasPrefix(b, []byte("pkg slides\n")) {
			t.Fatal(f)
		}
		src = append(src, b[len("pkg slides"):]...)
	}
	return compileSource(t, dir, src, fibers)
}

func compileSource(t *testing.T, dir string, src []byte, fibers bool) string {
	t.Helper()
	mod, ds, err := frontend.Compile("slides.kd", src)
	if err != nil || len(ds) > 0 {
		t.Fatal(err, frontend.RenderDiagnostics(src, ds))
	}
	c, err := c23.Emit(mod, c23.Options{EmitMainWrapper: true, UseFibers: fibers})
	if err != nil {
		t.Fatal(err)
	}
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "studio")
	write(t, bin+".c", []byte(c.Source))
	run(t, ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+bin+".json", bin+".c", "-o", bin)
	file, err := elf.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, p := range file.Progs {
		if p.Type == elf.PT_INTERP || p.Type == elf.PT_DYNAMIC {
			t.Fatal("expected static ELF")
		}
	}
	facts := checkFacts(t, bin)
	t.Logf("ELF=%d bytes allocates:null=%d", len(read(t, bin)), len(facts))
	// Keep source functions visible to the facts pass, including small helpers
	// that disappear when inlined. Only run the original optimized ELF.
	audit := bin + "-audit"
	decl := regexp.MustCompile(`(?m)^([^\n(){};=]*[ *])(slides_[a-zA-Z]\w*\()`)
	named := decl.ReplaceAllString(c.Source, "${1}__attribute__((noinline)) ${2}")
	write(t, audit+".c", []byte(named))
	run(t, ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+audit+".json", audit+".c", "-o", audit)
	seen := checkFacts(t, audit)
	functions := regexp.MustCompile(`(?m)^func (\w+)\(`).FindAllSubmatch(src, -1)
	for _, m := range functions {
		name := string(m[1])
		if name != "main" {
			name = "slides_" + name
		}
		if !seen[name] {
			t.Errorf("missing facts for %s", m[1])
		}
	}
	t.Logf("audit allocates:null=%d including all %d Kuda functions", len(seen), len(functions))
	return bin
}

func checkFacts(t *testing.T, bin string) map[string]bool {
	t.Helper()
	var facts struct {
		Functions []struct {
			Name      string
			Allocates json.RawMessage
		}
	}
	if err := json.Unmarshal(read(t, bin+".json"), &facts); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range facts.Functions {
		if string(f.Allocates) != "null" {
			t.Fatalf("%s allocates=%s", f.Name, f.Allocates)
		}
		seen[f.Name] = true
	}
	if !seen["main"] {
		t.Fatal("incomplete allocation facts")
	}
	return seen
}

func deckProgram(t *testing.T) []byte {
	t.Helper()
	return append(read(t, "deck.kd"), `
func main() -> i32 uses /fs:ro {
    var buf: [6]u8
    let md = "# Song"
    for i in 0..buf.len { buf[i] = md[i] }
    if ParseDeck(buf[..].as_str()) != 0 { return 8 }
    buf[2] = 88
    if Lines[0].content != "Song" { return 9 }
    let status = LoadDeck(os.argv(1))?
    if status != 0 || DeckCount != 4 { return 1 }
    let badge = Lines[Slides[3].first+1]
    if badge.kind != 5 || badge.content != "kuda slides render deck.md --out hype.mp4" { return 2 }
    if CueIndex(Slides[3],badge.motion.cue) != 1 { return 7 }
    let first = Slides[2].first+1
    for i in 0..3 {
        if Lines[first+i].kind != 3 { return 3 }
    }
    if Lines[first].content != "Move the words." { return 4 }
    if Lines[first+1].content != "Mix the sound." { return 5 }
    if Lines[first+2].content != "Roll the video." { return 6 }
    return 0
}
`...)
}

func TestNativeDeck(t *testing.T) {
	src := deckProgram(t)
	m, ds, err := frontend.CompileForTarget("deck.kd", src, ir.TargetNative)
	if err != nil || len(ds) != 0 {
		t.Fatal(err, frontend.RenderDiagnostics(src, ds))
	}
	target, err := native.ParseTarget("host")
	if err != nil {
		t.Skip(err)
	}
	image, err := native.Emit(m, target)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "deck"+target.ExeSuffix())
	if err := os.WriteFile(bin, image.Image, 0700); err != nil {
		t.Fatal(err)
	}
	run(t, bin, "../examples/hype_video/deck.md")
}

func TestPureKudaHype(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("native FTLC ELF test")
	}
	const deck = "../examples/hype_video/deck.md"
	t.Run("ParseDeck", func(t *testing.T) {
		src := deckProgram(t)
		run(t, compileSource(t, t.TempDir(), src, false), deck)
	})
	for _, fibers := range []bool{true, false} {
		name := "pthread"
		if fibers {
			name = "fibers"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			bin := compileStudio(t, dir, fibers)
			if !bytes.Contains(run(t, bin, "validate", deck), []byte("frames=168")) {
				t.Fatal("invalid deck summary")
			}
			cue := filepath.Join(dir, "chime.wav")
			run(t, bin, "audio-cue", "chime", "--out", cue)
			if data := read(t, cue); len(data) != 44+2800*192 || !bytes.HasPrefix(data, []byte("RIFF")) || bytes.Count(data[44:], []byte{0}) == len(data)-44 {
				t.Fatal("bad chime")
			}
			avi := filepath.Join(dir, "hype.avi")
			if !fibers {
				bad := filepath.Join(dir, "bad.md")
				write(t, bad, []byte("---\nwidth: 9999\n---\n# bad"))
				for _, args := range [][]string{
					{"validate", bad}, {"validate", bad + "missing"}, {"audio-cue", "unknown", "-o", cue},
					{"render", deck, "--out", avi, "--height", "63"}, {"render", deck, "--out", avi, "--width", "1282"},
					{"render", deck, "--out", avi, "--fps", "0"}, {"render", deck, "--out", avi, "--fps", "1000"},
					{"render", deck, "--out", avi, "--unknown", "1"},
					{"render", deck, "--out", avi, "--font", bad},
					{"render", deck, "--out", avi, "--mono-font", bad + "missing"},
				} {
					cmd := exec.Command(bin, args...)
					if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() <= 0 {
						t.Fatalf("expected clean rejection of %v: %v", args, err)
					}
				}
				run(t, bin, "audio-cue", "click", "-o", cue)
				relative := filepath.Join(dir, "relative.md")
				write(t, relative, []byte("---\naudio: track.wav\nduration: 100ms\n---\n# Audio"))
				track(t, filepath.Join(dir, "track.wav"))
				relativeMix := filepath.Join(dir, "relative.wav")
				run(t, bin, "render", relative, "--width", "64", "--height", "64", "--out", avi, "--wav", relativeMix)
				if !bytes.Equal(read(t, relativeMix)[44:48], read(t, filepath.Join(dir, "track.wav"))[44:48]) {
					t.Fatal("deck-relative WAV was not mixed")
				}
				small := filepath.Join(dir, "small.wav")
				run(t, bin, "render", deck, "--audio", bad+".wav", "--width", "66", "--height", "70", "--fps", "7", "--out", avi, "--wav", small)
				verifyAVI(t, avi, read(t, small)[44:], 7, 40)

				yuv := filepath.Join(dir, "small.y4m")
				run(t, bin, "render", deck, "--width", "320", "--height", "180", "--out", avi, "--y4m", yuv)
				data := read(t, yuv)
				header := "YUV4MPEG2 W320 H180 F30:1 Ip A0:0 C420mpeg2\n"
				if !bytes.HasPrefix(data, []byte(header+"FRAME\n")) || len(data) != len(header)+168*(6+320*180*3/2) {
					t.Fatal("bad Y4M")
				}
				return
			}
			wav := filepath.Join(dir, "mix.wav")
			input := filepath.Join(dir, "track.wav")
			track(t, input)
			start := time.Now()
			summary := run(t, bin, "render", deck, "--audio", input, "--fps", "30", "--width", "1280", "--height", "720", "--out", avi, "--wav", wav)
			elapsed := time.Since(start)
			t.Logf("%s%s %.3f fps", summary, elapsed, 168/elapsed.Seconds())
			mix := read(t, wav)
			if len(mix) != 44+268800*4 || !bytes.Equal(mix[44:48], read(t, input)[44:48]) {
				t.Fatal("missing stereo mix")
			}
			verifyAVI(t, avi, mix[44:], 30, 168)
			probe(t, avi, 1280, 720, 30, 168)
			samples(t, avi, 1280, 720, 30)
			bitmap := filepath.Join(dir, "bitmap.avi")
			start = time.Now()
			summary = run(t, bin, "render", deck, "--audio", input, "--font", "none", "--fps", "15", "--width", "640", "--height", "360", "--out", bitmap)
			elapsed = time.Since(start)
			t.Logf("%s%s %.3f fps", summary, elapsed, 84/elapsed.Seconds())
			probe(t, bitmap, 640, 360, 15, 84)
			samples(t, bitmap, 640, 360, 15)
		})
	}
}

// Check every chunk against its index and the exported mix, including
// non-integral samples per video frame and JPEG word padding.
func verifyAVI(t *testing.T, path string, pcm []byte, fps, frames int) {
	t.Helper()
	b := read(t, path)
	word := func(p int) int { return int(binary.LittleEndian.Uint32(b[p:])) }
	idx := 322 + word(318)
	if string(b[:4]) != "RIFF" || word(4) != len(b)-8 || word(48) != frames || word(140) != frames || word(264) != frames*48000/fps || idx+8+32*frames != len(b) || string(b[idx:idx+4]) != "idx1" || word(idx+4) != 32*frames {
		t.Fatal("bad AVI lengths")
	}
	pos := 326
	for i := 0; i < frames; i++ {
		for j, tag := range []string{"00dc", "01wb"} {
			entry := idx + 8 + 32*i + 16*j
			n := word(pos + 4)
			if string(b[pos:pos+4]) != tag || string(b[entry:entry+4]) != tag || word(entry+8) != pos-322 || word(entry+12) != n || pos+8+n > idx {
				t.Fatalf("index mismatch %d %s", i, tag)
			}
			data := b[pos+8 : pos+8+n]
			if j == 0 {
				if !bytes.HasPrefix(data, []byte{255, 216, 255, 224}) || !bytes.HasSuffix(data, []byte{255, 217}) || n%2 == 1 && b[pos+8+n] != 0 {
					t.Fatalf("JPEG framing %d", i)
				}
			} else if !bytes.Equal(data, pcm[i*48000/fps*4:(i+1)*48000/fps*4]) {
				t.Fatalf("PCM mismatch %d", i)
			}
			pos += 8 + n + n%2
		}
	}
	if pos != idx || len(pcm) != frames*48000/fps*4 {
		t.Fatal("stream length mismatch")
	}
}

func probe(t *testing.T, path string, width, height, fps, frames int) {
	out := run(t, tool(t, "ffprobe"), "-v", "error", "-show_entries", "stream=codec_name,width,height,avg_frame_rate,nb_frames,duration,sample_rate,channels", "-of", "json", path)
	t.Log(string(out))
	var data struct {
		Streams []struct {
			Codec                   string `json:"codec_name"`
			Width, Height, Channels int
			Rate                    string `json:"avg_frame_rate"`
			Frames                  string `json:"nb_frames"`
			Duration                string
			SampleRate              string `json:"sample_rate"`
		}
	}
	if err := json.Unmarshal(out, &data); err != nil || len(data.Streams) != 2 {
		t.Fatal("invalid streams", err)
	}
	v, a := data.Streams[0], data.Streams[1]
	if v.Codec != "mjpeg" || v.Width != width || v.Height != height || v.Rate != fmt.Sprintf("%d/1", fps) || v.Frames != fmt.Sprint(frames) || v.Duration != "5.600000" || a.Codec != "pcm_s16le" || a.SampleRate != "48000" || a.Channels != 2 || a.Frames != "268800" {
		t.Fatal("unexpected streams")
	}
}

func samples(t *testing.T, path string, width, height, fps int) {
	pixels := width * height
	size := 3 * pixels
	numbers := []int{fps, 12 * fps / 5, 19 * fps / 5, 26 * fps / 5}
	filter := fmt.Sprintf(`select=eq(n\,%d)+eq(n\,%d)+eq(n\,%d)+eq(n\,%d)`, numbers[0], numbers[1], numbers[2], numbers[3])
	b := run(t, tool(t, "ffmpeg"), "-v", "error", "-xerror", "-i", path, "-vf", filter, "-fps_mode", "passthrough", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
	if len(b) != len(numbers)*size {
		t.Fatalf("decoded %d bytes", len(b))
	}
	for i, num := range numbers {
		frame := b[i*size : (i+1)*size]
		var sum, squares float64
		for p := 0; p < size; p += 3 {
			y := 0.299*float64(frame[p]) + 0.587*float64(frame[p+1]) + 0.114*float64(frame[p+2])
			sum += y
			squares += y * y
		}
		mean := sum / float64(pixels)
		variance := squares/float64(pixels) - mean*mean
		t.Logf("frame %d mean=%.3f variance=%.3f", num, mean, variance)
		if variance < 100 || mean < 5 || mean > 250 {
			t.Fatal("flat image")
		}
		for j := 0; j < i; j++ {
			var diff int64
			for k, v := range frame {
				d := int64(v) - int64(b[j*size+k])
				if d < 0 {
					d = -d
				}
				diff += d
			}
			t.Logf("frames %d/%d absolute RGB difference=%d mean=%.3f", numbers[j], num, diff, float64(diff)/float64(size))
			if diff < int64(5*size) {
				t.Fatal("frames too similar")
			}
		}
	}
}
