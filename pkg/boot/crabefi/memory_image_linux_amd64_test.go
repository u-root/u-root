// Copyright 2026 the u-root Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo

package crabefi

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/u-root/u-root/pkg/boot/kexec"
)

func TestStageMemoryImage(t *testing.T) {
	mem := kexec.Memory{Phys: kexec.MemoryMap{{Type: kexec.RangeRAM, Range: kexec.Range{Start: arenaMin, Size: 4 * pageSize}}}}
	// The first two pages are already occupied by the firmware and its tables.
	mem.Segments.Insert(kexec.NewSegment([]byte{1}, kexec.Range{Start: arenaMin, Size: pageSize}))
	mem.Phys.Insert(kexec.TypedRange{Range: kexec.Range{Start: arenaMin + pageSize, Size: pageSize}, Type: kexec.RangeReserved})
	image := &MemoryImage{Data: []byte("MZ!"), LoadOptions: "A", Serial: &Serial{Address: 0x3f8, Baud: 115200, RegisterWidth: 1, ClockHz: 1843200}}
	records, err := stageMemoryImage(&mem, image)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].tag != tagCBMEMEntry || records[1].tag != tagSerial {
		t.Fatalf("unexpected records: %+v", records)
	}
	want := cbmemEntry{arenaMin + 2*pageSize, 31, cbmemIDEFIImage}
	if got := records[0].data; got != want {
		t.Fatalf("staged image descriptor: got %+v want %+v", got, want)
	}
	var payload []byte
	for _, segment := range mem.Segments {
		if uint64(segment.Phys.Start) == want.Address {
			payload = segment.Buf
		}
	}
	expected := []byte{1, 0, 0, 0, 24, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 'A', 0, 0, 0, 'M', 'Z', '!'}
	if !bytes.Equal(payload, expected) {
		t.Fatalf("staged bytes: got %x want %x", payload, expected)
	}
	for _, r := range mem.Phys.RAM() {
		if r.Overlaps(kexec.Range{Start: uintptr(want.Address), Size: pageSize}) {
			t.Fatal("staged image is still allocatable")
		}
	}
}

func TestStageMemoryImageRejectsInvalidData(t *testing.T) {
	for _, image := range []MemoryImage{{}, {Data: []byte("MZ"), LoadOptions: "\x00"}, {Data: []byte("MZ")}} {
		// Even a valid image cannot be staged without adequate memory.
		if _, err := stageMemoryImage(&kexec.Memory{}, &image); err == nil {
			t.Errorf("stageMemoryImage(%+v) succeeded", image)
		}
	}
}

func TestMemoryBootCapability(t *testing.T) {
	payload := testPayload(t, nil)
	file, err := parsePayload(bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateMemoryBootABI(file); err == nil {
		t.Fatal("accepted a disk-only entry64 payload for memory boot")
	}
	// The existing fixture has a single note; changing its type makes it a
	// memory capability note without changing the note owner or version.
	binary.LittleEndian.PutUint32(payload[2048+8:], memoryBootNoteType)
	if err := validateMemoryBootABI(file); err != nil {
		t.Fatal(err)
	}
	if err := validateEntryABI(file); err == nil {
		t.Fatal("memory note substituted for entry ABI note")
	}
}
