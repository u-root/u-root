// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package dt

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// TestReadFDTBlockBounds feeds ReadFDT blobs whose header describes a block
// that does not fit inside the blob. Each one must be rejected before the
// declared offset or size reaches a seek or an allocation.
func TestReadFDTBlockBounds(t *testing.T) {
	// Byte offsets of the uint32 header fields that the cases below edit.
	const (
		offTotalSize     = 4
		offSizeDtStrings = 32
	)

	original := &FDT{
		Header:   Header{Magic: Magic, Version: 17, LastCompVersion: 16},
		RootNode: NewNode("", WithProperty(PropertyString("compatible", "u-root,test"))),
	}
	var raw bytes.Buffer
	if _, err := original.Write(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFDT(bytes.NewReader(raw.Bytes())); err != nil {
		t.Fatalf("ReadFDT(unmodified FDT) = %v; want nil", err)
	}

	// Write filled in the block offsets and sizes.
	h := original.Header
	cutMemRsvmap := h.OffMemRsvmap - 1
	cutStructBlock := h.OffDtStruct + h.SizeDtStruct - 1
	// The length of the only property of the root node follows the
	// FDT_BEGIN_NODE token, the empty node name and the FDT_PROP token.
	offPropLen := int(h.OffDtStruct) + 12

	for _, tt := range []struct {
		name   string
		offset int
		value  uint32
	}{
		{
			name:   "memory reservation block past the total size",
			offset: offTotalSize,
			value:  cutMemRsvmap,
		},
		{
			name:   "struct block past the total size",
			offset: offTotalSize,
			value:  cutStructBlock,
		},
		{
			name:   "strings block past the total size",
			offset: offTotalSize,
			value:  h.OffDtStrings,
		},
		{
			name:   "oversized strings block",
			offset: offSizeDtStrings,
			value:  0xfffffff0,
		},
		{
			name:   "property value longer than the struct block",
			offset: offPropLen,
			value:  0xfffffff0,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := bytes.Clone(raw.Bytes())
			binary.BigEndian.PutUint32(b[tt.offset:], tt.value)
			if _, err := ReadFDT(bytes.NewReader(b)); err == nil {
				t.Errorf("ReadFDT(%s) = nil; want an error", tt.name)
			}
		})
	}
}
