// Copyright 2027 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo

package tarutil

import "os"

// extractRoot is the directory an archive is extracted into. os.Root follows
// symlinks that stay inside the directory and refuses any name that resolves
// outside of it.
type extractRoot = os.Root

func openExtractRoot(dir string) (*extractRoot, error) {
	return os.OpenRoot(dir)
}
