//go:build !(linux && amd64) || kuda_static

package scene3d

// VulkanDeviceInfo describes a physical Vulkan device.
type VulkanDeviceInfo struct {
	Name       string
	DriverName string
	DriverInfo string
	DeviceType uint32
	APIVersion uint32
}

// VulkanAvailable reports whether direct native Vulkan 1.3 rendering is supported on this target.
func VulkanAvailable() bool {
	return false
}

// ListVulkanDevices returns ErrVulkanUnavailable when the Vulkan loader is disabled.
func ListVulkanDevices() ([]VulkanDeviceInfo, error) {
	return nil, ErrVulkanUnavailable
}

func renderVulkanOffscreen(_ *Scene, _, _ int) (*RenderFrame, error) {
	return nil, ErrVulkanUnavailable
}
