package media

import "encoding/binary"

// ── H.264 / HEVC NAL Unit Headers ─────────────────────────────────────────────

// H264NALUHeader represents the 1-byte H.264 NAL header.
type H264NALUHeader struct {
	ForbiddenZero bool
	NalRefIDC     uint8
	Type          uint8
	Payload       []byte
}

// ParseH264NALU parses an H.264 NAL unit with 0 heap allocations.
func ParseH264NALU(nal []byte) (H264NALUHeader, error) {
	if len(nal) < 1 {
		return H264NALUHeader{}, ErrTruncated
	}
	b := nal[0]
	if b&0x80 != 0 {
		return H264NALUHeader{}, ErrInvalidFormat
	}
	return H264NALUHeader{
		ForbiddenZero: false,
		NalRefIDC:     (b >> 5) & 0x03,
		Type:          b & 0x1f,
		Payload:       nal[1:],
	}, nil
}

// MarshalH264NALU writes an H.264 NAL header + payload into dst with 0 allocations.
func MarshalH264NALU(dst []byte, hdr H264NALUHeader) (int, error) {
	need := 1 + len(hdr.Payload)
	if len(dst) < need {
		return 0, ErrBufferTooSmall
	}
	var b uint8
	if hdr.ForbiddenZero {
		b |= 0x80
	}
	b |= (hdr.NalRefIDC & 0x03) << 5
	b |= hdr.Type & 0x1f
	dst[0] = b
	copy(dst[1:], hdr.Payload)
	return need, nil
}

// HEVCNALUHeader represents the 2-byte HEVC/H.265 NAL header.
type HEVCNALUHeader struct {
	Type       uint8
	LayerID    uint8
	TemporalID uint8 // 1..7 (stored as TemporalID - 1)
	Payload    []byte
}

// ParseHEVCNALU parses an HEVC NAL unit with 0 heap allocations.
func ParseHEVCNALU(nal []byte) (HEVCNALUHeader, error) {
	if len(nal) < 2 {
		return HEVCNALUHeader{}, ErrTruncated
	}
	b0, b1 := nal[0], nal[1]
	if b0&0x80 != 0 {
		return HEVCNALUHeader{}, ErrInvalidFormat
	}
	tidPlus1 := b1 & 0x07
	if tidPlus1 == 0 {
		return HEVCNALUHeader{}, ErrInvalidFormat
	}
	return HEVCNALUHeader{
		Type:       (b0 >> 1) & 0x3f,
		LayerID:    ((b0 & 0x01) << 5) | ((b1 >> 3) & 0x1f),
		TemporalID: tidPlus1,
		Payload:    nal[2:],
	}, nil
}

// MarshalHEVCNALU writes an HEVC NAL header + payload into dst.
func MarshalHEVCNALU(dst []byte, hdr HEVCNALUHeader) (int, error) {
	need := 2 + len(hdr.Payload)
	if len(dst) < need {
		return 0, ErrBufferTooSmall
	}
	if hdr.TemporalID == 0 || hdr.TemporalID > 7 {
		return 0, ErrInvalidFormat
	}
	dst[0] = ((hdr.Type & 0x3f) << 1) | ((hdr.LayerID >> 5) & 0x01)
	dst[1] = ((hdr.LayerID & 0x1f) << 3) | (hdr.TemporalID & 0x07)
	copy(dst[2:], hdr.Payload)
	return need, nil
}

// ── AV1 Open Bitstream Unit (OBU) ─────────────────────────────────────────────

// OBUHeader represents an AV1 Open Bitstream Unit with LEB128 size field.
type OBUHeader struct {
	Type         uint8
	HasExtension bool
	HasSize      bool
	TemporalID   uint8
	SpatialID    uint8
	Payload      []byte
}

