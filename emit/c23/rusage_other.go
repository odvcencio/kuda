//go:build !unix

package c23

import "os"

func peakRSSBytes(_ *os.ProcessState) int64 {
	return 0
}
