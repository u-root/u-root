// Copyright 2026 the u-root Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package crabefi

// MaxEFIImageSize bounds both the download and the memory handoff.
const MaxEFIImageSize = 512 << 20

// MemoryImage is an EFI application and its optional UTF-16 load options.
type MemoryImage struct {
	Data        []byte
	LoadOptions string
	Serial      *Serial
}

// Serial describes a 16550-compatible console to retain across kexec.
// A zero value is not valid; omit the record by passing nil.
type Serial struct {
	MMIO                                  bool
	Address, Baud, RegisterWidth, ClockHz uint32
}