// ParseOBU parses one AV1 OBU frame with 0 heap allocations.
func ParseOBU(data []byte) (OBUHeader, int, error) {
	if len(data) < 1 {
		return OBUHeader{}, 0, ErrTruncated
	}
	b := data[0]
	if b&0x80 != 0 {
		return OBUHeader{}, 0, ErrInvalidFormat // forbidden bit
	}
	hdr := OBUHeader{
		Type:         (b >> 3) & 0x0f,
		HasExtension: (b & 0x04) != 0,
		HasSize:      (b & 0x02) != 0,
	}
	off := 1
	if hdr.HasExtension {
		if off >= len(data) {
			return OBUHeader{}, 0, ErrTruncated
		}
		ext := data[off]
		hdr.TemporalID = (ext >> 5) & 0x07
		hdr.SpatialID = (ext >> 3) & 0x03
		off++
	}
	if hdr.HasSize {
		var sz uint64
		var shift uint
		ok := false
		for i := 0; i < 8; i++ {
			if off >= len(data) {
				return OBUHeader{}, 0, ErrTruncated
			}
			lb := data[off]
			off++
			sz |= uint64(lb&0x7f) << shift
			if lb&0x80 == 0 {
				ok = true
				break
			}
			shift += 7
		}
		if !ok || sz > uint64(len(data)-off) {
			return OBUHeader{}, 0, ErrTruncated
		}
		hdr.Payload = data[off : off+int(sz)]
		return hdr, off + int(sz), nil
	}
	hdr.Payload = data[off:]
	return hdr, len(data), nil
}

// MarshalOBU writes an AV1 OBU with LEB128 size encoding into dst.
func MarshalOBU(dst []byte, hdr OBUHeader) (int, error) {
	if len(dst) < 2 {
		return 0, ErrBufferTooSmall
	}
	b := (hdr.Type & 0x0f) << 3
	if hdr.HasExtension {
		b |= 0x04
	}
	b |= 0x02 // always emit obu_has_size_field = 1
	off := 0
	dst[off] = b
	off++
	if hdr.HasExtension {
		dst[off] = ((hdr.TemporalID & 0x07) << 5) | ((hdr.SpatialID & 0x03) << 3)
		off++
	}
	sz := uint64(len(hdr.Payload))
	for {
		if off >= len(dst) {
			return 0, ErrBufferTooSmall
		}
		lb := byte(sz & 0x7f)
		sz >>= 7
		if sz > 0 {
			lb |= 0x80
		}
		dst[off] = lb
		off++
		if sz == 0 {
			break
		}
	}
	if off+len(hdr.Payload) > len(dst) {
		return 0, ErrBufferTooSmall
	}
	off += copy(dst[off:], hdr.Payload)
	return off, nil
}

// ── RTP Packet (RFC 3550) ─────────────────────────────────────────────────────

// RTPPacket represents a parsed RFC 3550 RTP packet with 0-alloc payload slicing.
type RTPPacket struct {
	Version     uint8
	Padding     bool
	Extension   bool
	CSRCCount   uint8
	Marker      bool
	PayloadType uint8
	Sequence    uint16
	Timestamp   uint32
	SSRC        uint32
	Payload     []byte
}

// ParseRTP parses an RFC 3550 RTP packet with 0 heap allocations.
func ParseRTP(data []byte) (RTPPacket, error) {
	if len(data) < 12 {
		return RTPPacket{}, ErrTruncated
	}
	b0, b1 := data[0], data[1]
	ver := b0 >> 6
	if ver != 2 {
		return RTPPacket{}, ErrInvalidFormat
	}
	cc := b0 & 0x0f
	off := 12 + int(cc)*4
	if off > len(data) {
		return RTPPacket{}, ErrTruncated
	}
	ext := (b0 & 0x10) != 0
	if ext {
		if off+4 > len(data) {
			return RTPPacket{}, ErrTruncated
		}
		extWords := int(binary.BigEndian.Uint16(data[off+2:]))
		off += 4 + extWords*4
		if off > len(data) {
			return RTPPacket{}, ErrTruncated
		}
	}
	end := len(data)
	pad := (b0 & 0x20) != 0
	if pad {
		if end <= off {
			return RTPPacket{}, ErrTruncated
		}
		padLen := int(data[end-1])
		if padLen == 0 || off+padLen > end {
			return RTPPacket{}, ErrInvalidFormat
		}
		end -= padLen
	}
	return RTPPacket{
		Version:     ver,
		Padding:     pad,
		Extension:   ext,
		CSRCCount:   cc,
		Marker:      (b1 & 0x80) != 0,
		PayloadType: b1 & 0x7f,
		Sequence:    binary.BigEndian.Uint16(data[2:]),
		Timestamp:   binary.BigEndian.Uint32(data[4:]),
		SSRC:        binary.BigEndian.Uint32(data[8:]),
		Payload:     data[off:end],
	}, nil
}

