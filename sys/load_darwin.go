package sys

import (
	"encoding/binary"
	"fmt"
	"runtime"

	"golang.org/x/sys/unix"
)

func ReadLoad() Load {
	s := Load{Cores: runtime.NumCPU()}
	if b, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(b) >= 24 {
		if scale := float64(binary.LittleEndian.Uint64(b[16:24])); scale > 0 {
			s.Load1 = float64(binary.LittleEndian.Uint32(b[0:4])) / scale
			s.Load5 = float64(binary.LittleEndian.Uint32(b[4:8])) / scale
			s.Load15 = float64(binary.LittleEndian.Uint32(b[8:12])) / scale
		}
	}
	if v, err := unix.SysctlUint32("kern.memorystatus_level"); err == nil {
		s.MemFree = int(v)
	}
	if v, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level"); err == nil {
		s.Pressure = int(v)
	}
	if b, err := unix.SysctlRaw("vm.swapusage"); err == nil && len(b) >= 24 {
		s.Swap = fmt.Sprintf("%.2fM", float64(binary.LittleEndian.Uint64(b[16:24]))/(1<<20))
	}
	return s
}
