// Copyright 2027 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build tinygo

package tarutil

import (
	"os"
	"path/filepath"
)

// extractRoot is the directory an archive is extracted into. TinyGo has no
// os.Root, so names are joined to the directory and symlinks inside it are
// followed wherever they lead.
type extractRoot struct {
	dir string
}

func openExtractRoot(dir string) (*extractRoot, error) {
	return &extractRoot{dir: dir}, nil
}

func (r *extractRoot) Close() error {
	return nil
}

func (r *extractRoot) Name() string {
	return r.dir
}

func (r *extractRoot) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(filepath.Join(r.dir, name), flag, perm)
}

func (r *extractRoot) MkdirAll(name string, perm os.FileMode) error {
	return os.MkdirAll(filepath.Join(r.dir, name), perm)
}

func (r *extractRoot) Chmod(name string, mode os.FileMode) error {
	return os.Chmod(filepath.Join(r.dir, name), mode)
}
