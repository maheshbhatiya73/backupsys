//go:build !windows
// +build !windows

package snapshot

import "fmt"

type VSS struct{}

func NewVSS(drive string) (*VSS, error) {
	return nil, fmt.Errorf("VSS snapshots are only supported on Windows")
}

func NewVSSWithDebug(drive string, debug bool) (*VSS, error) {
	return nil, fmt.Errorf("VSS snapshots are only supported on Windows")
}

func (v *VSS) Path() string   { return "" }
func (v *VSS) Cleanup() error { return nil }
