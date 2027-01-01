// Copyright 2027 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo && !plan9 && !windows

package tarutil

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// archiveOf returns a tar archive with one entry per header. Regular files
// get body as their contents.
func archiveOf(t *testing.T, body string, hdrs ...*tar.Header) io.Reader {
	t.Helper()

	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, hdr := range hdrs {
		if hdr.Typeflag == tar.TypeReg {
			hdr.Size = int64(len(body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tw.WriteHeader(%q) = %v, want nil", hdr.Name, err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatalf("tw.Write() = _, %v, want _, nil", err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tw.Close() = %v, want nil", err)
	}
	return &b
}

// A symlink that already sits in the destination and points out of it must
// not carry a write, a mkdir or a chmod out of the destination.
func TestExtractDirSymlinkEscape(t *testing.T) {
	for _, tt := range []struct {
		name string
		hdr  *tar.Header
	}{
		{name: "file", hdr: &tar.Header{Name: "link/victim", Typeflag: tar.TypeReg, Mode: 0o666}},
		{name: "mkdir", hdr: &tar.Header{Name: "link/sub/", Typeflag: tar.TypeDir, Mode: 0o777}},
		{name: "chmod", hdr: &tar.Header{Name: "link/", Typeflag: tar.TypeDir, Mode: 0o777}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			outside := t.TempDir()
			victim := filepath.Join(outside, "victim")
			if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(outside, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
				t.Fatal(err)
			}

			if err := ExtractDir(archiveOf(t, "evil", tt.hdr), dir, nil); err == nil {
				t.Errorf("ExtractDir(%q) = nil, want error", tt.hdr.Name)
			}

			if b, err := os.ReadFile(victim); err != nil || string(b) != "keep" {
				t.Errorf("os.ReadFile(%q) = %q, %v, want %q, nil", victim, b, err, "keep")
			}
			if _, err := os.Stat(filepath.Join(outside, "sub")); !os.IsNotExist(err) {
				t.Errorf("os.Stat(%q) = _, %v, want not exist", filepath.Join(outside, "sub"), err)
			}
			if fi, err := os.Stat(outside); err != nil {
				t.Errorf("os.Stat(%q) = _, %v, want _, nil", outside, err)
			} else if fi.Mode().Perm() != 0o700 {
				t.Errorf("os.Stat(%q).Mode() = %v, want 0700", outside, fi.Mode().Perm())
			}
		})
	}
}

// A symlink that stays inside the destination keeps working.
func TestExtractDirSymlinkWithinRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	archive := archiveOf(t, "hello",
		&tar.Header{Name: "link/sub/", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "link/sub/a.txt", Typeflag: tar.TypeReg, Mode: 0o644},
	)
	if err := ExtractDir(archive, dir, nil); err != nil {
		t.Fatalf("ExtractDir() = %v, want nil", err)
	}

	f := filepath.Join(dir, "real", "sub", "a.txt")
	if b, err := os.ReadFile(f); err != nil || string(b) != "hello" {
		t.Errorf("os.ReadFile(%q) = %q, %v, want %q, nil", f, b, err, "hello")
	}
}