// MarshalRTP writes a standard v2 RTP packet (no CSRC/ext/padding) into dst.
func MarshalRTP(dst []byte, pkt RTPPacket) (int, error) {
	need := 12 + len(pkt.Payload)
	if len(dst) < need {
		return 0, ErrBufferTooSmall
	}
	dst[0] = 0x80 // version 2
	b1 := pkt.PayloadType & 0x7f
	if pkt.Marker {
		b1 |= 0x80
	}
	dst[1] = b1
	binary.BigEndian.PutUint16(dst[2:], pkt.Sequence)
	binary.BigEndian.PutUint32(dst[4:], pkt.Timestamp)
	binary.BigEndian.PutUint32(dst[8:], pkt.SSRC)
	copy(dst[12:], pkt.Payload)
	return need, nil
}

// ── WAV / PCM RIFF Framing ────────────────────────────────────────────────────

// WAVHeader describes a standard PCM RIFF/WAVE header (44 bytes).
type WAVHeader struct {
	SampleRate    uint32
	Channels      uint16
	BitsPerSample uint16
	DataSize      uint32
}

// ParseWAV parses a 44-byte canonical PCM RIFF/WAVE header (scanning past optional metadata chunks).
func ParseWAV(data []byte) (WAVHeader, int, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return WAVHeader{}, 0, ErrInvalidFormat
	}
	var hdr WAVHeader
	haveFmt := false
	off := 12
	for off+8 <= len(data) {
		id := string(data[off : off+4])
		sz := int(binary.LittleEndian.Uint32(data[off+4:]))
		off += 8
		if sz < 0 || off+sz > len(data) {
			return WAVHeader{}, 0, ErrTruncated
		}
		switch id {
		case "fmt ":
			if sz < 16 {
				return WAVHeader{}, 0, ErrInvalidFormat
			}
			audioFmt := binary.LittleEndian.Uint16(data[off:])
			if audioFmt != 1 { // PCM
				return WAVHeader{}, 0, ErrInvalidFormat
			}
			hdr.Channels = binary.LittleEndian.Uint16(data[off+2:])
			hdr.SampleRate = binary.LittleEndian.Uint32(data[off+4:])
			hdr.BitsPerSample = binary.LittleEndian.Uint16(data[off+14:])
			haveFmt = true
		case "data":
			if !haveFmt {
				return WAVHeader{}, 0, ErrInvalidFormat
			}
			hdr.DataSize = uint32(sz)
			return hdr, off, nil
		}
		off += sz
		if sz&1 == 1 && off < len(data) {
			off++
		}
	}
	return WAVHeader{}, 0, ErrTruncated
}

// MarshalWAVHeader writes a canonical 44-byte PCM RIFF/WAVE header into dst.
func MarshalWAVHeader(dst []byte, hdr WAVHeader) (int, error) {
	if len(dst) < 44 {
		return 0, ErrBufferTooSmall
	}
	if hdr.Channels == 0 || hdr.SampleRate == 0 || hdr.BitsPerSample == 0 {
		return 0, ErrInvalidFormat
	}
	blockAlign := hdr.Channels * (hdr.BitsPerSample / 8)
	byteRate := hdr.SampleRate * uint32(blockAlign)
	copy(dst[0:4], "RIFF")
	binary.LittleEndian.PutUint32(dst[4:8], 36+hdr.DataSize)
	copy(dst[8:12], "WAVE")
	copy(dst[12:16], "fmt ")
	binary.LittleEndian.PutUint32(dst[16:20], 16)
	binary.LittleEndian.PutUint16(dst[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(dst[22:24], hdr.Channels)
	binary.LittleEndian.PutUint32(dst[24:28], hdr.SampleRate)
	binary.LittleEndian.PutUint32(dst[28:32], byteRate)
	binary.LittleEndian.PutUint16(dst[32:34], blockAlign)
	binary.LittleEndian.PutUint16(dst[34:36], hdr.BitsPerSample)
	copy(dst[36:40], "data")
	binary.LittleEndian.PutUint32(dst[40:44], hdr.DataSize)
	return 44, nil
}
