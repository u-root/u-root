// Copyright 2018-2021 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package uzip

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestFromZip(t *testing.T) {
	tmpDir := t.TempDir()

	f := filepath.Join(tmpDir, "test.zip")
	if err := ToZip("testdata/testFolder", f, ""); err != nil {
		t.Fatalf(`ToZip("testdata/testFolder", %q, "") = %q, not nil`, f, err)
	}

	z, err := os.ReadFile(f)
	if err != nil {
		t.Fatalf(`os.ReadFile(%q) = %q, not nil`, f, err)
	}
	if len(z) == 0 {
		t.Errorf("len(z) = 0 , want > 0")
	}
	if len(z) < 1 {
		t.Errorf(`len(z) < 1, not > 0`)
	}

	out := filepath.Join(tmpDir, "unziped")
	if err := os.MkdirAll(out, os.ModePerm); err != nil {
		t.Fatalf(`os.MkdirAll(%q, %v)  = %q, not nil`, out, os.ModePerm, err)
	}

	if err := FromZip(f, out); err != nil {
		t.Fatalf(`FromZip(%q, %q) = %q, not nil`, f, out, err)
	}

	f1 := filepath.Join(out, "file1")
	f2 := filepath.Join(out, "file2")
	f3 := filepath.Join(out, "subFolder", "file3")
	f4 := filepath.Join(out, "subFolder", "file4")

	f1Expected, err := os.ReadFile("testdata/testFolder/file1")
	if err != nil {
		t.Fatalf(`os.ReadFile("testdata/testFolder/file1") = _, %q, not _, nil`, err)
	}
	f2Expected, err := os.ReadFile("testdata/testFolder/file2")
	if err != nil {
		t.Fatalf(`os.ReadFile("testdata/testFolder/file2") = _, %q, not _, nil`, err)
	}
	f3Expected, err := os.ReadFile("testdata/testFolder/subFolder/file3")
	if err != nil {
		t.Fatalf(`os.ReadFile("testdata/testFolder/subFolder/file3") = _, %q, not _, nil`, err)
	}
	f4Expected, err := os.ReadFile("testdata/testFolder/subFolder/file4")
	if err != nil {
		t.Fatalf(`os.ReadFile("testdata/testFolder/subFolder/file4") = _, %q, not _, nil`, err)
	}

	var x []byte

	x, err = os.ReadFile(f1)
	if err != nil {
		t.Errorf("ioutil.ReadFile(%q) = %q, not nil", f1, err)
	}
	if !bytes.Equal(x, f1Expected) {
		t.Logf("\nGot:\t %v\nWant:\t %v", x[:30], f1Expected[:30])
		t.Errorf("file %q and file %q are not equal", f1, "testdata/testFolder/file1")
	}
	x, err = os.ReadFile(f2)
	if err != nil {
		t.Errorf("ioutil.ReadFile(%q) = %q, not nil", f2, err)
	}
	if !bytes.Equal(x, f2Expected) {
		t.Logf("\nGot:\t %v\nWant:\t %v", x[:30], f2Expected[:30])
		t.Errorf("file %q and file %q are not equal", f2, "testdata/testFolder/file2")
	}

	x, err = os.ReadFile(f3)
	if err != nil {
		t.Errorf("ioutil.ReadFile(%q) = %q, not nil", f3, err)
	}
	if !bytes.Equal(x, f3Expected) {
		t.Logf("\nGot:\t %v\nWant:\t %v", x[:30], f3Expected[:30])
		t.Errorf("file %q and file %q are not equal", f3, "testdata/testFolder/file3")
	}

	x, err = os.ReadFile(f4)
	if err != nil {
		t.Errorf("ioutil.ReadFile(%q) = %q, not nil", f4, err)
	}
	if !bytes.Equal(x, f4Expected) {
		t.Logf("\nGot:\t %v\nWant:\t %v", x[:30], f4Expected[:30])
		t.Errorf("file %q and file %q are not equal\n", f4, "testdata/testFolder/file4")
	}
}

func TestFromZipNoValidFile(t *testing.T) {
	f, err := os.CreateTemp("", "testfile-")
	if err != nil {
		t.Errorf(`ioutil.TempFile("", "testfile-") = %q, not nil`, err)
	}
	defer f.Close()
	if err := FromZip(f.Name(), "someDir"); err == nil {
		t.Errorf(`FromZip(f.Name(), "someDir") = %q, not nil`, err)
	}
}

