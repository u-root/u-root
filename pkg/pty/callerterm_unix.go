// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !plan9 && !windows

package pty

import (
	"errors"
	"syscall"

	"github.com/u-root/u-root/pkg/termios"
)

// callerTerminal opens the terminal this process is attached to and returns it
// with its settings, or returns Discard when the process has none.
//
// Having no controlling terminal is not a failure to allocate a pty. It is a
// caller, such as a daemon in a session of its own, with no terminal to relay
// the pty to and no settings to restore when the command exits. A terminal that
// exists and fails is an error.
func callerTerminal(dev string) (Terminal, *termios.Termios, error) {
	tty, err := termios.NewWithDev(dev)
	if err != nil {
		// ENXIO is what opening /dev/tty returns to a process with no
		// controlling terminal (on Linux, tty_open_current_tty). ENOENT means
		// there is no /dev/tty to open, so no terminal can be reached either.
		// Anything else, ENODEV included, is a terminal that exists and is
		// broken, and is reported.
		if errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.ENOENT) {
			return Discard, nil, nil
		}
		return nil, nil, err
	}
	restorer, err := tty.Get()
	if err != nil {
		tty.Close()
		return nil, nil, err
	}
	return tty, restorer, nil
}
