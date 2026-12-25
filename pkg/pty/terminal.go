// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package pty

import (
	"io"

	"github.com/u-root/u-root/pkg/termios"
)

// Terminal is what a Pty uses of the calling process's own terminal: a
// *termios.TTYIO when there is one, and Discard when there is not.
type Terminal interface {
	io.ReadWriter
	Get() (*termios.Termios, error)
	Set(*termios.Termios) error
	GetWinSize() (*termios.Winsize, error)
	Raw() (*termios.Termios, error)
}

// Discard is the Terminal of a process that has no controlling terminal, as
// io.Discard is the Writer of output that has nowhere to go.
//
// Writes succeed and go nowhere, so Run still reads the command's output, which
// would otherwise fill the pty and stop the command. Reads end at once with
// io.EOF, so there is no input to relay. It has no settings and no window size:
// Get, Raw and GetWinSize return nil, and Set does nothing.
var Discard Terminal = discard{}

type discard struct{}

func (discard) Read([]byte) (int, error)              { return 0, io.EOF }
func (discard) Write(b []byte) (int, error)           { return len(b), nil }
func (discard) Get() (*termios.Termios, error)        { return nil, nil }
func (discard) Set(*termios.Termios) error            { return nil }
func (discard) GetWinSize() (*termios.Winsize, error) { return nil, nil }
func (discard) Raw() (*termios.Termios, error)        { return nil, nil }
