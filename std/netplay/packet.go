package netplay

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	PacketMagic   uint16 = 0x4B44 // "KD"
	PacketVersion uint8  = 1
	HeaderBytes   int    = 12

	PacketInputFrame   uint8 = 1
	PacketInputAck     uint8 = 2
	PacketChecksumSync uint8 = 3
	PacketRollbackReq  uint8 = 4
)

var (
	ErrPacketTruncated  = errors.New("netplay: packet truncated")
	ErrPacketBadMagic   = errors.New("netplay: invalid packet magic")
	ErrPacketBadVersion = errors.New("netplay: unsupported packet version")
	ErrPacketBadKind    = errors.New("netplay: unknown packet kind")
	ErrPacketBadLength  = errors.New("netplay: payload length mismatch")
	ErrPacketBadCRC     = errors.New("netplay: CRC16 mismatch")
	ErrBufferTooSmall   = errors.New("netplay: encode buffer too small")
)

// NetplayPacket represents one bit-packed zero-copy netplay protocol frame.
type NetplayPacket struct {
	Kind        uint8
	Flags       uint8
	Peer        uint8
	Frame       uint32
	Buttons     uint16
	AxisX       int16
	AxisY       int16
	AckFrame    uint32
	TargetFrame uint32
	Checksum    uint64
}

func payloadLenForKind(kind uint8) (int, bool) {
	switch kind {
	case PacketInputFrame:
		return 8, true
	case PacketInputAck:
		return 6, true
	case PacketChecksumSync:
		return 10, true
	case PacketRollbackReq:
		return 6, true
	default:
		return 0, false
	}
}

func crc16CCITT(b []byte) uint16 {
	var crc uint16 = 0xFFFF
	for _, x := range b {
		crc ^= uint16(x) << 8
		for i := 0; i < 8; i++ {
			if (crc & 0x8000) != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// EncodePacket serializes pkt into dst with zero heap allocations and returns bytes written.
func EncodePacket(dst []byte, pkt NetplayPacket) (int, error) {
	plen, ok := payloadLenForKind(pkt.Kind)
	if !ok {
		return 0, fmt.Errorf("%w: %d", ErrPacketBadKind, pkt.Kind)
	}
	total := HeaderBytes + plen
	if len(dst) < total {
		return 0, ErrBufferTooSmall
	}
	binary.LittleEndian.PutUint16(dst[0:2], PacketMagic)
	dst[2] = PacketVersion
	dst[3] = pkt.Kind
	dst[4] = pkt.Flags
	dst[5] = 0 // reserved
	binary.LittleEndian.PutUint32(dst[6:10], pkt.Frame)
	binary.LittleEndian.PutUint16(dst[10:12], uint16(plen))

	p := dst[HeaderBytes:total]
	p[0] = pkt.Peer
	p[1] = 0
	switch pkt.Kind {
	case PacketInputFrame:
		binary.LittleEndian.PutUint16(p[2:4], pkt.Buttons)
		binary.LittleEndian.PutUint16(p[4:6], uint16(pkt.AxisX))
		binary.LittleEndian.PutUint16(p[6:8], uint16(pkt.AxisY))
	case PacketInputAck:
		binary.LittleEndian.PutUint32(p[2:6], pkt.AckFrame)
	case PacketChecksumSync:
		binary.LittleEndian.PutUint64(p[2:10], pkt.Checksum)
	case PacketRollbackReq:
		binary.LittleEndian.PutUint32(p[2:6], pkt.TargetFrame)
	}

	// Store CRC-16 over header[0:5]+frame[6:10]+payload in reserved byte? Keep CRC in bytes 10..12?
	// Wait: use bytes 5? No: store explicit 16-bit header layout:
	// [0:2]=magic, [2]=ver, [3]=kind, [4]=flags, [5]=plen, [6:10]=frame, [10:12]=crc16!
	dst[5] = uint8(plen)
	// Recompute CRC over [0:10] + payload.
	var crc uint16 = 0xFFFF
	for i := 0; i < 10; i++ {
		crc ^= uint16(dst[i]) << 8
		for j := 0; j < 8; j++ {
			if (crc & 0x8000) != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	for _, x := range p {
		crc ^= uint16(x) << 8
		for j := 0; j < 8; j++ {
			if (crc & 0x8000) != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	binary.LittleEndian.PutUint16(dst[10:12], crc)
	return total, nil
}

// ValidatePacket decodes and validates a wire packet in a single allocation-free pass.
func ValidatePacket(buf []byte) (NetplayPacket, error) {
	if len(buf) < HeaderBytes {
		return NetplayPacket{}, ErrPacketTruncated
	}
	if binary.LittleEndian.Uint16(buf[0:2]) != PacketMagic {
		return NetplayPacket{}, ErrPacketBadMagic
	}
	if buf[2] != PacketVersion {
		return NetplayPacket{}, ErrPacketBadVersion
	}
	kind := buf[3]
	wantLen, ok := payloadLenForKind(kind)
	if !ok {
		return NetplayPacket{}, ErrPacketBadKind
	}
	plen := int(buf[5])
	total := HeaderBytes + wantLen
	if plen != wantLen || len(buf) != total {
		return NetplayPacket{}, ErrPacketBadLength
	}
	p := buf[HeaderBytes:total]
	wantCRC := binary.LittleEndian.Uint16(buf[10:12])
	var crc uint16 = 0xFFFF
	for i := 0; i < 10; i++ {
		crc ^= uint16(buf[i]) << 8
		for j := 0; j < 8; j++ {
			if (crc & 0x8000) != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	for _, x := range p {
		crc ^= uint16(x) << 8
		for j := 0; j < 8; j++ {
			if (crc & 0x8000) != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	if crc != wantCRC {
		return NetplayPacket{}, ErrPacketBadCRC
	}

	pkt := NetplayPacket{
		Kind:  kind,
		Flags: buf[4],
		Frame: binary.LittleEndian.Uint32(buf[6:10]),
		Peer:  p[0],
	}
	switch kind {
	case PacketInputFrame:
		pkt.Buttons = binary.LittleEndian.Uint16(p[2:4])
		pkt.AxisX = int16(binary.LittleEndian.Uint16(p[4:6]))
		pkt.AxisY = int16(binary.LittleEndian.Uint16(p[6:8]))
	case PacketInputAck:
		pkt.AckFrame = binary.LittleEndian.Uint32(p[2:6])
	case PacketChecksumSync:
		pkt.Checksum = binary.LittleEndian.Uint64(p[2:10])
	case PacketRollbackReq:
		pkt.TargetFrame = binary.LittleEndian.Uint32(p[2:6])
	}
	return pkt, nil
}
