// Copyright 2024 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build (!tinygo || tinygo.enable) && !windows

package main

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestParseParmams(t *testing.T) {
	params := parseParams()
	if params.debug {
		t.Error("expected default debug to be false, got true")
	}
	if params.keys != "authorized_keys" {
		t.Errorf("expected default keys to be authorized_keys, got %q", params.keys)
	}
	if params.privkey != "id_rsa" {
		t.Errorf("expected default privatekey to be id_rsa, got %q", params.privkey)
	}
	if params.net != "tcp" {
		t.Errorf("expected default net to be tcp, got %q", params.net)
	}
	if params.ip != "0.0.0.0" {
		t.Errorf("expected default ip to be 0.0.0.0, got %q", params.ip)
	}
	if params.port != "2022" {
		t.Errorf("expected default port to be 2022, got %q", params.port)
	}
}

func TestListen(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "sshd.sock")

	for _, tc := range []struct {
		name     string
		network  string
		ip       string
		port     string
		wantNet  string
		wantAddr string
		wantErr  bool
	}{
		{
			name:    "tcp listener",
			network: "tcp",
			ip:      "127.0.0.1",
			port:    "0",
			wantNet: "tcp",
		},
		{
			name:    "empty network defaults to tcp",
			network: "",
			ip:      "127.0.0.1",
			port:    "0",
			wantNet: "tcp",
		},
		{
			name:     "unix socket listener",
			network:  "unix",
			ip:       "ignored",
			port:     sockPath,
			wantNet:  "unix",
			wantAddr: sockPath,
		},
		{
			name:    "vsock invalid non-numeric port",
			network: "vsock",
			port:    "not-a-port",
			wantErr: true,
		},
		{
			name:    "vsock port exceeding 32 bits",
			network: "vsock",
			port:    "4294967296",
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := listen(tc.network, tc.ip, tc.port)
			if ln != nil {
				defer ln.Close()
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("listen(%q, %q, %q) err = %v, wantErr %v", tc.network, tc.ip, tc.port, err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if got := ln.Addr().Network(); got != tc.wantNet {
				t.Errorf("listener network = %q, want %q", got, tc.wantNet)
			}
			if tc.wantAddr != "" && ln.Addr().String() != tc.wantAddr {
				t.Errorf("listener address = %q, want %q", ln.Addr().String(), tc.wantAddr)
			}
		})
	}
}

func TestConfigErrors(t *testing.T) {
	t.Run("authorized_keys file does not exist", func(t *testing.T) {
		cmd := command(params{
			keys: "filenotexist",
		})

		err := cmd.run()
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %v, got %v", os.ErrNotExist, err)
		}
	})
	t.Run("authorized_keys file don't have public keys", func(t *testing.T) {
		tf, err := os.CreateTemp("", "")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(tf.Name())
		tf.WriteString("keys")

		cmd := command(params{
			keys: tf.Name(),
		})

		err = cmd.run()
		if err == nil {
			t.Errorf("expected ssh: no key found, got nil")
		}
	})
	t.Run("authorized_keys entry has options", func(t *testing.T) {
		pub, err := os.ReadFile("./testdata/id_rsa.pub")
		if err != nil {
			t.Fatal(err)
		}
		keys := filepath.Join(t.TempDir(), "authorized_keys")
		if err := os.WriteFile(keys, append([]byte(`from="10.0.0.1",command="true" `), pub...), 0o600); err != nil {
			t.Fatal(err)
		}

		cmd := command(params{
			privkey: "./testdata/id_rsa",
			keys:    keys,
			ip:      "host",
			port:    "port",
		})

		err = cmd.run()
		if err == nil || !strings.Contains(err.Error(), "options are not supported") {
			t.Errorf("expected authorized_keys options are not supported, got %v", err)
		}
	})
	t.Run("private key file does not exist", func(t *testing.T) {
		cmd := command(params{
			privkey: "filenotexist",
			keys:    "./testdata/id_rsa.pub",
		})

		err := cmd.run()
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %v, got %v", os.ErrNotExist, err)
		}
	})
	t.Run("privete key file does have private key", func(t *testing.T) {
		tf, err := os.CreateTemp("", "")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(tf.Name())
		tf.WriteString("privatekey")

		cmd := command(params{
			privkey: tf.Name(),
			keys:    "./testdata/id_rsa.pub",
		})

		err = cmd.run()
		if err == nil {
			t.Error("expected ssh: no key found, got nil")
		}
	})
	t.Run("wrong port host config", func(t *testing.T) {
		cmd := command(params{
			privkey: "./testdata/id_rsa",
			keys:    "./testdata/id_rsa.pub",
			ip:      "host",
			port:    "port",
		})

		err := cmd.run()
		if err == nil {
			t.Error("expected listen tcp: lookup tcp/port: unknown port, got nil")
		}
	})
}

