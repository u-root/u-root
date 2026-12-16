// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package boot

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/u-root/u-root/pkg/boot/crabefi"
	"github.com/u-root/u-root/pkg/boot/kexec"
	"github.com/u-root/u-root/pkg/curl"
)

// CrabEFIImage boots a fresh UEFI environment using a CrabEFI coreboot payload.
// If EFI is set, it is staged as a one-shot memory application instead.
type CrabEFIImage struct {
	Name     string
	Payload  io.ReaderAt
	BootRank int

	EFI         *url.URL
	LoadOptions string
	Serial      *crabefi.Serial
}

var _ OSImage = &CrabEFIImage{}

// Label returns the configured name or the default firmware menu label.
func (ci *CrabEFIImage) Label() string {
	if ci.Name != "" {
		return ci.Name
	}
	if ci.EFI != nil {
		return fmt.Sprintf("UEFI (%s)", ci.EFI)
	}
	return "UEFI (CrabEFI)"
}

// String describes the payload without reading it.
func (ci *CrabEFIImage) String() string {
	if ci.EFI != nil {
		return fmt.Sprintf("CrabEFI(payload=%s, EFI=%s)", stringer(ci.Payload), ci.EFI)
	}
	return fmt.Sprintf("CrabEFI(payload=%s)", stringer(ci.Payload))
}

// Rank returns the boot menu priority.
func (ci *CrabEFIImage) Rank() int { return ci.BootRank }

// Edit does nothing: this is firmware, not a Linux command line.
func (ci *CrabEFIImage) Edit(func(string) string) {}

// Load implements OSImage.Load. The boot menu still owns cleanup and execution.
func (ci *CrabEFIImage) Load(opts ...LoadOption) error {
	options := defaultLoadOptions()
	for _, opt := range opts {
		opt(options)
	}
	var image *crabefi.MemoryImage
	if ci.EFI != nil {
		if !crabefi.Supported {
			return fmt.Errorf("CrabEFI boot requires amd64 Linux and the standard Go toolchain")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		scheme := curl.DefaultSchemes[ci.EFI.Scheme]
		if scheme == nil {
			return fmt.Errorf("fetch EFI application %s: %w", ci.EFI, curl.ErrNoSuchScheme)
		}
		r, err := scheme.FetchWithoutCache(ctx, ci.EFI)
		if err != nil {
			return fmt.Errorf("fetch EFI application %s: %w", ci.EFI, err)
		}
		if closer, ok := r.(io.Closer); ok {
			defer closer.Close()
		}
		data, err := io.ReadAll(io.LimitReader(r, crabefi.MaxEFIImageSize+1))
		if err != nil {
			return fmt.Errorf("read EFI application: %w", err)
		}
		if len(data) > crabefi.MaxEFIImageSize {
			return fmt.Errorf("EFI application exceeds %d bytes", crabefi.MaxEFIImageSize)
		}
		options.logger.Printf("Fetched EFI application %s (%d bytes)", ci.EFI, len(data))
		image = &crabefi.MemoryImage{Data: data, LoadOptions: ci.LoadOptions, Serial: ci.Serial}
	}
	entry, segments, err := crabefi.PrepareLoadWithImage(ci.Payload, image)
	if err != nil {
		return fmt.Errorf("prepare CrabEFI: %w", err)
	}
	options.logger.Printf("CrabEFI entry %#x, segments: %s", entry, segments)
	if !options.callKexecLoad {
		return nil
	}
	if err := kexec.Load(entry, segments, 0); err != nil {
		return fmt.Errorf("load CrabEFI: %w", err)
	}
	return nil
}
