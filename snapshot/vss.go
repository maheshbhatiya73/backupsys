//go:build windows
// +build windows

package snapshot

import (
	"context"
	"fmt"
	"time"
)

type VSS struct {
	ds *DiskShadow
}

func NewVSS(drive string) (*VSS, error) {
	return NewVSSWithDebug(drive, false)
}

func NewVSSWithDebug(drive string, debug bool) (*VSS, error) {
	if !isElevated() {
		return nil, fmt.Errorf("VSS snapshot requires Administrator rights. Please run PowerShell as Administrator")
	}

	ds, err := NewDiskShadow(drive, debug)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := ds.Start(ctx); err != nil {
		ds.Cleanup()
		return nil, err
	}

	return &VSS{ds: ds}, nil
}

func (v *VSS) Path() string { return v.ds.Path() }
func (v *VSS) Cleanup() error {
	if v.ds == nil {
		return nil
	}
	return v.ds.Cleanup()
}
