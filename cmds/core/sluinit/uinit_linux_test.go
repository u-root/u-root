// Copyright 2027 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//go:build !tinygo || tinygo.enable

package main

import (
	"errors"
	"strings"
	"testing"
)

func TestNoPanic(t *testing.T) {
	if err := noPanic(func() error { return nil }); err != nil {
		t.Errorf("noPanic() = %v, not nil", err)
	}

	want := errors.New("failed")
	if err := noPanic(func() error { return want }); err != want {
		t.Errorf("noPanic() = %v, not %v", err, want)
	}

	var p *struct{ s string }
	err := noPanic(func() error { return errors.New(p.s) })
	if err == nil || !strings.Contains(err.Error(), "nil pointer dereference") {
		t.Errorf("noPanic() = %v, not a nil pointer dereference", err)
	}
}
