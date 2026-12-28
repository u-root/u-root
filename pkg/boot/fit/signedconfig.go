// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package fit

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/u-root/u-root/pkg/dt"
	"github.com/u-root/u-root/pkg/vfile"
)

// Signed configurations
//
// A signature on an image says nothing about the configuration that uses the
// image, so images with valid signatures can still be combined in a way the
// signer never intended, or the ramdisk can be left out. A signature on the
// configuration covers the configuration and, through their hash nodes, the
// images it refers to.
//
// The signed data is the one described in "Signed Configurations" in
// https://docs.u-boot.org/en/latest/usage/fit/signature.html, so FITs signed
// by mkimage can be verified.

// ErrConfigUnsigned is returned when a signed configuration is required but
// the configuration has no signature.
var ErrConfigUnsigned = errors.New("configuration is not signed")

const (
	fdtBeginNode = 0x1
	fdtEndNode   = 0x2
	fdtProp      = 0x3
	fdtNop       = 0x4
	fdtEnd       = 0x9
)

var errTruncated = errors.New("truncated FDT structure block")

// childrenWithPrefix returns the direct children of n whose name starts with
// prefix.
func childrenWithPrefix(n *dt.Node, prefix string) []*dt.Node {
	var nodes []*dt.Node
	for _, c := range n.Children {
		if strings.HasPrefix(c.Name, prefix) {
			nodes = append(nodes, c)
		}
	}
	return nodes
}

func child(n *dt.Node, name string) (*dt.Node, error) {
	for _, c := range n.Children {
		if c.Name == name {
			return c, nil
		}
	}
	return nil, fmt.Errorf("cannot find node name %q", name)
}

// configNode returns the node of the configuration in use.
func (i *Image) configNode() (*dt.Node, error) {
	name, err := i.GetConfigName()
	if err != nil {
		return nil, err
	}
	configs, err := child(i.Root.RootNode, "configurations")
	if err != nil {
		return nil, err
	}
	return child(configs, name)
}

// signedNodes returns the nodes a signature of config covers: the root node,
// the configuration, and every image it refers to with its hash and cipher
// nodes. The hashed-nodes property of the signature is not used, as the
// signature doesn't cover it.
func (i *Image) signedNodes(config *dt.Node) (map[*dt.Node]bool, error) {
	images, err := child(i.Root.RootNode, "images")
	if err != nil {
		return nil, err
	}

	nodes := map[*dt.Node]bool{i.Root.RootNode: true, config: true}
	for _, p := range config.Properties {
		switch p.Name {
		case "description", "compatible", "default":
			continue
		}
		for name := range strings.SplitSeq(string(p.Value), "\x00") {
			image, err := child(images, name)
			if err != nil {
				// Not a reference to an image.
				continue
			}
			hashes := childrenWithPrefix(image, "hash")
			if len(hashes) == 0 {
				return nil, fmt.Errorf("image %q has no hash node", name)
			}
			nodes[image] = true
			for _, h := range hashes {
				nodes[h] = true
			}
			if cipher, err := child(image, "cipher"); err == nil {
				nodes[cipher] = true
			}
		}
	}
	return nodes, nil
}

// signedRegions returns the parts of the FDT structure block that a signature
// over nodes covers.
func (i *Image) signedRegions(nodes map[*dt.Node]bool) ([]byte, error) {
	h := i.Root.Header
	end := uint64(h.OffDtStruct) + uint64(h.SizeDtStruct)
	if end > uint64(len(i.raw)) {
		return nil, errTruncated
	}
	block := i.raw[h.OffDtStruct:end]

	var out []byte
	// next is the node of the next begin token. The tree was parsed from the
	// same bytes, so its nodes are in the order of the tokens.
	next := i.Root.RootNode
	type level struct {
		node  *dt.Node
		child int
	}
	var stack []level

	for off := 0; ; {
		start := off
		if len(block)-off < 4 {
			return nil, errTruncated
		}
		token := binary.BigEndian.Uint32(block[off:])
		off += 4

		// A node's begin and end are covered if the node or its parent is.
		covered := func() bool {
			l := len(stack)
			return nodes[stack[l-1].node] || (l > 1 && nodes[stack[l-2].node])
		}

		var include bool
		switch token {
		case fdtBeginNode:
			if l := len(stack); l > 0 {
				p := &stack[l-1]
				if p.child >= len(p.node.Children) {
					return nil, errors.New("FDT nodes don't match the structure block")
				}
				next = p.node.Children[p.child]
				p.child++
			} else if start != 0 {
				return nil, errors.New("FDT has more than one root node")
			}
			stack = append(stack, level{node: next})
			n := bytes.IndexByte(block[off:], 0)
			if n < 0 {
				return nil, errTruncated
			}
			off += n + 1
			include = covered()

		case fdtEndNode:
			if len(stack) == 0 {
				return nil, errors.New("unbalanced FDT nodes")
			}
			include = covered()
			stack = stack[:len(stack)-1]

		case fdtProp:
			if len(block)-off < 8 || len(stack) == 0 {
				return nil, errTruncated
			}
			size := binary.BigEndian.Uint32(block[off:])
			nameOff := binary.BigEndian.Uint32(block[off+4:])
			off += 8
			if uint64(size) > uint64(len(block)-off) {
				return nil, errTruncated
			}
			off += int(size)
			name, err := i.propertyName(nameOff)
			if err != nil {
				return nil, err
			}
			switch name {
			case "data", "data-size", "data-position", "data-offset":
				// Covered by the hash of the image.
			default:
				include = nodes[stack[len(stack)-1].node]
			}

		case fdtNop:
			include = len(stack) > 0 && nodes[stack[len(stack)-1].node]

		case fdtEnd:
			if len(stack) != 0 {
				return nil, errors.New("unbalanced FDT nodes")
			}
			return append(out, block[start:off]...), nil

		default:
			return nil, fmt.Errorf("undefined FDT token %#x", token)
		}

		off = (off + 3) &^ 3
		if off > len(block) {
			return nil, errTruncated
		}
		if include {
			out = append(out, block[start:off]...)
		}
	}
}

