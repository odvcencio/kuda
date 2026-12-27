package gfx3d

import (
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
)

// TextureUploadV2 declares a persistent, single-layer RGBA8 texture.
// MipLevels includes the base image. Handles must use increasing slot IDs.
type TextureUploadV2 struct {
	Handle, Width, Height, MipLevels uint32
}

func (t TextureUploadV2) descriptor() [8]uint32 {
	return [8]uint32{t.Handle, t.Width, t.Height, 1, GpuFormatRGBA8SRGB, GpuTextureBinding | GpuTextureCopyDst, t.MipLevels, 1}
}

// WithTextureUploads seals a new manifest whose graph can run only after
// receiving these textures in order. Each upload packet creates and fills
// one or more whole images, with no render pass or surface. The original
// manifest and the caller's descriptors are independent of the result.
func (m *GraphManifest) WithTextureUploads(textures []TextureUploadV2) (*GraphManifest, error) {
	return m.WithTextureUploadFormats(textures, nil)
}

// WithTextureUploadFormats seals the same upload sequence with an explicit
// GpuFormatRGBA8 or GpuFormatRGBA8SRGB per texture. A nil slice or an
// all-sRGB list preserves the WithTextureUploads manifest byte for byte.
func (m *GraphManifest) WithTextureUploadFormats(textures []TextureUploadV2, formats []uint32) (*GraphManifest, error) {
	if !m.valid() || len(m.passes) == 0 || len(m.uploads) != 0 || len(textures) == 0 || len(textures) > math.MaxUint16 {
		return nil, fmt.Errorf("invalid texture upload manifest")
	}
	if formats != nil && len(formats) != len(textures) {
		return nil, fmt.Errorf("expected one upload format per texture")
	}
	version := uint32(1)
	for i, f := range formats {
		switch f {
		case GpuFormatRGBA8:
			version = 2
		case GpuFormatRGBA8SRGB:
		default:
			return nil, fmt.Errorf("invalid texture upload format at %d", i)
		}
	}
	var slot uint16
	for i, t := range textures {
		if t.Handle>>16 == 0 || uint16(t.Handle) <= slot || t.Width == 0 || t.Width > 8192 || t.Height == 0 || t.Height > 8192 ||
			t.MipLevels == 0 || max(t.Width, t.Height)>>(t.MipLevels-1) == 0 {
			return nil, fmt.Errorf("invalid texture upload descriptor %d", i)
		}
		slot = uint16(t.Handle)
	}
	derived := *m
	derived.uploads = slices.Clone(textures)
	b := append(m.CanonicalBytes(), "KTEX"...)
	b = append(b, gpuBytes(version, uint32(len(textures)))...)
	if version == 2 {
		derived.uploadFormats = slices.Clone(formats)
	}
	for i, t := range textures {
		b = append(b, gpuBytes(t.Handle, t.Width, t.Height, t.MipLevels)...)
		if version == 2 {
			b = append(b, gpuBytes(formats[i])...)
		}
	}
	derived.canonical, derived.Digest = b, sha256.Sum256(b)
	return &derived, nil
}

func (m *GraphManifest) uploadDescriptor(i int) [8]uint32 {
	d := m.uploads[i].descriptor()
	if m.uploadFormats != nil {
		d[4] = m.uploadFormats[i]
	}
	return d
}

// The only valid prefix is a declared texture followed by exactly one
// tightly packed write per level. decodeRecords already checked the final
// submit. The ordinary resource, transfer and command checks run afterwards.
func (v *gpuValidation) validateTextureUploads() error {
	records := v.f.Records[:len(v.f.Records)-1]
	if v.f.Flags&^GpuFrameResourceReset != 0 || len(records) == 0 || records[0].Opcode != GpuResTexture {
		return fmt.Errorf("invalid texture upload submission")
	}
	all := v.m.uploads
	if v.standalone && v.f.Flags&GpuFrameResourceReset == 0 {
		// A packet can start anywhere in the list. Replay checks the cursor.
		for v.uploaded < len(all) && all[v.uploaded].Handle != records[0].Words[0] {
			v.uploaded++
		}
	}
	for len(records) > 0 {
		r := records[0]
		if v.uploaded >= len(all) || r.Opcode != GpuResTexture || [8]uint32(r.Words) != v.m.uploadDescriptor(v.uploaded) {
			return &ReplayError{v.f.FrameID, r.Offset, r.Opcode, "unexpected staged texture"}
		}
		t := all[v.uploaded]
		records = records[1:]
		for level := range t.MipLevels {
			if len(records) == 0 {
				return fmt.Errorf("missing texture %#x mip %d", t.Handle, level)
			}
			write := records[0]
			width, height := mipSize(t.Width, level), mipSize(t.Height, level)
			want := [7]uint32{t.Handle, level, 0, width, height, width * 4, height}
			if write.Opcode != GpuOpWriteTexture || [7]uint32(write.Words) != want || uint64(len(write.Data)) != 4*uint64(width)*uint64(height) {
				return &ReplayError{v.f.FrameID, write.Offset, write.Opcode, "invalid staged texture level"}
			}
			records = records[1:]
		}
		v.uploaded++ // shadow state only, committed by Replay after successful submit
	}
	return nil
}

func (v *gpuValidation) requireTextureUploads() error {
	if v.f.Flags&GpuFrameResourceReset != 0 {
		return fmt.Errorf("invalid staged texture setup")
	}
	if v.standalone {
		// Validate dependent views and groups against the sealed descriptors.
		// The actual player must own every resource before any pass may run.
		v.uploaded = len(v.m.uploads)
		for i, t := range v.m.uploads {
			w := v.m.uploadDescriptor(i)
			v.live[t.Handle] = &gpuResource{op: GpuResTexture, w: w[:], staged: true}
			v.generations[uint16(t.Handle)] = uint16(t.Handle >> 16)
		}
	} else if v.uploaded != len(v.m.uploads) {
		return fmt.Errorf("texture uploads incomplete")
	}
	return nil
}
