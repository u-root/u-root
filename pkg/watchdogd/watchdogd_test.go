// Copyright 2025 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo

package watchdogd

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// The daemon runs arm, disarm and stop operations for any peer that can
// connect to its control socket, so the socket must not be reachable by
// other users whatever umask the daemon inherited.
func TestSetupListenerSocketIsOwnerOnly(t *testing.T) {
	old := unix.Umask(0)
	defer unix.Umask(old)

	uds := filepath.Join(t.TempDir(), "watchdogd")
	l, cleanup, err := setupListener(uds)
	if err != nil {
		t.Fatalf("setupListener(%q) = %v, want nil", uds, err)
	}
	defer cleanup()
	defer l.Close()

	fi, err := os.Stat(uds)
	if err != nil {
		t.Fatalf("Stat(%q) = %v, want nil", uds, err)
	}
	if perm := fi.Mode().Perm(); perm&0o177 != 0 {
		t.Errorf("control socket %q has mode %#o, want no access for group or others", uds, perm)
	}
}
