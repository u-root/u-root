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

func TestRunCommandsHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	defer os.Exit(0)

	var input []byte
	if os.Getenv("GO_HELPER_SKIP_STDIN") != "1" {
		var err error
		input, err = io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read stdin: %v\n", err)
			os.Exit(1)
		}
	}
	fmt.Fprintf(os.Stdout, "HELPER_STDOUT:%s\n", input)
	fmt.Fprintf(os.Stderr, "HELPER_STDERR:%s\n", input)
}

func TestRunCommandsPreservesStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() failed: %v", err)
	}
	stubOpen := func([]string) ([]*os.File, error) { return nil, nil }

	tests := []struct {
		name           string
		useCommand     bool
		multiTTYNames  []string
		customStdin    bool
		customStdout   bool
		customStderr   bool
		skipStdin      bool
		stdinPayload   string
		wantStdout     string
		wantStderr     string
		wantDefaultIn  bool
		wantDefaultOut bool
		wantDefaultErr bool
	}{
		{
			name:         "Preserves caller stdio and tee writers without multi-TTY",
			useCommand:   true,
			customStdin:  true,
			customStdout: true,
			customStderr: true,
			stdinPayload: "boot-msg",
			wantStdout:   "HELPER_STDOUT:boot-msg\n",
			wantStderr:   "HELPER_STDERR:boot-msg\n",
		},
		{
			name:          "Preserves caller stdio and tee writers on multi-TTY fallback",
			useCommand:    true,
			multiTTYNames: []string{"nonexistent-tty0", "nonexistent-tty1"},
			customStdin:   true,
			customStdout:  true,
			customStderr:  true,
			stdinPayload:  "fallback-msg",
			wantStdout:    "HELPER_STDOUT:fallback-msg\n",
			wantStderr:    "HELPER_STDERR:fallback-msg\n",
		},
		{
			name:           "Defaults nil streams without multi-TTY",
			skipStdin:      true,
			wantDefaultIn:  true,
			wantDefaultOut: true,
			wantDefaultErr: true,
		},
		{
			name:           "Defaults nil streams on multi-TTY fallback",
			multiTTYNames:  []string{"nonexistent-tty0", "nonexistent-tty1"},
			skipStdin:      true,
			wantDefaultIn:  true,
			wantDefaultOut: true,
			wantDefaultErr: true,
		},
		{
			name:           "Preserves non-nil stdout while defaulting nil stdin and stderr",
			customStdout:   true,
			skipStdin:      true,
			wantStdout:     "HELPER_STDOUT:\n",
			wantDefaultIn:  true,
			wantDefaultErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var outBuf, teeOut, errBuf, teeErr lockedBuffer
			var stdin io.Reader
			var stdout, stderr io.Writer

			if tt.customStdin {
				stdin = strings.NewReader(tt.stdinPayload)
			}
			if tt.customStdout {
				stdout = io.MultiWriter(&outBuf, &teeOut)
			}
			if tt.customStderr {
				stderr = io.MultiWriter(&errBuf, &teeErr)
			}

			var cmd *exec.Cmd
			if tt.useCommand {
				mods := []CommandModifier{
					WithTTYControl(false),
					WithArguments("-test.run=^TestRunCommandsHelperProcess$"),
					WithMultiTTY(len(tt.multiTTYNames) > 0, stubOpen, tt.multiTTYNames),
				}
				if tt.customStdin {
					mods = append(mods, WithStdin(stdin))
				}
				if tt.customStdout {
					mods = append(mods, WithStdout(stdout))
				}
				if tt.customStderr {
					mods = append(mods, WithStderr(stderr))
				}
				cmd = Command(exe, mods...)
			} else {
				cmd = &exec.Cmd{
					Path:   exe,
					Args:   []string{exe, "-test.run=^TestRunCommandsHelperProcess$"},
					Stdin:  stdin,
					Stdout: stdout,
					Stderr: stderr,
				}
				for i, name := range tt.multiTTYNames {
					cmd.Env = append(cmd.Env, fmt.Sprintf("tty%d=/dev/%s", i, name))
				}
			}

			cmd.Env = append(cmd.Env, os.Environ()...)
			cmd.Env = append(cmd.Env, "GO_WANT_HELPER_PROCESS=1")
			if tt.skipStdin {
				cmd.Env = append(cmd.Env, "GO_HELPER_SKIP_STDIN=1")
			}

			gotCount := RunCommands(t.Logf, cmd)
			if gotCount != 1 {
				t.Fatalf("RunCommands() = %d, want 1", gotCount)
			}

			if tt.wantDefaultIn && cmd.Stdin != os.Stdin {
				t.Errorf("cmd.Stdin = %v, want os.Stdin", cmd.Stdin)
			}
			if tt.customStdin && cmd.Stdin != stdin {
				t.Errorf("cmd.Stdin was overwritten: got %v, want %v", cmd.Stdin, stdin)
			}
			if tt.wantDefaultOut && cmd.Stdout != os.Stdout {
				t.Errorf("cmd.Stdout = %v, want os.Stdout", cmd.Stdout)
			}
			if tt.customStdout {
				if cmd.Stdout == os.Stdout {
					t.Errorf("cmd.Stdout was overwritten with os.Stdout")
				}
				waitForBuffer(t, &outBuf, tt.wantStdout)
				waitForBuffer(t, &teeOut, tt.wantStdout)
			}
			if tt.wantDefaultErr && cmd.Stderr != os.Stderr {
				t.Errorf("cmd.Stderr = %v, want os.Stderr", cmd.Stderr)
			}
			if tt.customStderr {
				if cmd.Stderr == os.Stderr {
					t.Errorf("cmd.Stderr was overwritten with os.Stderr")
				}
				waitForBuffer(t, &errBuf, tt.wantStderr)
				waitForBuffer(t, &teeErr, tt.wantStderr)
			}
		})
	}
}
