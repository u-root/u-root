// Copyright 2026 the u-root Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo

package crabefi

import (
	"debug/elf"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/u-root/u-root/pkg/align"
	"github.com/u-root/u-root/pkg/boot/kexec"
)

const (
	memoryBootNoteType   = 2
	cbmemIDEFIImage      = 0x43454649 // "CEFI"
	memoryBootHeaderSize = 24
	maxLoadOptionsSize   = 64 << 10
	tagSerial            = 0x0f
)

func validateMemoryBootABI(file *elf.File) error {
	return validateABINote(file, memoryBootNoteType, "missing CrabEFI memory boot ABI note; build the payload with --no-default-features --features memory-boot")
}

func stageMemoryImage(mem *kexec.Memory, image *MemoryImage) ([]handoffRecord, error) {
	if len(image.Data) == 0 || len(image.Data) > MaxEFIImageSize {
		return nil, fmt.Errorf("invalid EFI image size %d", len(image.Data))
	}
	if strings.ContainsRune(image.LoadOptions, 0) || len(image.LoadOptions) > maxLoadOptionsSize {
		return nil, fmt.Errorf("invalid EFI load options")
	}
	var options []uint16
	if image.LoadOptions != "" {
		options = append(utf16.Encode([]rune(image.LoadOptions)), 0)
		if len(options)*2 > maxLoadOptionsSize {
			return nil, fmt.Errorf("EFI load options exceed %d bytes", maxLoadOptionsSize)
		}
	}
	length := memoryBootHeaderSize + len(image.Data) + len(options)*2
	// Put the UTF-16 options first, so the buffer is naturally aligned even
	// if the PE file has odd length. All fields on the wire are little endian.
	buf := make([]byte, memoryBootHeaderSize, length)
	binary.LittleEndian.PutUint32(buf[0:4], 1)
	binary.LittleEndian.PutUint32(buf[4:8], memoryBootHeaderSize)
	binary.LittleEndian.PutUint64(buf[8:16], uint64(len(image.Data)))
	binary.LittleEndian.PutUint32(buf[16:20], uint32(len(options)*2))
	for _, c := range options {
		buf = binary.LittleEndian.AppendUint16(buf, c)
	}
	buf = append(buf, image.Data...)

	free := mem.AvailableRAM()
	region, err := free.FindSpace(align.Up(uint(length), pageSize),
		kexec.WithinRange(kexec.RangeFromInterval(arenaMin, mappedMemorySize)), kexec.WithAlignment(pageSize))
	if err != nil {
		return nil, fmt.Errorf("allocate in-memory EFI image: %w", err)
	}
	mem.Phys.Insert(kexec.TypedRange{Range: region, Type: kexec.RangeReserved})
	mem.Segments.Insert(kexec.NewSegment(buf, region))
	records := []handoffRecord{{tagCBMEMEntry, cbmemEntry{uint64(region.Start), uint32(length), cbmemIDEFIImage}}}
	if s := image.Serial; s != nil {
		if s.Address == 0 || s.Baud == 0 || uint64(s.ClockHz) < 16*uint64(s.Baud) ||
			(s.RegisterWidth != 1 && s.RegisterWidth != 4) || (!s.MMIO && (s.Address > 0xfff8 || s.RegisterWidth != 1)) {
			return nil, fmt.Errorf("invalid CrabEFI serial console")
		}
		serialType := uint32(1)
		if s.MMIO {
			serialType = 2
		}
		records = append(records, handoffRecord{tagSerial, [5]uint32{serialType, s.Address, s.Baud, s.RegisterWidth, s.ClockHz}})
	}
	return records, nil
}
