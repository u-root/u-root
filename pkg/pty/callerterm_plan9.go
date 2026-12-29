// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package pty

import (
	"github.com/u-root/u-root/pkg/termios"
)

// callerTerminal opens the terminal this process is attached to and returns it
// with its settings, or returns Discard when the process has none.
//
// Plan 9 has no controlling-terminal concept to fail on, and pty.New there is
// still unimplemented, so any failure to open the device is taken as no
// terminal.
func callerTerminal(dev string) (Terminal, *termios.Termios, error) {
	tty, err := termios.NewWithDev(dev)
	if err != nil {
		return Discard, nil, nil
	}
	restorer, err := tty.Get()
	if err != nil {
		tty.Close()
		return nil, nil, err
	}
	return tty, restorer, nil
}
