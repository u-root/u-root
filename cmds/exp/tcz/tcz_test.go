// Copyright 2025 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//go:build !tinygo || tinygo.enable

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestValidPackageName(t *testing.T) {
	for _, tt := range []struct {
		name string
		want bool
	}{
		{"openssl.tcz", true},
		{"openssl.tcz.dep", true},
		{"", false},
		{".", false},
		{"..", false},
		{"...", false},
		{"....xxx.tcz", false},
		{".hidden.tcz", false},
		{"../escaped.tcz", false},
		{"sub/openssl.tcz", false},
		{"/etc/profile.d/escaped.tcz", false},
	} {
		if got := validPackageName(tt.name); got != tt.want {
			t.Errorf("validPackageName(%q) = %v; want %v", tt.name, got, tt.want)
		}
	}
}

// TestFetchStaysInPackageDir checks that a package name taken from a
// dependency list cannot make fetch write outside the package directory.
func TestFetchStaysInPackageDir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "payload")
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("url.Parse(%q) = %v; want nil", server.URL, err)
	}
	*host, *port = serverURL.Hostname(), serverURL.Port()

	root := t.TempDir()
	tczServerDir = "/8.x/x86_64/tcz"
	tczLocalPackageDir = filepath.Join(root, "packages")
	if err := os.MkdirAll(tczLocalPackageDir, dirMode); err != nil {
		t.Fatalf("os.MkdirAll(%q) = %v; want nil", tczLocalPackageDir, err)
	}

	if err := fetch("inside.tcz"); err != nil {
		t.Fatalf("fetch(\"inside.tcz\") = %v; want nil", err)
	}
	if _, err := os.Stat(filepath.Join(tczLocalPackageDir, "inside.tcz")); err != nil {
		t.Errorf("fetch(\"inside.tcz\") did not store the package: %v", err)
	}

	escaping := "../escaped.tcz"
	if err := fetch(escaping); err == nil {
		t.Errorf("fetch(%q) = nil; want error", escaping)
	}
	if _, err := os.Stat(filepath.Join(root, "escaped.tcz")); !os.IsNotExist(err) {
		t.Errorf("fetch(%q) wrote outside %q", escaping, tczLocalPackageDir)
	}
}
