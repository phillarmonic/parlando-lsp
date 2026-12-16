//go:build windows

package server

import "syscall"

const (
	processQueryLimitedInformation = 0x1000
	processStillActive             = 259
)

func osProcessAlive(processID int) bool {
	if processID <= 0 || uint64(processID) > uint64(^uint32(0)) {
		return false
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(processID))
	if err != nil {
		return false
	}
	defer func() { _ = syscall.CloseHandle(handle) }()
	var exitCode uint32
	if err := syscall.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	return exitCode == processStillActive
}
