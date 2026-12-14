//go:build linux

package hw

import (
	"os"
	"path/filepath"
	"strconv"
)

// amdAPUMemory describes the memory of an AMD GPU built into a processor, and
// reports false for a card with memory of its own.
//
// Its "VRAM" is a part of system RAM set aside at boot, often far less than
// what the GPU works with: amdgpu maps more system RAM as it is needed, up to
// the GTT limit. Both together are what a model can use, which is how the
// performance monitor counts it too.
func amdAPUMemory(devicePath string) (AcceleratorMemory, bool) {
	if !isAMDAPU(devicePath) {
		return AcceleratorMemory{}, false
	}
	size := func(name string) uint64 {
		n, _ := strconv.ParseUint(readTrimmed(filepath.Join(devicePath, name)), 10, 64)
		return n
	}
	reserved, mapped := size("mem_info_vram_total"), size("mem_info_gtt_total")
	if mapped == 0 {
		return AcceleratorMemory{}, false
	}
	memory := AcceleratorMemory{Kind: "shared_system", CapacityBytes: uint64Ptr(reserved + mapped)}
	if reserved > 0 {
		memory.ReservedBytes = uint64Ptr(reserved)
	}
	return memory, true
}

// isAMDAPU is the test internal/perf/monitor uses: kernels that have the uma
// directory create it only for APUs, and older ones leave out both other
// files only there.
func isAMDAPU(devicePath string) bool {
	if fi, err := os.Stat(filepath.Join(devicePath, "uma")); err == nil && fi.IsDir() {
		return true
	}
	_, vendorErr := os.Stat(filepath.Join(devicePath, "mem_info_vram_vendor"))
	_, boardErr := os.Stat(filepath.Join(devicePath, "board_info"))
	return os.IsNotExist(vendorErr) && os.IsNotExist(boardErr)
}
