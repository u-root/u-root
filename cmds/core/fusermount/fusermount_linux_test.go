// Copyright 2018-2019 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/hugelgupf/vmtest/guest"
	"github.com/u-root/u-root/pkg/testutil"
	"golang.org/x/sys/unix"
)

func TestArgs(t *testing.T) {
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skipf("Skipping:%v", err)
	}
	tmpDir := t.TempDir()
	tdir := filepath.Join(tmpDir, "a/b/c")
	if err := os.MkdirAll(tdir, 0o777); err != nil {
		t.Fatal(err)
	}
	ldir := filepath.Join(tmpDir, "d")
	if err := os.Symlink(tdir, ldir); err != nil {
		t.Fatal(err)
	}

	tab := []struct {
		n            string
		o            string
		e            int
		a            []string
		env          []string
		requiresRoot bool
	}{
		{n: "badargs", o: usage + "\n", e: 1, a: []string{"-zu"}, env: []string{CommFD + "=Nan"}},
		{n: "badpath", o: fmt.Sprintf("resolved path \"%s\" and mountpoint \"%s\" are not the same\n", tdir, ldir), e: 1, a: []string{ldir}, env: []string{CommFD + "=Nan"}},
		{n: "badcfd", o: "_FUSE_COMMFD: strconv.Atoi: parsing \"Nan\": invalid syntax\n", e: 1, a: []string{tdir}, env: []string{CommFD + "=Nan"}},
		{n: "badsock", o: "_FUSE_COMMFD: 5: bad file descriptor\n", e: 1, a: []string{tdir}, env: []string{CommFD + "=5"}, requiresRoot: true},
	}
	skip := len("2018/12/20 16:54:31 ")

	uid := os.Getuid()
	for _, v := range tab {
		if uid != 0 && v.requiresRoot {
			t.Skipf("test requires root, your uid is %d", uid)
		}
		t.Run(v.n, func(t *testing.T) {
			c := testutil.Command(t, v.a...)
			c.Env = append(c.Env, v.env...)
			c.Stdin = bytes.NewReader([]byte(v.n))
			o, err := c.CombinedOutput()
			// log.Fatal exits differently on circleci and real life
			// Even an explicit os.Exit(1) returns with a 2. WTF?
			if err := testutil.IsExitCode(err, v.e); err != nil {
				t.Logf("Exit codes don't match but we'll ignore that for now")
			}
			if v.e != 0 && err == nil {
				t.Fatalf("Want error, got nil")
			}
			if v.e == 0 && err != nil {
				t.Fatalf("Want no error, got %v", err)
			}
			if len(o) < skip {
				t.Fatalf("Fusermount %v %v: want '%v', got '%v'", v.n, v.a, v.o, o)
			}
			out := string(o[len("2018/12/20 16:54:31 "):])
			// if out != v.o {
			if !strings.Contains(out, v.o) {
				t.Fatalf("Fusermount %v %v: want at least'%v', got '%v'", v.n, v.a, v.o, out)
			}
		})
	}
}

func TestMountPointOKNeedsWriteAccess(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may mount on any directory")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	// MountPointOK changes into the mountpoint.
	t.Chdir(dir)

	if err := MountPointOK(ro); err == nil {
		t.Errorf("MountPointOK(%q) = nil, want error for a directory the user cannot write", ro)
	}
	if err := MountPointOK(dir); err != nil {
		t.Errorf("MountPointOK(%q) = %v, want nil", dir, err)
	}
}

func TestOwnedFUSEMount(t *testing.T) {
	const mountinfo = `21 26 0:20 / /sys rw,nosuid,nodev,noexec,relatime shared:7 - sysfs sysfs rw
30 26 0:27 / /tmp rw,nosuid,nodev shared:11 - tmpfs tmpfs rw,inode64,user_id=1000
40 26 0:41 / /mnt/fuse rw,nosuid,nodev,relatime - fuse /dev/fuse rw,user_id=1000,group_id=1000
41 26 0:42 / /mnt/other rw,nosuid,nodev,relatime - fuse.sshfs sshfs rw,user_id=1001,group_id=1001
42 26 0:43 / /mnt/blk rw,relatime - fuseblk /dev/sdb rw,user_id=1000
43 26 0:44 / /mnt/under rw,nosuid,nodev,relatime - fuse /dev/fuse rw,user_id=1000,group_id=1000
44 43 0:45 / /mnt/under rw,relatime - tmpfs tmpfs rw
45 26 0:46 / /mnt/over rw,relatime - tmpfs tmpfs rw
46 45 0:47 / /mnt/over rw,nosuid,nodev,relatime - fuse /dev/fuse rw,user_id=1000,group_id=1000
`
	tab := []struct {
		n    string
		mnt  string
		uid  int
		want bool
	}{
		{n: "own fuse mount", mnt: "/mnt/fuse", uid: 1000, want: true},
		{n: "own fuse.sshfs mount", mnt: "/mnt/other", uid: 1001, want: true},
		{n: "own fuseblk mount", mnt: "/mnt/blk", uid: 1000, want: true},
		{n: "fuse mount of another user", mnt: "/mnt/other", uid: 1000, want: false},
		{n: "not a fuse mount", mnt: "/tmp", uid: 1000, want: false},
		{n: "not a mountpoint", mnt: "/mnt", uid: 1000, want: false},
		{n: "own fuse mount covered by a foreign mount", mnt: "/mnt/under", uid: 1000, want: false},
		{n: "own fuse mount covering a foreign mount", mnt: "/mnt/over", uid: 1000, want: true},
	}

	for _, v := range tab {
		t.Run(v.n, func(t *testing.T) {
			if got := ownedFUSEMount(strings.NewReader(mountinfo), v.mnt, v.uid); got != v.want {
				t.Errorf("ownedFUSEMount(%q, %d) = %v, want %v", v.mnt, v.uid, got, v.want)
			}
		})
	}
}

