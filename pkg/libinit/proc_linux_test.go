// Copyright 2014-2019 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package libinit

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestWithTTYControl(t *testing.T) {
	tests := []struct {
		name string
		ctty bool
		want *unix.SysProcAttr
	}{
		{
			name: "Set controlling TTY",
			ctty: true,
			want: &unix.SysProcAttr{
				Setctty: true,
				Setsid:  true,
			},
		},
		{
			name: "Do not set controlling TTY",
			ctty: false,
			want: &unix.SysProcAttr{
				Setctty: false,
				Setsid:  false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &exec.Cmd{}
			modifier := WithTTYControl(tt.ctty)
			modifier(cmd)
			if got := cmd.SysProcAttr; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWithCloneFlags(t *testing.T) {
	tests := []struct {
		name  string
		flags uintptr
		want  *unix.SysProcAttr
	}{
		{
			name:  "Set clone flags",
			flags: unix.CLONE_NEWNS,
			want: &unix.SysProcAttr{
				Cloneflags: unix.CLONE_NEWNS,
			},
		},
		{
			name:  "No clone flags",
			flags: 0,
			want: &unix.SysProcAttr{
				Cloneflags: 0,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &exec.Cmd{}
			modifier := WithCloneFlags(tt.flags)
			modifier(cmd)
			if got := cmd.SysProcAttr; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWithMultiTTY(t *testing.T) {
	// openFn is part of the modifier signature but is no longer consulted by
	// WithMultiTTY: TTY names are stashed in the command environment and the
	// devices are opened later, in RunCommands. A stub keeps the call valid.
	stubOpen := func([]string) ([]*os.File, error) { return nil, nil }

	tests := []struct {
		name     string
		mtty     bool
		ttyNames []string
		wantEnv  []string
	}{
		{
			name:     "MultiTTY enabled with no TTY names",
			mtty:     true,
			ttyNames: nil,
			wantEnv:  nil,
		},
		{
			name:     "MultiTTY enabled with single TTY",
			mtty:     true,
			ttyNames: []string{"tty1"},
			wantEnv:  []string{"tty0=/dev/tty1"},
		},
		{
			name:     "MultiTTY enabled with multiple TTYs",
			mtty:     true,
			ttyNames: []string{"tty1", "tty2"},
			wantEnv:  []string{"tty0=/dev/tty1", "tty1=/dev/tty2"},
		},
		{
			name:     "MultiTTY disabled",
			mtty:     false,
			ttyNames: []string{"tty1"},
			wantEnv:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command("echo", "test")
			cmd.Env = nil
			modifier := WithMultiTTY(tt.mtty, stubOpen, tt.ttyNames)
			modifier(cmd)

			if !reflect.DeepEqual(cmd.Env, tt.wantEnv) {
				t.Errorf("cmd.Env = %v, want %v", cmd.Env, tt.wantEnv)
			}

			// WithMultiTTY must not touch the command's I/O streams; the PTY
			// multiplexing wiring happens later, in RunCommands.
			if cmd.Stdout != nil || cmd.Stderr != nil || cmd.Stdin != nil {
				t.Errorf("expected I/O streams to be untouched, got stdin=%v stdout=%v stderr=%v", cmd.Stdin, cmd.Stdout, cmd.Stderr)
			}
		})
	}
}

// lockedBuffer is a concurrency-safe bytes.Buffer for RunCommands tests:
// Linux RunCommands reaps via unix.Wait4 instead of cmd.Wait, so exec.Cmd's
// pipe-copy goroutines may still be draining into Stdout/Stderr after
// RunCommands returns.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForBuffer(t *testing.T, buf *lockedBuffer, wantSubstr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), wantSubstr) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("buffer = %q, want substring %q", buf.String(), wantSubstr)
}

func TestDefaultStdio(t *testing.T) {
	customIn := strings.NewReader("in")
	customOut := &bytes.Buffer{}
	customErr := &bytes.Buffer{}

	tests := []struct {
		name       string
		stdin      io.Reader
		stdout     io.Writer
		stderr     io.Writer
		wantStdin  io.Reader
		wantStdout io.Writer
		wantStderr io.Writer
	}{
		{
			name:       "All nil defaults to os streams",
			wantStdin:  os.Stdin,
			wantStdout: os.Stdout,
			wantStderr: os.Stderr,
		},
		{
			name:       "Partial override preserves non-nil stdout",
			stdout:     customOut,
			wantStdin:  os.Stdin,
			wantStdout: customOut,
			wantStderr: os.Stderr,
		},
		{
			name:       "All custom streams preserved",
			stdin:      customIn,
			stdout:     customOut,
			stderr:     customErr,
			wantStdin:  customIn,
			wantStdout: customOut,
			wantStderr: customErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &exec.Cmd{
				Stdin:  tt.stdin,
				Stdout: tt.stdout,
				Stderr: tt.stderr,
			}
			defaultStdio(cmd)
			if cmd.Stdin != tt.wantStdin {
				t.Errorf("cmd.Stdin = %v, want %v", cmd.Stdin, tt.wantStdin)
			}
			if cmd.Stdout != tt.wantStdout {
				t.Errorf("cmd.Stdout = %v, want %v", cmd.Stdout, tt.wantStdout)
			}
			if cmd.Stderr != tt.wantStderr {
				t.Errorf("cmd.Stderr = %v, want %v", cmd.Stderr, tt.wantStderr)
			}
		})
	}
}

func TestRunCommandsHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	defer os.Exit(0)

	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read stdin: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stdout, "HELPER_STDOUT:%s\n", input)
	fmt.Fprintf(os.Stderr, "HELPER_STDERR:%s\n", input)
}

func TestRunCommandsPreservesStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() failed: %v", err)
	}

	tests := []struct {
		name          string
		multiTTYNames []string
		stdinPayload  string
	}{
		{
			name:         "Without multi-TTY",
			stdinPayload: "boot-msg",
		},
		{
			name:          "Multi-TTY fallback",
			multiTTYNames: []string{"nonexistent-tty0", "nonexistent-tty1"},
			stdinPayload:  "fallback-msg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdin := strings.NewReader(tt.stdinPayload)
			stdout := &lockedBuffer{}
			stderr := &lockedBuffer{}

			cmd := Command(exe,
				WithTTYControl(false),
				WithArguments("-test.run=^TestRunCommandsHelperProcess$"),
				WithMultiTTY(len(tt.multiTTYNames) > 0, nil, tt.multiTTYNames),
				WithStdin(stdin),
				WithStdout(stdout),
				WithStderr(stderr),
			)
			cmd.Env = append(cmd.Env, os.Environ()...)
			cmd.Env = append(cmd.Env, "GO_WANT_HELPER_PROCESS=1")

			if gotCount := RunCommands(t.Logf, cmd); gotCount != 1 {
				t.Fatalf("RunCommands() = %d, want 1", gotCount)
			}
			if cmd.Stdin != stdin {
				t.Errorf("cmd.Stdin = %v, want %v", cmd.Stdin, stdin)
			}
			if cmd.Stdout != stdout {
				t.Errorf("cmd.Stdout = %v, want %v", cmd.Stdout, stdout)
			}
			if cmd.Stderr != stderr {
				t.Errorf("cmd.Stderr = %v, want %v", cmd.Stderr, stderr)
			}

			waitForBuffer(t, stdout, "HELPER_STDOUT:"+tt.stdinPayload+"\n")
			waitForBuffer(t, stderr, "HELPER_STDERR:"+tt.stdinPayload+"\n")
		})
	}
}
