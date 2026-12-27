package media

// Coarse Plan 9 7-verb media capability mounts (`KD7004`: <= 3 entries, depth <= 2).
const (
	MountMediaVideo = "/media/video"
	MountMediaAudio = "/media/audio"
)

// CapEntryDesc describes one coarse file inside a Plan 9 `/media/*` capability schema.
type CapEntryDesc struct {
	Path string `json:"path"`
	Mode string `json:"mode"` // "ctl", "wo", or "ro"
	Kind string `json:"kind"` // whole frame / packet block descriptor
}

// MediaVideoSchema returns the minimal 3-file coarse Plan 9 `/media/video` boundary.
// Only whole encoded packets (`in`) and whole planar frames (`out`) cross the boundary.
func MediaVideoSchema() []CapEntryDesc {
	return []CapEntryDesc{
		{Path: "/media/video/ctl", Mode: "ctl", Kind: "codec_config_json_or_tlv"},
		{Path: "/media/video/in", Mode: "wo", Kind: "compressed_obu_or_nal_packet"},
		{Path: "/media/video/out", Mode: "ro", Kind: "planar_video_frame_slab"},
	}
}

// MediaAudioSchema returns the minimal 3-file coarse Plan 9 `/media/audio` boundary.
// Only 10-20 ms encoded packets (`in`) and planar audio frames (`out`) cross the boundary.
func MediaAudioSchema() []CapEntryDesc {
	return []CapEntryDesc{
		{Path: "/media/audio/ctl", Mode: "ctl", Kind: "audio_format_config"},
		{Path: "/media/audio/in", Mode: "wo", Kind: "compressed_audio_packet"},
		{Path: "/media/audio/out", Mode: "ro", Kind: "planar_audio_frame_block"},
	}
}

// HardwareCodecBackend describes an optional native hardware or C FFI codec
// accessed strictly through Kuda's `/unsafe/ffi:ctl` capability boundary.
type HardwareCodecBackend struct {
	Name        string `json:"name"`
	Codec       string `json:"codec"`
	RequiredCap string `json:"required_cap"`
	Library     string `json:"library"`
}

// KnownHardwareBackends returns standard external codec bridges gated behind `/unsafe/ffi:ctl`.
func KnownHardwareBackends() []HardwareCodecBackend {
	return []HardwareCodecBackend{
		{Name: "vaapi", Codec: "av1/hevc/h264", RequiredCap: "/unsafe/ffi:ctl", Library: "libva"},
		{Name: "nvenc", Codec: "av1/hevc/h264", RequiredCap: "/unsafe/ffi:ctl", Library: "libnvidia-encode"},
		{Name: "videotoolbox", Codec: "hevc/h264", RequiredCap: "/unsafe/ffi:ctl", Library: "VideoToolbox.framework"},
		{Name: "dav1d", Codec: "av1", RequiredCap: "/unsafe/ffi:ctl", Library: "libdav1d"},
		{Name: "libopus", Codec: "opus", RequiredCap: "/unsafe/ffi:ctl", Library: "libopus"},
	}
}
