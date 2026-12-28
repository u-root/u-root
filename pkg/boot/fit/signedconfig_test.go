// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package fit

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/u-root/u-root/pkg/boot"
	"github.com/u-root/u-root/pkg/vfile"
)

func readTestKey(t *testing.T, name string) openpgp.EntityList {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	key, err := openpgp.ReadEntity(packet.NewReader(bytes.NewBuffer(b)))
	if err != nil {
		t.Fatal(err)
	}
	return openpgp.EntityList{key}
}

// replace returns an edit that replaces the nth occurrence of old in the FIT.
func replace(n int, old, repl string) func(*testing.T, []byte) {
	return func(t *testing.T, fit []byte) {
		t.Helper()
		if len(old) != len(repl) {
			t.Fatalf("%q and %q differ in length", old, repl)
		}
		at := 0
		for ; ; n-- {
			i := bytes.Index(fit[at:], []byte(old))
			if i < 0 {
				t.Fatalf("%q not found", old)
			}
			at += i
			if n == 0 {
				break
			}
			at += len(old)
		}
		copy(fit[at:], repl)
	}
}

// removeProperty returns an edit that replaces the first property with value
// after node with FDT_NOP tokens.
func removeProperty(node, value string) func(*testing.T, []byte) {
	return func(t *testing.T, fit []byte) {
		t.Helper()
		at := bytes.Index(fit, []byte(node))
		if at < 0 {
			t.Fatalf("%q not found", node)
		}
		i := bytes.Index(fit[at:], []byte(value))
		if i < 0 {
			t.Fatalf("%q not found", value)
		}
		// The token, the length and the offset of the name.
		start, end := at+i-12, (at+i+len(value)+3)&^3
		if token := binary.BigEndian.Uint32(fit[start:]); token != fdtProp {
			t.Fatalf("token is %#x, want a property", token)
		}
		for ; start < end; start += 4 {
			binary.BigEndian.PutUint32(fit[start:], fdtNop)
		}
	}
}

func TestLoadSignedConfig(t *testing.T) {
	// The beginning of the node of the first configuration.
	const conf1 = "\x00\x00\x00\x01conf-1\x00"
	key0, key1 := readTestKey(t, "key0"), readTestKey(t, "key1")
	fill := func(s string) string { return string(bytes.Repeat([]byte(s), imageSize/len(s))) }

	for _, tt := range []struct {
		desc    string
		file    string
		config  string
		ring    openpgp.KeyRing
		require bool
		edit    func(*testing.T, []byte)
		// kernel and initramfs override the names from the configuration.
		kernel, initramfs string
		wantErr           bool
		wantIs            error
	}{
		{desc: "signed", ring: key0, require: true},
		{desc: "signed, not required", ring: key0},
		{desc: "several keys", ring: append(key1[:1:1], key0...), require: true},
		{desc: "no key ring, not required"},
		{desc: "no key ring", require: true, wantErr: true, wantIs: vfile.ErrNoKeyRing},
		{desc: "wrong key", ring: key1, require: true, wantErr: true},
		{desc: "wrong key, not required", ring: key1, wantErr: true},
		{desc: "configuration without signature", ring: key0, config: "conf-3", require: true, wantErr: true, wantIs: ErrConfigUnsigned},
		{desc: "configuration and images without signature", ring: key0, config: "conf-3", wantErr: true},
		{desc: "missing configuration", ring: key0, config: "conf-4", require: true, wantErr: true},
		{desc: "signed images in an unsigned configuration", file: "fitimage.itb", ring: key0, require: true, wantErr: true, wantIs: ErrConfigUnsigned},
		{desc: "image with a weak hash only", ring: key0, config: "conf-2", wantErr: true},
		{desc: "initramfs not used", ring: key0, kernel: "kernel-1", wantErr: true},
		{desc: "initramfs of another configuration", ring: key0, kernel: "kernel-1", initramfs: "ramdisk-2", wantErr: true},
		{desc: "other default configuration", ring: key0, edit: replace(0, "conf-1\x00", "conf-3\x00"), wantErr: true},
		{desc: "ramdisk replaced", ring: key0, edit: func(t *testing.T, fit []byte) {
			at := bytes.Index(fit, []byte(conf1))
			replace(0, "ramdisk-1\x00", "ramdisk-2\x00")(t, fit[at:])
		}, wantErr: true},
		{desc: "ramdisk removed", ring: key0, edit: removeProperty(conf1, "ramdisk-1\x00"), wantErr: true},
		{desc: "signature renamed", ring: key0, edit: replace(0, "signature-1\x00", "tignature-1\x00"), wantErr: true},
		{desc: "kernel changed", ring: key0, edit: replace(0, "k0k0", "k0k1"), wantErr: true},
		{desc: "initramfs changed", ring: key0, edit: replace(0, "i0i0", "i0i1"), wantErr: true},
		{desc: "images swapped by name", ring: key0, edit: func(t *testing.T, fit []byte) {
			replace(0, "\x01ramdisk-1\x00", "\x01ramdisk-3\x00")(t, fit)
			replace(0, "\x01ramdisk-2\x00", "\x01ramdisk-1\x00")(t, fit)
		}, wantErr: true},
		{desc: "hash algorithm changed", ring: key0, edit: replace(0, "sha256\x00", "sha512\x00"), wantErr: true},
		{desc: "property renamed", ring: key0, edit: func(t *testing.T, fit []byte) {
			names := binary.BigEndian.Uint32(fit[12:])
			replace(0, "\x00ramdisk\x00", "\x00ramdusk\x00")(t, fit[names:])
		}, wantErr: true},
		{desc: "hashed-nodes is not used", ring: key0, edit: replace(0, "/images/ramdisk-1\x00", "/images/ramdisk-2\x00")},
	} {
		t.Run(tt.desc, func(t *testing.T) {
			file := tt.file
			if file == "" {
				file = "signedconfig.itb"
			}
			fit, err := os.ReadFile(filepath.Join("testdata", file))
			if err != nil {
				t.Fatal(err)
			}
			if tt.edit != nil {
				tt.edit(t, fit)
			}
			path := filepath.Join(t.TempDir(), "fit.itb")
			if err := os.WriteFile(path, fit, 0o600); err != nil {
				t.Fatal(err)
			}
			i, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			i.ConfigOverride, i.KeyRing, i.RequireSignedConfig = tt.config, tt.ring, tt.require
			if kernel, initramfs, err := i.LoadConfig(); err == nil {
				i.Kernel, i.InitRAMFS = kernel, initramfs
			}
			if tt.kernel != "" {
				i.Kernel, i.InitRAMFS = tt.kernel, tt.initramfs
			}

			defer func(old func(*boot.LinuxImage, ...boot.LoadOption) error) { loadImage = old }(loadImage)
			loaded := false
			loadImage = func(l *boot.LinuxImage, _ ...boot.LoadOption) error {
				loaded = true
				if tt.wantErr {
					return nil
				}
				compareImage(t, "kernel", fill("k0"), l.Kernel)
				if l.Initrd == nil {
					t.Error("no initramfs")
				} else {
					compareImage(t, "initramfs", fill("i0"), l.Initrd)
				}
				return nil
			}

			err = i.Load()
			if (err != nil) != tt.wantErr {
				t.Errorf("Load() = %v, want error %t", err, tt.wantErr)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("Load() = %v, want %v", err, tt.wantIs)
			}
			if loaded == tt.wantErr {
				t.Errorf("image loaded: %t, want %t", loaded, !tt.wantErr)
			}
		})
	}
}

