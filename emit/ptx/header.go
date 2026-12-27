// Package ptx emits NVIDIA PTX for CUDA driver modules.
package ptx

import "fmt"

// Header selects an ISA version compatible with the requested architecture.
// Only known architecture names can be interpolated into the module.
func Header(target string) (string, error) {
	var version string
	switch target {
	case "sm_75":
		version = "6.3"
	case "sm_80":
		version = "7.0"
	case "sm_86":
		version = "7.1"
	case "sm_87":
		version = "7.4"
	case "sm_89", "sm_90":
		version = "7.8"
	case "sm_90a":
		version = "8.0"
	case "sm_100", "sm_100a", "sm_120", "sm_120a":
		version = "8.7"
	case "sm_88", "sm_100f", "sm_103", "sm_103a", "sm_103f", "sm_120f", "sm_121", "sm_121a", "sm_121f":
		version = "8.8"
	case "sm_110", "sm_110a", "sm_110f":
		version = "9.0"
	default:
		return "", fmt.Errorf("unsupported CUDA target %q", target)
	}
	return ".version " + version + "\n.target " + target + "\n.address_size 64\n", nil
}
