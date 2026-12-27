package netplay

import (
	"bytes"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func TestValidateStepFuncInvariants(t *testing.T) {
	mod := ir.NewModule("game_step")
	mod.Structs = append(mod.Structs, &ir.StructDef{
		Name: "World",
		Fields: []ir.FieldLayout{
			{Name: "x", Type: ir.TyI32},
			{Name: "y", Type: ir.TyI32},
		},
	})
	mod.Structs = append(mod.Structs, &ir.StructDef{
		Name: "BadWorld",
		Fields: []ir.FieldLayout{
			{Name: "ptr", Type: ir.Type{Kind: ir.TypePtr, Elem: &ir.TyI32}},
		},
	})
	mod.Funcs = append(mod.Funcs, &ir.Func{
		Name:   "step_ok",
		Pub:    true,
		Attrs:  []string{"@step(hz=60, rollback=8)"},
		Params: []ir.Local{{ID: 0, Name: "w", Type: ir.Type{Kind: ir.TypeStruct, Name: "World"}, IsParam: true}},
		Ret:    ir.TyVoid,
		Body:   []ir.Stmt{&ir.Return{}},
	})
	mod.Funcs = append(mod.Funcs, &ir.Func{
		Name:   "step_impure",
		Pub:    true,
		Attrs:  []string{"@step(hz=120, rollback=16)"},
		Params: []ir.Local{{ID: 0, Name: "w", Type: ir.Type{Kind: ir.TypeStruct, Name: "BadWorld"}, IsParam: true}},
		Uses:   []ir.UsesRow{{Path: "/clock/mono", Mode: ir.CapRO}},
		Ret:    ir.TyVoid,
		Body:   []ir.Stmt{&ir.Fail{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}}},
	})

	ok, err := ValidateStepFunc(mod, "step_ok")
	if err != nil || !ok.Valid || !ok.UsesEmpty || !ok.FlatState || !ok.NoPanic || ok.Hz != 60 || ok.RollbackFrames != 8 {
		t.Fatalf("expected valid @step audit, got err=%v audit=%+v", err, ok)
	}
	bad, err := ValidateStepFunc(mod, "step_impure")
	if err != nil || bad.Valid || bad.UsesEmpty || bad.FlatState || bad.NoPanic || len(bad.Violations) < 3 {
		t.Fatalf("expected invalid @step audit catching all 3 violations, got err=%v audit=%+v", err, bad)
	}
}

func TestRollbackRingZeroAllocAndDelta(t *testing.T) {
	ring := NewRollbackRing(64*16, 16)
	s0 := bytes.Repeat([]byte{0x11}, 64)
	s1 := bytes.Repeat([]byte{0x22}, 64)
	s1[7] = 0xAB
	dst := make([]byte, 64)
	delta := make([]byte, 64)
	restored := make([]byte, 64)

	sum0 := ring.SaveFrame(10, s0)
	gotSum, ok := ring.LoadFrame(10, dst)
	if !ok || gotSum != sum0 || !bytes.Equal(dst, s0) {
		t.Fatalf("LoadFrame mismatch: ok=%v sum=%x want=%x", ok, gotSum, sum0)
	}
	// Evict slot 10 with frame 26 (10 + 16).
	ring.SaveFrame(26, s1)
	if _, ok := ring.LoadFrame(10, dst); ok {
		t.Fatal("expected evicted frame 10 to return false")
	}

	XORDelta(s0, s1, delta)
	ApplyXORDelta(s0, delta, restored)
	if !bytes.Equal(restored, s1) {
		t.Fatal("XORDelta round-trip failed")
	}

	allocsSave := testing.AllocsPerRun(50, func() { _ = ring.SaveFrame(5, s0) })
	allocsLoad := testing.AllocsPerRun(50, func() { _, _ = ring.LoadFrame(5, dst) })
	allocsSum := testing.AllocsPerRun(50, func() { _ = ChecksumFNV64(s0) })
	allocsXor := testing.AllocsPerRun(50, func() { _ = XORDelta(s0, s1, delta) })
	if allocsSave != 0 || allocsLoad != 0 || allocsSum != 0 || allocsXor != 0 {
		t.Fatalf("expected 0 allocs/op, got save=%.1f load=%.1f sum=%.1f xor=%.1f",
			allocsSave, allocsLoad, allocsSum, allocsXor)
	}
}

