package eos

import (
	"errors"
	"fmt"
	"strings"
)

// PlacementMode controls whether an unavailable device backend or kernel may
// fall back to host CPU execution.
type PlacementMode string

const (
	// PlacementStrictDevice fails closed when the target device backend or
	// required kernel is unavailable. It never silently runs on CPU.
	PlacementStrictDevice PlacementMode = "strict_device"

	// PlacementAllowHostFallback permits host CPU execution when a device
	// backend or kernel is unavailable, recording explicit fallback provenance.
	PlacementAllowHostFallback PlacementMode = "allow_host_fallback"
)

// BackendTarget identifies a compute backend for EOS kernel execution.
type BackendTarget string

const (
	BackendCUDA     BackendTarget = "cuda"
	BackendMetal    BackendTarget = "metal"
	BackendVulkan   BackendTarget = "vulkan"
	BackendWebGPU   BackendTarget = "webgpu"
	BackendDirectML BackendTarget = "directml"
	BackendCPU      BackendTarget = "cpu"
)

// ErrDeviceKernelUnavailable is returned under PlacementStrictDevice when a
// requested device backend or kernel cannot execute on the device.
var ErrDeviceKernelUnavailable = errors.New("eos: device kernel unavailable")

// DefaultDeviceKernels lists the baseline compute kernel set required for
// full device-resident inference execution.
var DefaultDeviceKernels = []string{
	"copy_unpack",
	"rms_norm_silu",
	"q4_q8_matvec",
	"batched_matmul",
	"rope",
	"kv_append_gather",
	"attention_softmax",
	"turbo_sparse_attention",
}

// BackendStatus describes whether a backend has an active device execution
// path and which named kernels are available on that path.
type BackendStatus struct {
	Target           BackendTarget   `json:"target"`
	DevicePath       bool            `json:"device_path"`
	SupportedKernels map[string]bool `json:"supported_kernels,omitempty"`
	Reason           string          `json:"reason,omitempty"`
}

// PlacementDecision reports where an operation actually executes, plus any
// fallback reason, missing kernel, transfer accounting, and timing metadata.
type PlacementDecision struct {
	Target           BackendTarget `json:"target"`
	ExecutedOn       BackendTarget `json:"executed_on"`
	Mode             PlacementMode `json:"mode"`
	Kernel           string        `json:"kernel,omitempty"`
	UsedHostFallback bool          `json:"used_host_fallback"`
	MissingKernel    string        `json:"missing_kernel,omitempty"`
	FallbackReason   string        `json:"fallback_reason,omitempty"`
	TransferBytes    int64         `json:"transfer_bytes,omitempty"`
	CompileTimeNanos int64         `json:"compile_time_nanos,omitempty"`
	DeviceTimeNanos  int64         `json:"device_time_nanos,omitempty"`
	Provenance       string        `json:"provenance"`
}

// IsDeviceBackend reports whether target represents a non-host accelerator.
func IsDeviceBackend(target BackendTarget) bool {
	switch target {
	case BackendCUDA, BackendMetal, BackendVulkan, BackendWebGPU, BackendDirectML:
		return true
	default:
		return false
	}
}

func defaultKernelMap() map[string]bool {
	m := make(map[string]bool, len(DefaultDeviceKernels))
	for _, k := range DefaultDeviceKernels {
		m[k] = true
	}
	return m
}

// DefaultBackendCatalog returns the verified baseline device capability matrix:
// CUDA and Metal have active device paths; Vulkan, WebGPU, and DirectML are
// marked unavailable until their compute kernel pipelines are wired.
func DefaultBackendCatalog() map[BackendTarget]BackendStatus {
	return map[BackendTarget]BackendStatus{
		BackendCUDA: {
			Target:           BackendCUDA,
			DevicePath:       true,
			SupportedKernels: defaultKernelMap(),
			Reason:           "device PTX kernel path active",
		},
		BackendMetal: {
			Target:           BackendMetal,
			DevicePath:       true,
			SupportedKernels: defaultKernelMap(),
			Reason:           "device MSL kernel path active",
		},
		BackendVulkan: {
			Target:     BackendVulkan,
			DevicePath: false,
			Reason:     "vulkan compute pipeline and SPIR-V kernel dispatch not yet bound",
		},
		BackendWebGPU: {
			Target:     BackendWebGPU,
			DevicePath: false,
			Reason:     "webgpu WGSL compute dispatch and buffer planner not yet bound",
		},
		BackendDirectML: {
			Target:     BackendDirectML,
			DevicePath: false,
			Reason:     "directml D3D12 operator adapter not yet bound",
		},
		BackendCPU: {
			Target:           BackendCPU,
			DevicePath:       false,
			SupportedKernels: defaultKernelMap(),
			Reason:           "explicit host CPU execution path",
		},
	}
}

