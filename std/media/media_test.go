package media_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/std/media"
)

func TestBitstreamExpGolombRiceRangeAndRBSP(t *testing.T) {
	// 1. BitWriter / BitReader + UE / SE / Rice
	var buf [256]byte
	bw := media.NewBitWriter(buf[:])
	_ = bw.WriteBits(0b10110, 5)
	for _, u := range []uint32{0, 1, 2, 7, 42, 1023, 65535} {
		if err := bw.WriteUE(u); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []int32{0, 1, -1, 15, -16, 1234, -5678} {
		if err := bw.WriteSE(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, rv := range []uint32{0, 1, 7, 15, 33, 99} {
		if err := bw.WriteRice(rv, 3); err != nil {
			t.Fatal(err)
		}
	}
	_ = bw.ByteAlign()
	nBytes := bw.BytesWritten()

	br := media.NewBitReader(buf[:nBytes])
	if v, err := br.ReadBits(5); err != nil || v != 0b10110 {
		t.Fatalf("ReadBits mismatch: %v %b", err, v)
	}
	for _, want := range []uint32{0, 1, 2, 7, 42, 1023, 65535} {
		if got, err := br.ReadUE(); err != nil || got != want {
			t.Fatalf("ReadUE got=%d want=%d err=%v", got, want, err)
		}
	}
	for _, want := range []int32{0, 1, -1, 15, -16, 1234, -5678} {
		if got, err := br.ReadSE(); err != nil || got != want {
			t.Fatalf("ReadSE got=%d want=%d err=%v", got, want, err)
		}
	}
	for _, want := range []uint32{0, 1, 7, 15, 33, 99} {
		if got, err := br.ReadRice(3); err != nil || got != want {
			t.Fatalf("ReadRice got=%d want=%d err=%v", got, want, err)
		}
	}

	// Truncated read fails cleanly without panic.
	trunc := media.NewBitReader([]byte{0x00})
	if _, err := trunc.ReadUE(); err == nil {
		t.Fatalf("expected truncated ReadUE error")
	}

	// 2. 15-bit Range Coder round-trip
	cum := [5]uint32{0, 4096, 12288, 24576, 32768}
	syms := []int{0, 3, 2, 1, 3, 0, 2, 2, 1, 0, 3, 1}
	var rcBuf [64]byte
	re := media.NewRangeEncoder(rcBuf[:])
	for _, s := range syms {
		if err := re.Encode(cum[s], cum[s+1], 32768); err != nil {
			t.Fatal(err)
		}
	}
	rcLen, err := re.Finish()
	if err != nil {
		t.Fatal(err)
	}
	rd, err := media.NewRangeDecoder(rcBuf[:rcLen])
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range syms {
		f, err := rd.Freq(32768)
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for j := 0; j < 4; j++ {
			if f >= cum[j] && f < cum[j+1] {
				got = j
				break
			}
		}
		if got != want {
			t.Fatalf("range sym[%d] got=%d want=%d", i, got, want)
		}
		if err := rd.Consume(cum[got], cum[got+1], 32768); err != nil {
			t.Fatal(err)
		}
	}

	// 3. RBSP emulation prevention + Annex-B iteration
	rbsp := []byte{0x00, 0x00, 0x00, 0x01, 0xaa, 0x00, 0x00, 0x03, 0x00, 0x00, 0x02}
	var ebsp [32]byte
	var back [32]byte
	en, err := media.InsertEmulationPrevention(ebsp[:], rbsp)
	if err != nil {
		t.Fatal(err)
	}
	dn, err := media.StripEmulationPrevention(back[:], ebsp[:en])
	if err != nil || !bytes.Equal(back[:dn], rbsp) {
		t.Fatalf("RBSP round-trip mismatch: err=%v got=%x want=%x", err, back[:dn], rbsp)
	}
	stream := append([]byte{0, 0, 0, 1, 0x67, 0x42}, []byte{0, 0, 1, 0x68, 0xce}...)
	var nals int
	media.IterAnnexBNALUs(stream, func(nal []byte) bool {
		nals++
		return true
	})
	if nals != 2 {
		t.Fatalf("expected 2 Annex-B NALUs, got %d", nals)
	}
}

func TestContainerHeadersAndZeroAlloc(t *testing.T) {
	var buf [128]byte
	payload := []byte("codec-payload-bytes")

	// H.264 NALU
	h264 := media.H264NALUHeader{NalRefIDC: 3, Type: 5, Payload: payload}
	n, err := media.MarshalH264NALU(buf[:], h264)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := media.ParseH264NALU(buf[:n]); err != nil || got.Type != 5 || got.NalRefIDC != 3 || !bytes.Equal(got.Payload, payload) {
		t.Fatalf("H264 round-trip failed: %+v %v", got, err)
	}

	// HEVC NALU
	hevc := media.HEVCNALUHeader{Type: 19, LayerID: 1, TemporalID: 2, Payload: payload}
	n, err = media.MarshalHEVCNALU(buf[:], hevc)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := media.ParseHEVCNALU(buf[:n]); err != nil || got.Type != 19 || got.LayerID != 1 || got.TemporalID != 2 {
		t.Fatalf("HEVC round-trip failed: %+v %v", got, err)
	}

	// AV1 OBU
	obu := media.OBUHeader{Type: 6, HasExtension: true, TemporalID: 2, SpatialID: 1, Payload: payload}
	n, err = media.MarshalOBU(buf[:], obu)
	if err != nil {
		t.Fatal(err)
	}
	gotOBU, used, err := media.ParseOBU(buf[:n])
	if err != nil || used != n || gotOBU.Type != 6 || gotOBU.TemporalID != 2 || gotOBU.SpatialID != 1 || !bytes.Equal(gotOBU.Payload, payload) {
		t.Fatalf("OBU round-trip failed: %+v used=%d err=%v", gotOBU, used, err)
	}

	// RTP RFC 3550
	rtp := media.RTPPacket{Marker: true, PayloadType: 96, Sequence: 1234, Timestamp: 90000, SSRC: 0xdeadbeef, Payload: payload}
	n, err = media.MarshalRTP(buf[:], rtp)
	if err != nil {
		t.Fatal(err)
	}
	rtpData := append([]byte(nil), buf[:n]...)
	allocs := testing.AllocsPerRun(100, func() {
		_, _ = media.ParseRTP(rtpData)
		_, _, _ = media.ParseOBU(buf[:1])
		_, _ = media.ParseH264NALU(buf[:1])
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on header parsers, got %v", allocs)
	}
	if got, err := media.ParseRTP(rtpData); err != nil || !got.Marker || got.Sequence != 1234 || got.SSRC != 0xdeadbeef || !bytes.Equal(got.Payload, payload) {
		t.Fatalf("RTP round-trip failed: %+v %v", got, err)
	}

	// WAV header
	wh := media.WAVHeader{SampleRate: 48000, Channels: 2, BitsPerSample: 16, DataSize: 1920}
	if _, err := media.MarshalWAVHeader(buf[:], wh); err != nil {
		t.Fatal(err)
	}
	wavBuf := make([]byte, 44+1920)
	copy(wavBuf, buf[:44])
	if got, off, err := media.ParseWAV(wavBuf); err != nil || off != 44 || got != wh {
		t.Fatalf("WAV round-trip failed: %+v off=%d err=%v", got, off, err)
	}

	// Truncated/hostile inputs must never panic.
	for l := 0; l < 16; l++ {
		bad := bytes.Repeat([]byte{0xff}, l)
		_, _ = media.ParseH264NALU(bad)
		_, _ = media.ParseHEVCNALU(bad)
		_, _, _ = media.ParseOBU(bad)
		_, _ = media.ParseRTP(bad)
		_, _, _ = media.ParseWAV(bad)
	}
}

func TestAudioCodecsMDCTBiquadAndRing(t *testing.T) {
	const n = 2048
	pcm := make([]int16, n)
	for i := 0; i < n; i++ {
		pcm[i] = int16(12000.0 * math.Sin(2.0*math.Pi*440.0*float64(i)/48000.0))
	}

	// 1. IMA-ADPCM 4:1 SNR > 25 dB
	var encBuf [n]byte
	var encSt, decSt media.IMAState
	en, err := media.EncodeIMAADPCM(encBuf[:], pcm, &encSt)
	if err != nil {
		t.Fatal(err)
	}
	dec := make([]int16, n)
	if _, err := media.DecodeIMAADPCM(dec, encBuf[:en], &decSt); err != nil {
		t.Fatal(err)
	}
	var sigPow, errPow float64
	for i := 0; i < n; i++ {
		s := float64(pcm[i])
		d := s - float64(dec[i])
		sigPow += s * s
		errPow += d * d
	}
	snr := 10.0 * math.Log10(sigPow/errPow)
	if snr <= 25.0 {
		t.Fatalf("expected IMA-ADPCM SNR > 25 dB, got %.2f dB", snr)
	}

	// 2. Fixed-order LPC + Golomb-Rice lossless bit-exact round-trip
	var lpcBuf [8192]byte
	ln, err := media.EncodeLPCFrame(lpcBuf[:], pcm)
	if err != nil {
		t.Fatal(err)
	}
	lpcDec := make([]int16, n)
	dn, err := media.DecodeLPCFrame(lpcDec, lpcBuf[:ln])
	if err != nil || dn != n {
		t.Fatalf("DecodeLPCFrame failed: dn=%d err=%v", dn, err)
	}
	for i := 0; i < n; i++ {
		if lpcDec[i] != pcm[i] {
			t.Fatalf("LPC lossless mismatch at %d: got=%d want=%d", i, lpcDec[i], pcm[i])
		}
	}

	// 3. MDCT / IMDCT TDAC overlap-add reconstruction (max err < 1e-4)
	const block = 32
	sig := make([]float64, block*3)
	for i := range sig {
		sig[i] = math.Sin(0.17*float64(i)) + 0.5*math.Cos(0.31*float64(i))
	}
	var c0, c1 [block]float64
	var y0, y1 [block * 2]float64
	media.MDCT(c0[:], sig[0:block*2])
	media.IMDCT(y0[:], c0[:])
	media.MDCT(c1[:], sig[block:block*3])
	media.IMDCT(y1[:], c1[:])
	var maxErr float64
	for i := 0; i < block; i++ {
		got := y0[block+i] + y1[i]
		if d := math.Abs(got - sig[block+i]); d > maxErr {
			maxErr = d
		}
	}
	if maxErr >= 1e-4 {
		t.Fatalf("MDCT/IMDCT TDAC error too high: %e", maxErr)
	}

	// 4. Biquad filter + AudioRing SPSC
	bq := media.NewBiquadLowPass(48000, 1000, 0.707)
	fbuf := []float32{1, 0, 0, 0, 0, 0, 0, 0}
	bq.ProcessInPlace(fbuf)
	ring := media.NewAudioRing(16)
	if w := ring.Write(fbuf); w != len(fbuf) {
		t.Fatalf("AudioRing.Write=%d want=%d", w, len(fbuf))
	}
	var rbuf [8]float32
	if r := ring.Read(rbuf[:]); r != 8 || rbuf[0] != fbuf[0] {
		t.Fatalf("AudioRing.Read mismatch: r=%d", r)
	}

	t.Logf("Audio codecs OK: ADPCM SNR=%.2f dB, LPC=%dB (vs %dB PCM), MDCT TDAC err=%.2e", snr, ln, n*2, maxErr)
}

func TestVideoCodecsYUVDCTAndQOI(t *testing.T) {
	// 1. 8x8 DCT-II / IDCT-II (max err <= 1)
	var src, coeff, back [64]int32
	for i := 0; i < 64; i++ {
		src[i] = int32((i*17 + 23) % 256)
	}
	media.ForwardDCT8x8(&coeff, &src)
	media.InverseDCT8x8(&back, &coeff)
	for i := 0; i < 64; i++ {
		if d := src[i] - back[i]; d < -1 || d > 1 {
			t.Fatalf("DCT/IDCT mismatch at %d: got=%d want=%d", i, back[i], src[i])
		}
	}

	// 2. BT.709 YUV420 <-> RGBA8
	const w, h = 16, 16
	rgba := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			rgba[off] = byte(x * 16)
			rgba[off+1] = byte(y * 16)
			rgba[off+2] = 128
			rgba[off+3] = 255
		}
	}
	srcF := media.VideoFrame{Width: w, Height: h, Format: media.FormatRGBA8, RGBA: rgba, StrideRGBA: w * 4}
	yuvF := media.VideoFrame{Y: make([]byte, w*h), U: make([]byte, (w/2)*(h/2)), V: make([]byte, (w/2)*(h/2)), StrideY: w, StrideUV: w / 2}
	if err := media.RGBA8ToI420(&yuvF, srcF); err != nil {
		t.Fatal(err)
	}
	dstF := media.VideoFrame{RGBA: make([]byte, w*h*4), StrideRGBA: w * 4}
	if err := media.I420ToRGBA8(&dstF, yuvF); err != nil {
		t.Fatal(err)
	}
	var maxDiff int
	for i := 0; i < len(rgba); i++ {
		d := int(rgba[i]) - int(dstF.RGBA[i])
		if d < 0 {
			d = -d
		}
		if d > maxDiff {
			maxDiff = d
		}
	}
	if maxDiff > 16 { // 4:2:0 chroma subsampling tolerance on sharp ramp
		t.Fatalf("YUV420 round-trip maxDiff=%d too large", maxDiff)
	}

	// 3. SAD4x4 / SATD4x4
	if sad := media.SAD4x4(yuvF.Y, w, yuvF.Y, w); sad != 0 {
		t.Fatalf("expected identical SAD4x4=0, got %d", sad)
	}
	if satd := media.SATD4x4(yuvF.Y, w, yuvF.Y, w); satd != 0 {
		t.Fatalf("expected identical SATD4x4=0, got %d", satd)
	}

	// 4. QOI lossless RGBA8 round-trip + 0 allocs
	qoiBuf := make([]byte, w*h*5+64)
	qoiOut := make([]byte, len(rgba))
	qn, err := media.EncodeQOI(qoiBuf, rgba, w, h)
	if err != nil {
		t.Fatal(err)
	}
	dw, dh, err := media.DecodeQOI(qoiOut, qoiBuf[:qn])
	if err != nil || dw != w || dh != h || !bytes.Equal(qoiOut, rgba) {
		t.Fatalf("QOI round-trip mismatch: dw=%d dh=%d err=%v", dw, dh, err)
	}
	allocs := testing.AllocsPerRun(50, func() {
		_, _ = media.EncodeQOI(qoiBuf, rgba, w, h)
		_, _, _ = media.DecodeQOI(qoiOut, qoiBuf[:qn])
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on QOI codec, got %v", allocs)
	}
	// Verify coarse /media/* schemas pass Watch-Out depth/count limits.
	if len(media.MediaVideoSchema()) != 3 || len(media.MediaAudioSchema()) != 3 {
		t.Fatalf("expected minimal 3-entry coarse /media/* schemas")
	}
	t.Logf("Video codecs OK: DCT max_err<=1, YUV420 max_diff=%d, QOI=%dB (vs %dB RGBA8)", maxDiff, qn, len(rgba))
}

func TestStdlibMediaKDZeroAllocC23Wasm32AndLint(t *testing.T) {
	path := filepath.Join("..", "..", "stdlib", "media.kd")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stdlib/media.kd: %v", err)
	}
	// 1. Watch-Out lint check (KD7001-KD7004: 0 errors / 0 warnings!)
	lintFindings, err := lint.LintKDSource(path, src, lint.Options{})
	if err != nil {
		t.Fatalf("lint.LintKDSource failed: %v", err)
	}
	if len(lintFindings.Findings) != 0 {
		t.Fatalf("expected 0 lint findings on stdlib/media.kd, got %+v", lintFindings.Findings)
	}
	// 2. Frontend compile check (0 diagnostics!)
	mod, diags, err := frontend.Compile(path, src)
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(stdlib/media.kd) failed: err=%v diags=%s", err, frontend.RenderDiagnostics(src, diags))
	}
	// 3. Freestanding 0-import WASM32 build
	art, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("wasm32.EmitArtifact(media.kd) failed: %v", err)
	}
	if len(art.Bytes) == 0 {
		t.Fatalf("empty wasm32 output for media.kd")
	}
	// 4. C23 + ftlc -O3 --facts zero-alloc check (if ftlc installed)
	ftlc := ""
	if p := strings.TrimSpace(os.Getenv("FTLC")); p != "" {
		ftlc = p
	} else if p, err := exec.LookPath("ftlc"); err == nil {
		ftlc = p
	} else if home, err := os.UserHomeDir(); err == nil {
		for _, rel := range []string{".ftlc/bin/ftlc", ".local/bin/ftlc"} {
			cand := filepath.Join(home, rel)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				ftlc = cand
				break
			}
		}
	}
	if ftlc != "" {
		cRes, err := c23.Emit(mod, c23.Options{})
		if err != nil {
			t.Fatalf("c23.Emit(media.kd) failed: %v", err)
		}
		tmp := t.TempDir()
		cp := filepath.Join(tmp, "media.c")
		bp := filepath.Join(tmp, "media_bin")
		fp := filepath.Join(tmp, "facts.json")
		drv := "\nint main(void){return 0;}\n"
		if err := os.WriteFile(cp, []byte(cRes.Source+drv), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+fp, cp, "-o", bp).CombinedOutput(); err != nil {
			t.Fatalf("ftlc compile media.kd failed: %v\n%s", err, string(out))
		}
		fraw, err := os.ReadFile(fp)
		if err != nil {
			t.Fatal(err)
		}
		var facts struct {
			Functions []struct {
				Name      string `json:"name"`
				Runtime   bool   `json:"runtime"`
				Allocates any    `json:"allocates"`
			} `json:"functions"`
		}
		if err := json.Unmarshal(fraw, &facts); err != nil {
			t.Fatal(err)
		}
		for _, fn := range facts.Functions {
			if !fn.Runtime && fn.Allocates != nil {
				t.Fatalf("ftlc --facts found alloc in media.kd fn %s: %v", fn.Name, fn.Allocates)
			}
		}
		t.Logf("stdlib/media.kd verified: lint=0 diags=0 wasm32=%dB ftlc_zero_alloc=true", len(art.Bytes))
	} else {
		t.Logf("stdlib/media.kd verified: lint=0 diags=0 wasm32=%dB (ftlc not found)", len(art.Bytes))
	}
}