func connect(t *testing.T, addr string, cfg *ssh.ClientConfig) *ssh.Client {
	t.Helper()
	var count int
	for {
		if count > 10 {
			t.Fatal("can't connect to sshd server")
		}
		clt, err := ssh.Dial("tcp", addr, cfg)

		if err == nil {
			return clt
		}

		time.Sleep(100 * time.Millisecond)
		count++
	}
}

func TestSessionRun(t *testing.T) {
	cmd := command(params{
		privkey: "./testdata/id_rsa",
		keys:    "./testdata/id_rsa.pub",
		ip:      "127.0.0.1",
		port:    "2022",
		debug:   true,
	})

	go cmd.run()

	pk, err := os.ReadFile("./testdata/id_rsa")
	if err != nil {
		t.Fatalf("can't read private key: %v", err)
	}

	signer, err := ssh.ParsePrivateKey(pk)
	if err != nil {
		t.Fatalf("can't parse private key: %v", err)
	}

	cfg := ssh.ClientConfig{
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         time.Second,
	}

	clt := connect(t, net.JoinHostPort(cmd.ip, cmd.port), &cfg)

	session, err := clt.NewSession()
	if err != nil {
		t.Fatalf("can't create session: %v", err)
	}
	defer session.Close()

	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatalf("can't pipe stdin: %v", err)
	}
	stdin.Close()

	output, err := session.StdoutPipe()
	if err != nil {
		t.Fatalf("can't pipe output: %v", err)
	}

	session.Run("echo hello u-root")

	b := make([]byte, 128)
	n, err := output.Read(b)
	if err != nil {
		t.Fatalf("can't read output: %v", err)
	}

	if string(b[:n]) != "hello u-root\n" {
		t.Errorf("expected hello u-root, got %q", string(b[:n]))
	}
}

func TestSilentClient(t *testing.T) {
	pk, err := os.ReadFile("./testdata/id_rsa")
	if err != nil {
		t.Fatalf("can't read private key: %v", err)
	}
	signer, err := ssh.ParsePrivateKey(pk)
	if err != nil {
		t.Fatalf("can't parse private key: %v", err)
	}
	cfg := ssh.ClientConfig{
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}

	// start runs sshd and returns a function that connects to it.
	start := func(t *testing.T, loginTimeout time.Duration) func() net.Conn {
		sock := filepath.Join(t.TempDir(), "sshd.sock")
		cmd := command(params{
			privkey: "./testdata/id_rsa",
			keys:    "./testdata/id_rsa.pub",
			net:     "unix",
			port:    sock,
		})
		cmd.loginTimeout = loginTimeout
		go cmd.run()

		return func() net.Conn {
			t.Helper()
			var err error
			for range 50 {
				var conn net.Conn
				if conn, err = net.Dial("unix", sock); err == nil {
					t.Cleanup(func() { conn.Close() })
					conn.SetDeadline(time.Now().Add(time.Minute))
					return conn
				}
				time.Sleep(100 * time.Millisecond)
			}
			t.Fatalf("can't connect to sshd server: %v", err)
			return nil
		}
	}
	login := func(t *testing.T, nConn net.Conn) *ssh.Client {
		t.Helper()
		conn, chans, reqs, err := ssh.NewClientConn(nConn, "", &cfg)
		if err != nil {
			t.Fatalf("can't log in: %v", err)
		}
		return ssh.NewClient(conn, chans, reqs)
	}
	waitForHangup := func(t *testing.T, conn net.Conn) {
		t.Helper()
		// The server sends its version first.
		if _, err := io.Copy(io.Discard, conn); err != nil {
			t.Errorf("silent client: got %v, want EOF", err)
		}
	}

	t.Run("others can log in", func(t *testing.T) {
		dial := start(t, time.Hour)
		dial()
		login(t, dial())
	})

	t.Run("is hung up", func(t *testing.T) {
		dial := start(t, 100*time.Millisecond)
		waitForHangup(t, dial())
	})

	t.Run("limit is only for the login", func(t *testing.T) {
		// This has to be enough for a login on a slow machine.
		dial := start(t, 10*time.Second)
		client := login(t, dial())
		waitForHangup(t, dial())

		session, err := client.NewSession()
		if err != nil {
			t.Fatalf("can't create session: %v", err)
		}
		if err := session.Close(); err != nil && !errors.Is(err, io.EOF) {
			t.Errorf("can't close session: %v", err)
		}
	})
}