// ResolveBackendPlacement resolves execution placement for target using the
// default backend capability catalog. An empty mode defaults to
// PlacementStrictDevice so device targets never silently fall back to CPU.
func ResolveBackendPlacement(target BackendTarget, mode PlacementMode) (PlacementDecision, error) {
	return ResolveBackendPlacementForKernel(target, "", DefaultBackendCatalog(), mode)
}

// ResolveBackendPlacementForKernel resolves placement for target and an
// optional named kernel against catalog. Under PlacementStrictDevice (and when
// mode is empty), missing device paths or kernels fail closed with an error
// wrapping ErrDeviceKernelUnavailable that names the missing kernel.
func ResolveBackendPlacementForKernel(
	target BackendTarget,
	requiredKernel string,
	catalog map[BackendTarget]BackendStatus,
	mode PlacementMode,
) (PlacementDecision, error) {
	normTarget := BackendTarget(strings.ToLower(strings.TrimSpace(string(target))))
	switch normTarget {
	case BackendCUDA, BackendMetal, BackendVulkan, BackendWebGPU, BackendDirectML, BackendCPU:
	default:
		return PlacementDecision{}, fmt.Errorf("eos: unknown backend target %q", target)
	}

	normMode := mode
	if normMode == "" {
		normMode = PlacementStrictDevice
	}
	if normMode != PlacementStrictDevice && normMode != PlacementAllowHostFallback {
		return PlacementDecision{}, fmt.Errorf("eos: unknown placement mode %q", mode)
	}

	kernel := strings.TrimSpace(requiredKernel)
	if normTarget == BackendCPU {
		return PlacementDecision{
			Target:           BackendCPU,
			ExecutedOn:       BackendCPU,
			Mode:             normMode,
			Kernel:           kernel,
			UsedHostFallback: false,
			Provenance:       formatProvenance(BackendCPU, BackendCPU, normMode, kernel, false, "", "explicit_host_target"),
		}, nil
	}

	status, ok := catalog[normTarget]
	if !ok {
		status = BackendStatus{
			Target:     normTarget,
			DevicePath: false,
			Reason:     "backend absent from capability catalog",
		}
	}

	var missingKernel, reason string
	switch {
	case !status.DevicePath:
		if kernel != "" {
			missingKernel = kernel
		} else {
			missingKernel = string(normTarget) + ":device_compute_pipeline"
		}
		if status.Reason != "" {
			reason = status.Reason
		} else {
			reason = "device execution path unavailable"
		}
	case kernel != "" && !status.SupportedKernels[kernel]:
		missingKernel = kernel
		reason = fmt.Sprintf("kernel %q not supported on %s device path", kernel, normTarget)
	default:
		return PlacementDecision{
			Target:           normTarget,
			ExecutedOn:       normTarget,
			Mode:             normMode,
			Kernel:           kernel,
			UsedHostFallback: false,
			Provenance:       formatProvenance(normTarget, normTarget, normMode, kernel, false, "", "device_native"),
		}, nil
	}

	if normMode == PlacementStrictDevice {
		return PlacementDecision{}, fmt.Errorf(
			"%w: target=%s missing_kernel=%s mode=%s reason=%s",
			ErrDeviceKernelUnavailable, normTarget, missingKernel, normMode, reason,
		)
	}

	return PlacementDecision{
		Target:           normTarget,
		ExecutedOn:       BackendCPU,
		Mode:             normMode,
		Kernel:           kernel,
		UsedHostFallback: true,
		MissingKernel:    missingKernel,
		FallbackReason:   reason,
		Provenance:       formatProvenance(normTarget, BackendCPU, normMode, kernel, true, missingKernel, reason),
	}, nil
}

func formatProvenance(
	target, executedOn BackendTarget,
	mode PlacementMode,
	kernel string,
	fallback bool,
	missingKernel, reason string,
) string {
	var b strings.Builder
	b.WriteString("target=")
	b.WriteString(string(target))
	b.WriteString(" executed_on=")
	b.WriteString(string(executedOn))
	b.WriteString(" mode=")
	b.WriteString(string(mode))
	if kernel != "" {
		b.WriteString(" kernel=")
		b.WriteString(kernel)
	}
	if fallback {
		b.WriteString(" host_fallback=true missing_kernel=")
		b.WriteString(missingKernel)
	} else {
		b.WriteString(" host_fallback=false")
	}
	if reason != "" {
		b.WriteString(" reason=")
		b.WriteString(reason)
	}
	return b.String()
}