func TestUmountRefusesForeignMount(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may unmount any filesystem")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	// filepath.Join would clean the ".." away, so build the second path by
	// hand: it leaves dir through a symlink and comes back, which only
	// matches sub once the symlinks are resolved.
	for _, n := range []string{sub, dir + "/link/../" + filepath.Base(dir) + "/sub"} {
		err := umount(n, false)
		// unix.Unmount returns EPERM for a non-root caller whatever the
		// path, so errNotOwned is what shows the check did the refusing.
		if !errors.Is(err, errNotOwned) {
			t.Errorf("umount(%q) = %v, want %v", n, err, errNotOwned)
		}
		if !errors.Is(err, os.ErrPermission) {
			t.Errorf("umount(%q) = %v, want %v", n, err, os.ErrPermission)
		}
		// The path checked has to be the one unix.Unmount would act on.
		if err != nil && !strings.Contains(err.Error(), sub) {
			t.Errorf("umount(%q) = %v, want an error naming %q", n, err, sub)
		}
	}
}

func TestMount(t *testing.T) {
	guest.SkipIfNotInVM(t)

	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skipf("Skipping:%v", err)
	}
	// Get a socketpair to talk on, then spawn the kid
	fds, err := unix.Socketpair(syscall.AF_FILE, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fds are %v", fds)

	writeFile := os.NewFile(uintptr(fds[0]), "fusermount-child-writes")
	defer writeFile.Close()

	readFile := os.NewFile(uintptr(fds[1]), "fusermount-parent-reads")
	defer readFile.Close()

	tmpDir := t.TempDir()

	fc, err := net.FileConn(readFile)
	if err != nil {
		t.Fatalf("FileConn from fusermount socket: %v", err)
	}
	defer fc.Close()

	uc, ok := fc.(*net.UnixConn)
	if !ok {
		t.Fatalf("unexpected FileConn type; expected UnixConn, got %T", fc)
	}

	c := testutil.Command(t, "-v", tmpDir)
	c.Env = append(c.Env, fmt.Sprintf("_FUSE_COMMFD=%d", fds[0]))
	c.ExtraFiles = []*os.File{writeFile}
	go func() {
		o, err := c.CombinedOutput()
		t.Logf("Running %v: %q,%v", c, string(o), err)
	}()

	buf := make([]byte, 32) // expect 1 byte
	oob := make([]byte, 32) // expect 24 bytes
	_, oobn, _, _, err := uc.ReadMsgUnix(buf, oob)
	if err != nil {
		t.Fatalf("uc.ReadMsgUnix: got %v, want nil", err)
	}
	t.Logf("ReadMsgUnix returns oobn %v, err %v", oobn, err)
	scms, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		t.Fatalf("syscall.ParseSocketControlMessage(%v): got %v, want nil", oob[:oobn], err)
	}
	t.Logf("syscall.ParseSocketControlMessage(%v): returns %v", oob[:oobn], scms)
	if len(scms) != 1 {
		t.Fatalf("expected 1 SocketControlMessage; got scms = %#v", scms)
	}
	scm := scms[0]
	gotFds, err := syscall.ParseUnixRights(&scm)
	if err != nil {
		t.Fatalf("syscall.ParseUnixRights: %v", err)
	}
	if len(gotFds) != 1 {
		t.Fatalf("wanted 1 fd; got %#v", gotFds)
	}
	f := os.NewFile(uintptr(gotFds[0]), "/dev/fuse")
	t.Logf("file to fuse is %v", f)
	// Now every good program should unmount.
	c = testutil.Command(t, "-v", "-u", tmpDir)
	o, err := c.CombinedOutput()
	t.Logf("Running fuse: %v,%v", string(o), err)
	if err != nil {
		t.Fatal(err)
	}
}

func TestMain(m *testing.M) {
	testutil.Run(m, main)
}
