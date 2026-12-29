// Copyright 2020 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package fit provides tools to read and verify FIT kernel images
// See https://doc.coreboot.org/lib/payloads/fit.html
package fit

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/u-root/u-root/pkg/boot"
	"github.com/u-root/u-root/pkg/dt"
	"github.com/u-root/u-root/pkg/vfile"
)

// Image is a Flattened Image Tree implementation for OSImage.
type Image struct {
	name string
	// Cmdline is the command line for the new kernel.
	Cmdline string
	// Root is the FDT.
	Root *dt.FDT
	// Kernel is the name of the kernel node.
	Kernel string
	// InitRAMFS is the name of the initramfs node.
	InitRAMFS string
	// ConfigOverride is the optional FIT config to use instead of default
	ConfigOverride string
	// SkipInitRAMFS skips the search for an ramdisk entry in the config
	SkipInitRAMFS bool
	// BootRank ranks the priority of the images in boot menu
	BootRank int
	// KeyRing is the optional set of public keys used to validate images at Load
	KeyRing openpgp.KeyRing
	// RequireSignedConfig makes Load fail if the configuration isn't signed
	// by a key in KeyRing. Otherwise Load accepts an unsigned configuration
	// as long as the images themselves are signed, which doesn't stop signed
	// images from being combined in another way or the ramdisk from being
	// left out. A configuration that has a signature is always verified.
	RequireSignedConfig bool

	// raw is the FDT that Root was read from.
	raw []byte
}

var _ = boot.OSImage(&Image{})

// readFDT reads an FDT and also returns the bytes it was read from.
func readFDT(r io.ReadSeeker) (*dt.FDT, []byte, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, nil, err
	}
	// The magic number and the total size. r may be large and not an FDT, so
	// don't read more before checking them.
	var h [8]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, nil, fmt.Errorf("reading FDT header: %w", err)
	}
	if magic := binary.BigEndian.Uint32(h[:]); magic != dt.Magic {
		return nil, nil, fmt.Errorf("invalid FDT magic, got %#08x, expected %#08x", magic, dt.Magic)
	}
	size := binary.BigEndian.Uint32(h[4:])
	if size > dt.MaxTotalSize {
		return nil, nil, fmt.Errorf("FDT too large, %d > %d", size, dt.MaxTotalSize)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(r, int64(size)))
	if err != nil {
		return nil, nil, err
	}
	fdt, err := dt.ReadFDT(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	return fdt, raw, nil
}

// New returns a new image initialized with a file containing an FDT.
func New(n string) (*Image, error) {
	f, err := os.Open(n)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fdt, raw, err := readFDT(f)
	if err != nil {
		return nil, err
	}
	return &Image{name: n, Root: fdt, raw: raw}, nil
}

// ParseConfig reads r for a FIT image and returns a OSImage for each
// configuration parsed.
func ParseConfig(r io.ReadSeeker) ([]Image, error) {
	fdt, raw, err := readFDT(r)
	if err != nil {
		return nil, err
	}

	var images []Image
	configs := fdt.Root().Walk("configurations")
	cn, _ := configs.ListChildNodes()

	for _, n := range cn {
		i := Image{name: n, Root: fdt, ConfigOverride: n, raw: raw}

		kn, in, err := i.LoadConfig()

		if err == nil {
			i.Kernel, i.InitRAMFS = kn, in
			images = append(images, i)
		}
	}

	if len(images) == 0 {
		return nil, fmt.Errorf("failed to find valid usable config")
	}

	return images, nil
}

// String is a Stringer for Image.
func (i *Image) String() string {
	return fmt.Sprintf("FDT %s, kernel %q, initrd %q", i.name, i.Kernel, i.InitRAMFS)
}

// Label returns an Image Label.
func (i *Image) Label() string {
	if i.Kernel == "" {
		return i.name
	}
	return fmt.Sprintf("%s (kernel: %s)", i.name, i.Kernel)
}