func TestAppendZip(t *testing.T) {
	_, err := os.Create("appendTest.zip")
	if err != nil {
		t.Errorf(`os.Create("appendTest.zip") = %q, not nil`, err)
	}
	defer os.Remove("appendTest.zip")

	if err := AppendZip("testdata/testFolder", "appendTest.zip", "Test append zip"); err != nil {
		t.Errorf(`AppendZip("testdata/testFolder", "appendTest.zip", "Test append zip") = %q, not nil`, err)
	}
}

func TestAppendZipNoDir1(t *testing.T) {
	if err := AppendZip("doesNotExist", "alsoNotExist", "Whythough"); err == nil {
		t.Errorf(`AppendZip("doesNotExist", "alsoNotExist", "Whythough") = %q, not nil`, err)
	}
}

func TestAppendZipNoDir2(t *testing.T) {
	f, err := os.CreateTemp("", "testfile")
	if err != nil {
		t.Errorf(`ioutil.TempFile("", "testfile") = _, %q, not _, nil`, err)
	}
	defer f.Close()
	if err := AppendZip(f.Name(), f.Name(), "no comment"); err == nil {
		t.Errorf(`AppendZip(f.Name(), f.Name(), "no comment") = %q, not nil`, err)
	}
}

func TestComment(t *testing.T) {
	comment, err := Comment("test.zip")
	if err != nil {
		t.Errorf(`Comment("test.zip") = %q, not nil`, err)
	}
	fmt.Println(comment)
}

func TestToZip(t *testing.T) {
	if err := ToZip(".", "testfile.zip", "test comment"); err != nil {
		t.Errorf(`ToZip(".", "testfile.zip", "test comment") = %q, not nil`, err)
	}
	defer os.Remove("testfile.zip")
}

func TestToZipInvalidDir(t *testing.T) {
	f, err := os.CreateTemp("", "testfile-")
	if err != nil {
		t.Errorf(`ioutil.TempFile("", "testfile-") = %q, not nil`, err)
	}
	defer f.Close()
	if err := ToZip(f.Name(), "invalid", "no need"); err == nil {
		t.Errorf(`ToZip(f.Name(), "invalid", "no need") = %q, not nil`, err)
	}
}

// The mode in a zip entry is chosen by whoever wrote the archive, and
// os.MkdirAll and os.OpenFile map os.ModeSetuid, os.ModeSetgid and
// os.ModeSticky onto S_ISUID, S_ISGID and S_ISVTX.
func TestFromZipIgnoresSetuidMode(t *testing.T) {
	tmpDir := t.TempDir()
	f := filepath.Join(tmpDir, "setuid.zip")

	archive, err := os.Create(f)
	if err != nil {
		t.Fatalf("os.Create(%q) = _, %v, not _, nil", f, err)
	}
	z := zip.NewWriter(archive)

	dir := &zip.FileHeader{Name: "subFolder/"}
	dir.SetMode(os.ModeDir | os.ModeSetgid | 0o755)
	if _, err := z.CreateHeader(dir); err != nil {
		t.Fatalf("z.CreateHeader(%q) = _, %v, not _, nil", dir.Name, err)
	}

	file := &zip.FileHeader{Name: "subFolder/file1", Method: zip.Deflate}
	file.SetMode(os.ModeSetuid | os.ModeSticky | 0o755)
	w, err := z.CreateHeader(file)
	if err != nil {
		t.Fatalf("z.CreateHeader(%q) = _, %v, not _, nil", file.Name, err)
	}
	if _, err := w.Write([]byte("payload")); err != nil {
		t.Fatalf("w.Write() = _, %v, not _, nil", err)
	}
	if err := z.Close(); err != nil {
		t.Fatalf("z.Close() = %v, not nil", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("archive.Close() = %v, not nil", err)
	}

	out := filepath.Join(tmpDir, "unziped")
	if err := FromZip(f, out); err != nil {
		t.Fatalf("FromZip(%q, %q) = %v, not nil", f, out, err)
	}

	for _, name := range []string{"subFolder", filepath.Join("subFolder", "file1")} {
		p := filepath.Join(out, name)
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("os.Stat(%q) = _, %v, not _, nil", p, err)
		}
		if got := fi.Mode() &^ (os.ModePerm | os.ModeDir); got != 0 {
			t.Errorf("os.Stat(%q).Mode() = %v, want permission bits only", p, fi.Mode())
		}
	}
}