// propertyName returns the string at off in the FDT strings block.
func (i *Image) propertyName(off uint32) (string, error) {
	block, err := i.stringsBlock(i.Root.Header.SizeDtStrings)
	if err != nil {
		return "", err
	}
	if uint64(off) >= uint64(len(block)) {
		return "", errors.New("property name strays past the end of the FDT strings block")
	}
	name, _, ok := bytes.Cut(block[off:], []byte{0})
	if !ok {
		return "", errors.New("property name is not terminated")
	}
	return string(name), nil
}

// stringsBlock returns the first size bytes of the FDT strings block.
func (i *Image) stringsBlock(size uint32) ([]byte, error) {
	h := i.Root.Header
	end := uint64(h.OffDtStrings) + uint64(size)
	if size > h.SizeDtStrings || end > uint64(len(i.raw)) {
		return nil, errors.New("truncated FDT strings block")
	}
	return i.raw[h.OffDtStrings:end], nil
}

// verifyConfig checks that config has a signature by a key in ring, and
// returns the nodes the signature covers.
func (i *Image) verifyConfig(config *dt.Node, ring openpgp.KeyRing) (map[*dt.Node]bool, error) {
	sigNodes := childrenWithPrefix(config, "signature")
	if len(sigNodes) == 0 {
		return nil, vfile.ErrUnsigned{Path: config.Name, Err: ErrConfigUnsigned}
	}
	if i.raw == nil {
		return nil, vfile.ErrUnsigned{Path: config.Name, Err: errors.New("only an image from New or ParseConfig can have its configuration verified")}
	}
	nodes, err := i.signedNodes(config)
	if err != nil {
		return nil, vfile.ErrUnsigned{Path: config.Name, Err: err}
	}
	regions, err := i.signedRegions(nodes)
	if err != nil {
		return nil, vfile.ErrUnsigned{Path: config.Name, Err: err}
	}

	for _, n := range sigNodes {
		err := i.verifyConfigSignature(n, regions, ring)
		if err == nil {
			return nodes, nil
		}
		fmt.Printf("Ignoring failed signature %s of configuration %s: %v\n", n.Name, config.Name, err)
	}
	return nil, vfile.ErrUnsigned{Path: config.Name, Err: vfile.ErrWrongSigner{KeyRing: ring}}
}

func (i *Image) verifyConfigSignature(n *dt.Node, regions []byte, ring openpgp.KeyRing) error {
	sigs, err := parseSignatures(n)
	if err != nil {
		return err
	}
	// The offset and the size of the property names that were signed. The
	// offset is always 0.
	p, ok := n.LookProperty("hashed-strings")
	if !ok || len(p.Value) != 8 {
		return errors.New("missing or invalid hashed-strings")
	}
	names, err := i.stringsBlock(binary.BigEndian.Uint32(p.Value[4:]))
	if err != nil {
		return err
	}
	signed := append(slices.Clip(regions), names...)
	_, err = sigs[0].Verify(signed, ring)
	return err
}

// readHashedImage reads an image that a verified configuration refers to and
// checks it against its hash nodes. nodes are the nodes covered by the
// signature of the configuration.
func (i *Image) readHashedImage(name string, nodes map[*dt.Node]bool) (*bytes.Reader, error) {
	images, err := child(i.Root.RootNode, "images")
	if err != nil {
		return nil, err
	}
	image, err := child(images, name)
	if err != nil {
		return nil, err
	}
	if !nodes[image] {
		return nil, vfile.ErrUnsigned{Path: name, Err: errors.New("image is not part of the signed configuration")}
	}
	data, ok := image.LookProperty("data")
	if !ok {
		return nil, fmt.Errorf("image %q has no data", name)
	}

	checked := false
	for _, n := range childrenWithPrefix(image, "hash") {
		algo, ok := n.LookProperty("algo")
		if !ok {
			return nil, vfile.ErrInvalidHash{Path: name, Err: fmt.Errorf("%s has no algo", n.Name)}
		}
		h, err := parseHash(string(algo.Value))
		if err != nil || !h.Available() {
			// Weak or unknown, so it doesn't count.
			continue
		}
		value, ok := n.LookProperty("value")
		if !ok {
			return nil, vfile.ErrInvalidHash{Path: name, Err: vfile.ErrNoExpectedHash}
		}
		if _, err := vfile.CheckHashedContent(bytes.NewReader(data.Value), value.Value, h.New()); err != nil {
			return nil, err
		}
		checked = true
	}
	if !checked {
		return nil, vfile.ErrInvalidHash{Path: name, Err: errors.New("no hash node with a secure hash")}
	}
	return bytes.NewReader(data.Value), nil
}
