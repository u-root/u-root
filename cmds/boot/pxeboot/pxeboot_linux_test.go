// Copyright 2026 the u-root Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo

package main

import (
	"net/url"
	"testing"
)

func TestEFIRequiresOptInAndAnEFIFile(t *testing.T) {
	for _, tc := range []struct {
		name, path, payload string
		want                bool
	}{
		{"no opt-in", "/netboot.xyz.efi", "", false},
		{"config", "/boot.ipxe", "/boot/crabefi.elf", false},
		{"EFI app", "/BOOTX64.EFI", "/boot/crabefi.elf", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uri := &url.URL{Scheme: "tftp", Host: "192.0.2.1", Path: tc.path}
			got := efiBootImage(uri, tc.payload, "test option", nil)
			if (got != nil) != tc.want {
				t.Fatalf("efiBootImage = %v; want present=%t", got, tc.want)
			}
			if got != nil && (got.EFI != uri || got.LoadOptions != "test option") {
				t.Fatalf("unexpected image: %+v", got)
			}
		})
	}
}

func TestParseCrabSerial(t *testing.T) {
	got, err := parseCrabSerial("mmio32,0xfedca000,115200,48000000")
	if err != nil || got.Address != 0xfedca000 || !got.MMIO || got.RegisterWidth != 4 || got.Baud != 115200 || got.ClockHz != 48000000 {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, v := range []string{"mmio32", "mmio4,1,2,3", "io,0,1,2", "io,0x100000000,1,2"} {
		if _, err := parseCrabSerial(v); err == nil {
			t.Errorf("accepted %s", v)
		}
	}
}