func TestPacketEncodeValidateAndZeroAlloc(t *testing.T) {
	var buf [64]byte
	cases := []NetplayPacket{
		{Kind: PacketInputFrame, Peer: 1, Frame: 42, Buttons: 0x05, AxisX: -3, AxisY: 2},
		{Kind: PacketInputAck, Peer: 0, Frame: 43, AckFrame: 42},
		{Kind: PacketChecksumSync, Peer: 1, Frame: 60, Checksum: 0xDEADBEEFCAFEBABE},
		{Kind: PacketRollbackReq, Peer: 0, Frame: 61, TargetFrame: 55},
	}
	for _, tc := range cases {
		n, err := EncodePacket(buf[:], tc)
		if err != nil {
			t.Fatalf("EncodePacket(%d): %v", tc.Kind, err)
		}
		got, err := ValidatePacket(buf[:n])
		if err != nil {
			t.Fatalf("ValidatePacket(%d): %v", tc.Kind, err)
		}
		if got != tc {
			t.Fatalf("round-trip mismatch: got=%+v want=%+v", got, tc)
		}
		// Flip 1 bit -> CRC must fail.
		buf[n-1] ^= 0x01
		if _, err := ValidatePacket(buf[:n]); err != ErrPacketBadCRC {
			t.Fatalf("expected ErrPacketBadCRC, got %v", err)
		}
	}
	if _, err := ValidatePacket(buf[:4]); err != ErrPacketTruncated {
		t.Fatalf("expected ErrPacketTruncated, got %v", err)
	}
	buf[0] ^= 0xFF
	if _, err := ValidatePacket(buf[:20]); err != ErrPacketBadMagic {
		t.Fatalf("expected ErrPacketBadMagic, got %v", err)
	}

	allocs := testing.AllocsPerRun(50, func() {
		n, _ := EncodePacket(buf[:], cases[0])
		_, _ = ValidatePacket(buf[:n])
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op for packet codec, got %.1f", allocs)
	}
}

func TestSimulateRollbackMatchConvergenceAndDesyncDetection(t *testing.T) {
	// 1. 15% loss + 20% reorder + 10% duplicate -> bit-identical convergence!
	rep, err := SimulateRollbackMatch(MatchSimConfig{
		Seed:         0x4B554441,
		TotalFrames:  120,
		WindowFrames: 32,
		DropPct:      15,
		ReorderPct:   20,
		DuplicatePct: 10,
	})
	if err != nil {
		t.Fatalf("SimulateRollbackMatch: %v", err)
	}
	if !rep.Converged || rep.Peer0Checksum != rep.Peer1Checksum || rep.Rollbacks == 0 {
		t.Fatalf("expected rollback convergence under packet loss/reorder, got %+v", rep)
	}
	t.Logf("ROLLBACK_SIM converged=%v rollbacks=%d sent=%d dropped=%d reordered=%d sum=%016x",
		rep.Converged, rep.Rollbacks, rep.PacketsSent, rep.PacketsDropped, rep.PacketsReordered, rep.Peer0Checksum)

	// 2. Deliberate 1-bit desync at frame 40 -> caught with kdv1_ replay token!
	bad, err := SimulateRollbackMatch(MatchSimConfig{
		Seed:                0x4B554441,
		TotalFrames:         100,
		WindowFrames:        32,
		DropPct:             10,
		ReorderPct:          15,
		InjectDesyncAtFrame: 40,
	})
	if err != nil {
		t.Fatalf("SimulateRollbackMatch (desync): %v", err)
	}
	if bad.Converged || bad.DesyncFrame < 0 || !strings.HasPrefix(bad.ReplayToken, "kdv1_") {
		t.Fatalf("expected desync + kdv1_ replay token, got %+v", bad)
	}
	if seed, _, err := verify.DecodeReplayToken(bad.ReplayToken); err != nil || seed != 0x4B554441 {
		t.Fatalf("DecodeReplayToken(%q): seed=%x err=%v", bad.ReplayToken, seed, err)
	}
}

func TestRTCCapSpecMinimal(t *testing.T) {
	capSpec := RTCCapSpec()
	if capSpec.MountPath != "/net/rtc" || len(capSpec.Entries) != 3 {
		t.Fatalf("unexpected /net/rtc cap spec: %+v", capSpec)
	}
}
