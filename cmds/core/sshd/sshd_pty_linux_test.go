// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build (!tinygo || tinygo.enable) && linux

package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/u-root/u-root/pkg/pty"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

// recordingChannel is an ssh.Channel that records the output written to it
// and what had been written when the exit status was sent.
type recordingChannel struct {
	mu           sync.Mutex
	output       bytes.Buffer
	exitSent     bool
	outputAtExit string
}

var _ ssh.Channel = (*recordingChannel)(nil)

func (c *recordingChannel) Read([]byte) (int, error) { return 0, io.EOF }

func (c *recordingChannel) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.output.Write(b)
}

func (c *recordingChannel) Close() error      { return nil }
func (c *recordingChannel) CloseWrite() error { return nil }

func (c *recordingChannel) SendRequest(name string, _ bool, _ []byte) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if name == "exit-status" {
		c.exitSent = true
		c.outputAtExit = c.output.String()
	}
	return true, nil
}

func (c *recordingChannel) Stderr() io.ReadWriter { return c }

// newTestPty opens a pty pair without the controlling terminal pty.New needs.
func newTestPty(t *testing.T) *pty.Pty {
	t.Helper()
	ptm, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { ptm.Close() })
	if err := unix.IoctlSetPointerInt(int(ptm.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlocking the pts: %v", err)
	}
	n, err := unix.IoctlGetInt(int(ptm.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("getting the pts number: %v", err)
	}
	pts, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("opening the pts: %v", err)
	}
	return &pty.Pty{Ptm: ptm, Pts: pts}
}

// newTestClient returns the client side of a connection served by session.
func newTestClient(t *testing.T) ssh.Conn {
	t.Helper()
	pemBytes, err := os.ReadFile("testdata/id_rsa")
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(key)

	ln, err := listen("unix", "", filepath.Join(t.TempDir(), "sshd.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	clientEnd, err := net.Dial("unix", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	serverEnd, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, chans, reqs, err := ssh.NewServerConn(serverEnd, config)
		if err != nil {
			t.Errorf("server handshake: %v", err)
			return
		}
		go ssh.DiscardRequests(reqs)
		session(chans)
	}()
	conn, _, _, err := ssh.NewClientConn(clientEnd, "", &ssh.ClientConfig{HostKeyCallback: ssh.FixedHostKey(key.PublicKey())})
	if err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// execOutput runs command in a new channel on conn, with a pty if asked.
func execOutput(t *testing.T, conn ssh.Conn, command string, withPty bool) string {
	t.Helper()
	ch, reqs, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatalf("opening a session: %v", err)
	}
	go ssh.DiscardRequests(reqs)
	if withPty {
		ok, err := ch.SendRequest("pty-req", true, ssh.Marshal(ptyReq{TERM: "xterm", Row: 24, Col: 80}))
		if err != nil {
			t.Fatalf("requesting a pty: %v", err)
		}
		if !ok {
			t.Skip("sshd could not allocate a pty; it needs a controlling terminal")
		}
	}
	if _, err := ch.SendRequest("exec", false, ssh.Marshal(execReq{Command: command})); err != nil {
		t.Fatalf("running %q: %v", command, err)
	}
	ch.CloseWrite()
	out, err := io.ReadAll(ch)
	if err != nil {
		t.Fatalf("reading the output of %q: %v", command, err)
	}
	return string(out)
}

func TestSessionAfterPtySessionRunsWithoutPty(t *testing.T) {
	t.Setenv("TERM", os.Getenv("TERM"))
	defer func(old string) { shell = old }(shell)
	shell = "echo"
	conn := newTestClient(t)

	if out := execOutput(t, conn, "first", true); !strings.Contains(out, "first") {
		t.Fatalf("pty session output = %q, want it to contain %q", out, "first")
	}

	if out := execOutput(t, conn, "second", false); out != "-c second\n" {
		t.Errorf("session after a pty session output = %q, want %q", out, "-c second\n")
	}
}

func TestRunCommandPtyRelaysOutputBeforeExitStatus(t *testing.T) {
	const lines = 20000
	c := &recordingChannel{}

	if err := runCommand(c, newTestPty(t), "seq", "1", strconv.Itoa(lines)); err != nil {
		t.Fatalf("runCommand: %v", err)
	}

	if !c.exitSent {
		t.Fatal("no exit-status was sent")
	}
	got := strings.Fields(c.outputAtExit)
	if len(got) != lines || got[lines-1] != strconv.Itoa(lines) {
		t.Errorf("output before exit-status has %d of %d lines", len(got), lines)
	}
}

func TestRunCommandPtyDoesNotWaitForABackgroundJob(t *testing.T) {
	p := newTestPty(t)
	// A job left behind by the command would hold the pts open like this.
	job := exec.Command("sleep", "30")
	job.Stdin, job.Stdout, job.Stderr = p.Pts, p.Pts, p.Pts
	if err := job.Start(); err != nil {
		t.Fatalf("starting the background job: %v", err)
	}
	t.Cleanup(func() {
		job.Process.Kill()
		job.Wait()
	})
	c := &recordingChannel{}
	start := time.Now()

	if err := runCommand(c, p, "echo", "started"); err != nil {
		t.Fatalf("runCommand: %v", err)
	}

	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("runCommand took %v with a background job holding the pty", elapsed)
	}
	if !strings.Contains(c.outputAtExit, "started") {
		t.Errorf("output before exit-status = %q, want it to contain %q", c.outputAtExit, "started")
	}
}
