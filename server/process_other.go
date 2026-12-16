//go:build !unix && !windows

package server

func osProcessAlive(processID int) bool {
	return processID > 0
}
