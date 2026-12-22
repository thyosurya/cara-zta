//go:build windows

package session

import "syscall"

func processCPUSeconds() float64 {
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0
	}
	var c, e, k, u syscall.Filetime
	if err := syscall.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return 0
	}
	total := (uint64(k.HighDateTime)<<32 | uint64(k.LowDateTime)) +
		(uint64(u.HighDateTime)<<32 | uint64(u.LowDateTime))
	return float64(total) / 1e7 // 100ns units -> seconds
}
