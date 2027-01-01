// Copyright 2027 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo && !plan9 && !windows

package uzip

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zipOf writes a zip archive with one entry per name and returns its path. A
// name ending in "/" is a directory, any other name a file holding body.
func zipOf(t *testing.T, body string, names ...string) string {
	t.Helper()

	f := filepath.Join(t.TempDir(), "test.zip")
	archive, err := os.Create(f)
	if err != nil {
		t.Fatalf("os.Create(%q) = _, %v, want _, nil", f, err)
	}
	z := zip.NewWriter(archive)
	for _, name := range names {
		isDir := strings.HasSuffix(name, "/")
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(0o644)
		if isDir {
			hdr.SetMode(os.ModeDir | 0o755)
		}
		w, err := z.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("z.CreateHeader(%q) = _, %v, want _, nil", name, err)
		}
		if isDir {
			continue
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("w.Write() = _, %v, want _, nil", err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatalf("z.Close() = %v, want nil", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("archive.Close() = %v, want nil", err)
	}
	return f
}

// A symlink that already sits in the destination and points out of it must
// not carry a write or a mkdir out of the destination.
func TestFromZipSymlinkEscape(t *testing.T) {
	for _, tt := range []struct {
		name  string
		entry string
	}{
		{name: "file", entry: "link/victim"},
		{name: "mkdir", entry: "link/sub/"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			outside := t.TempDir()
			victim := filepath.Join(outside, "victim")
			if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
				t.Fatal(err)
			}

			f := zipOf(t, "evil", tt.entry)
			if err := FromZip(f, dir); err == nil {
				t.Errorf("FromZip(%q, %q) = nil, want error", f, dir)
			}

			if b, err := os.ReadFile(victim); err != nil || string(b) != "keep" {
				t.Errorf("os.ReadFile(%q) = %q, %v, want %q, nil", victim, b, err, "keep")
			}
			if _, err := os.Stat(filepath.Join(outside, "sub")); !os.IsNotExist(err) {
				t.Errorf("os.Stat(%q) = _, %v, want not exist", filepath.Join(outside, "sub"), err)
			}
		})
	}
}

// A symlink that stays inside the destination keeps working.
func TestFromZipSymlinkWithinRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	f := zipOf(t, "hello", "link/sub/", "link/sub/file1")
	if err := FromZip(f, dir); err != nil {
		t.Fatalf("FromZip(%q, %q) = %v, want nil", f, dir, err)
	}

	f1 := filepath.Join(dir, "real", "sub", "file1")
	if b, err := os.ReadFile(f1); err != nil || string(b) != "hello" {
		t.Errorf("os.ReadFile(%q) = %q, %v, want %q, nil", f1, b, err, "hello")
	}
}