// Rank returns an Image Rank.
func (i *Image) Rank() int {
	return i.BootRank
}

// Edit edits the Image cmdline using a func.
func (i *Image) Edit(f func(s string) string) {
	i.Cmdline = f(i.Cmdline)
}

// Load LinuxImage to memory
func loadLinuxImage(i *boot.LinuxImage, opts ...boot.LoadOption) error {
	return i.Load(opts...)
}

// provide chance to mock in test
var loadImage = loadLinuxImage

// Load loads an image and reboots
func (i *Image) Load(opts ...boot.LoadOption) error {
	image := &boot.LinuxImage{
		Cmdline: i.Cmdline,
	}

	read, err := i.imageReader()
	if err != nil {
		return err
	}

	kr, err := read(i.Kernel)
	if err != nil {
		return err
	}
	image.Kernel = kr

	if len(i.InitRAMFS) != 0 {
		ir, err := read(i.InitRAMFS)
		if err != nil {
			return err
		}
		image.Initrd = ir
	}

	return loadImage(image, opts...)
}

// imageReader returns the function that Load reads images with, which verifies
// them if there is a KeyRing.
func (i *Image) imageReader() (func(string) (*bytes.Reader, error), error) {
	if i.KeyRing == nil {
		if i.RequireSignedConfig {
			return nil, vfile.ErrNoKeyRing
		}
		return i.ReadImage, nil
	}

	config, err := i.configNode()
	if err != nil && i.RequireSignedConfig {
		return nil, err
	}
	if i.RequireSignedConfig || (err == nil && len(childrenWithPrefix(config, "signature")) > 0) {
		nodes, err := i.verifyConfig(config, i.KeyRing)
		if err != nil {
			return nil, err
		}
		// The images have to be used the way the configuration says.
		kernel, ramdisk, err := i.LoadConfig()
		if err != nil {
			return nil, err
		}
		if i.Kernel != kernel || i.InitRAMFS != ramdisk {
			return nil, fmt.Errorf("kernel %q and initramfs %q are not the ones of the signed configuration %s, %q and %q",
				i.Kernel, i.InitRAMFS, config.Name, kernel, ramdisk)
		}
		return func(name string) (*bytes.Reader, error) {
			return i.readHashedImage(name, nodes)
		}, nil
	}

	fmt.Printf("Warning: the configuration is not signed, so only the images are verified, not which of them are used\n")
	return func(name string) (*bytes.Reader, error) {
		return i.ReadSignedImage(name, i.KeyRing)
	}, nil
}

// ReadImage reads an image node from an FDT and returns the `data` contents.
func (i *Image) ReadImage(image string) (*bytes.Reader, error) {
	root := i.Root.Root().Walk("images").Walk(image)
	b, err := root.Property("data").AsBytes()
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(b), nil
}

// GetConfigName finds the name of the default configuration or returns the
// override config if available
func (i *Image) GetConfigName() (string, error) {
	if len(i.ConfigOverride) != 0 {
		return i.ConfigOverride, nil
	}

	configs := i.Root.Root().Walk("configurations")
	dc, err := configs.Property("default").AsString()
	if err != nil {
		return "", err
	}

	return dc, nil
}

// LoadConfig loads a configuration from a FIT image
// Returns <kernel_name>, <ramdisk_name>, error
func (i *Image) LoadConfig() (string, string, error) {
	tc, err := i.GetConfigName()
	if err != nil {
		return "", "", err
	}

	configs := i.Root.Root().Walk("configurations")
	config := configs.Walk(tc)
	_, err = config.AsString()
	if err != nil {
		return "", "", err
	}

	var kn, rn string

	kn, err = config.Property("kernel").AsString()
	if err != nil {
		return "", "", err
	}

	// Allow missing initram nodes
	rn, _ = config.Property("ramdisk").AsString()

	return kn, rn, nil
}