// Whatever single bit is changed, Load fails or uses the images that were signed.
func TestSignedConfigBitFlips(t *testing.T) {
	ring := readTestKey(t, "key0")
	fit, err := os.ReadFile(filepath.Join("testdata", "signedconfig.itb"))
	if err != nil {
		t.Fatal(err)
	}
	defer func(old func(*boot.LinuxImage, ...boot.LoadOption) error) { loadImage = old }(loadImage)
	loadImage = func(l *boot.LinuxImage, _ ...boot.LoadOption) error {
		compareImage(t, "kernel", "k0", l.Kernel)
		if l.Initrd == nil {
			t.Fatal("no initramfs")
		}
		compareImage(t, "initramfs", "i0", l.Initrd)
		return nil
	}
	for at := range fit {
		b := bytes.Clone(fit)
		b[at] ^= 1
		images, err := ParseConfig(bytes.NewReader(b))
		if err != nil {
			continue
		}
		for _, i := range images {
			i.KeyRing, i.RequireSignedConfig = ring, true
			// Either an error or the images that were signed.
			_ = i.Load()
			if t.Failed() {
				t.Fatalf("byte %#x", at)
			}
		}
	}
}

// endless is a reader without an end, such as a large file from the network.
type endless struct {
	fit []byte
}

func (e endless) ReadAt(p []byte, off int64) (int, error) {
	clear(p)
	if off < int64(len(e.fit)) {
		copy(p, e.fit[off:])
	}
	return len(p), nil
}

func TestParseConfigEndless(t *testing.T) {
	fit, err := os.ReadFile(filepath.Join("testdata", "signedconfig.itb"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseConfig(io.NewSectionReader(endless{fit}, 0, 1<<62)); err != nil {
		t.Errorf("ParseConfig() of a FIT = %v, want nil", err)
	}
	if _, err := ParseConfig(io.NewSectionReader(endless{}, 0, 1<<62)); err == nil {
		t.Error("ParseConfig() of zeros = nil, want an error")
	}
}
