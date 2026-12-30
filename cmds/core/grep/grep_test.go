// Copyright 2016-2017 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
)

// GrepTest is a table-driven which spawns grep with a variety of options and inputs.
// We need to look at any output data, as well as exit status (errMatch) for things like the -q switch.
func TestStdinGrep(t *testing.T) {
	tests := []struct {
		input  string
		output string
		err    error
		p      params
		args   []string
	}{
		// BEWARE: the IO package seems to want this to be newline terminated.
		// If you just use hix with no newline the test will fail. Yuck.
		{
			input:  "hix\n",
			output: "hix\n",
			err:    nil,
			args:   []string{"."},
		},
		{
			input:  "hix\n",
			output: "",
			err:    nil,
			p:      params{quiet: true},
			args:   []string{"."},
		},
		{
			input:  "hix\n",
			output: "hix\n",
			err:    nil,
			p:      params{caseInsensitive: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\n",
			output: "",
			err:    errMatch,
			p:      params{caseInsensitive: true},
			args:   []string{"hox"},
		},
		{
			input:  "HiX\n",
			output: "HiX\n",
			err:    nil,
			p:      params{caseInsensitive: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\n",
			output: "1:hix\n",
			err:    nil,
			p:      params{number: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\n",
			output: "hix\n",
			err:    nil,
			p:      params{expr: "hix"},
		},
		{
			input:  "hix\n",
			output: "1\n",
			err:    nil,
			p:      params{count: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\n",
			output: "0\n",
			err:    errMatch,
			p:      params{count: true},
			args:   []string{"hox"},
		},
		{
			input:  "hix\n",
			output: "",
			err:    errMatch,
			p:      params{invert: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\n",
			output: "",
			err:    errMatch,
			p:      params{noShowMatch: true},
			args:   []string{"hox"},
		},
		{
			input:  "hix",
			output: "",
			err:    errMatch,
			p:      params{quiet: true},
			args:   []string{"hello"},
		},
		// These tests don't make a lot of sense the way we're running it, but
		// hopefully it'll make codecov shut up.
		{
			input:  "hix\n",
			output: "hix\n",
			err:    nil,
			p:      params{headers: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\n",
			output: "hix\n",
			err:    nil,
			p:      params{recursive: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\nfoo\n",
			output: "foo\n",
			err:    nil,
			p:      params{invert: true},
			args:   []string{"hix"},
		},
		{
			input:  "hix\n",
			output: "\n",
			err:    nil,
			p:      params{noShowMatch: true},
			args:   []string{"hix"},
		}, // no filename, so it just prints a newline
		{
			input:  "a: [a-z]{1,2}\n",
			output: "a: [a-z]{1,2}\n",
			err:    nil,
			p:      params{fixed: true},
			args:   []string{"{1,2}"},
		},
		{
			input:  "a: [a-Z]{1,2}\n",
			output: "a: [a-Z]{1,2}\n",
			err:    nil,
			p:      params{fixed: true, caseInsensitive: true},
			args:   []string{"[A-z]"},
		},
		{
			input:  "a\nb\nc\n",
			output: "b\n",
			err:    nil,
			p:      params{fixed: true},
			args:   []string{"b"},
		},
		{
			input:  "a\nb\nc\n",
			output: "b\n",
			err:    nil,
			p:      params{fixed: true, expr: "b"},
		},
	}

	for idx, te := range tests {
		test := te
		t.Run(fmt.Sprintf("case_%d", idx), func(t *testing.T) {
			var stdout bytes.Buffer
			rc := io.NopCloser(strings.NewReader(test.input))
			cmd := cmd{
				stdin:  rc,
				stdout: bufio.NewWriter(&stdout),
				stderr: nil,
				params: test.p,
				args:   test.args,
			}
			err := cmd.run()
			if err != test.err {
				t.Errorf("got err %v, want %v", err, test.err)
			}

			res := stdout.String()
			if res != test.output {
				t.Errorf("got out %q, want %q", res, test.output)
			}
		})
	}
}

func TestFilesGrep(t *testing.T) {
	tmpDir := t.TempDir()
	f1, err := os.CreateTemp(tmpDir, "f1")
	if err != nil {
		t.Fatal(err)
	}
	f2, err := os.CreateTemp(tmpDir, "f2")
	if err != nil {
		t.Fatal(err)
	}
	f3, err := os.CreateTemp(tmpDir, "f3")
	if err != nil {
		t.Fatal(err)
	}

	_, err = f1.WriteString("hix\nnix\n")
	if err != nil {
		t.Fatal(err)
	}

	_, err = f2.WriteString("hix\nhello\n")
	if err != nil {
		t.Fatal(err)
	}

	_, err = f3.WriteString("hix\ngoodbye\n")
	if err != nil {
		t.Fatal(err)
	}

	err = os.Chdir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		output  string
		err     error
		partial bool
		p       params
		args    []string
	}{
		{
			output: fmt.Sprintf("%s:hix\n%s:hix\n%s:hix\n", f1.Name(), f2.Name(), f3.Name()),
			err:    nil,
			p:      params{recursive: true},
			args:   []string{"hix", tmpDir},
		},
		{
			output: fmt.Sprintf("grep: %v: Is a directory\n", tmpDir),
			err:    syscall.EISDIR,
			p:      params{recursive: false},
			args:   []string{"hix", tmpDir},
		},
		{
			output: fmt.Sprintf("%s:hello\n", f2.Name()),
			err:    nil,
			args:   []string{"hello", f1.Name(), f2.Name()},
		},
		{
			output: fmt.Sprintf("%s\n", f1.Name()),
			err:    nil,
			p:      params{noShowMatch: true},
			args:   []string{"nix", f1.Name()},
		},
		{
			output: "",
			err:    nil,
			p:      params{quiet: true},
			args:   []string{"nix", f1.Name()},
		},
		{
			output:  fmt.Sprintf("grep: %s", tmpDir+"1"),
			partial: true,
			err:     fs.ErrNotExist,
			p:       params{quiet: true},
			args:    []string{"nix", tmpDir + "1"},
		},
		{
			output: "",
			err:    errMatch,
			args:   []string{"goodbye", f1.Name(), f2.Name()},
		},
		{
			// a match does not hide the error
			output:  fmt.Sprintf("%s:nix\ngrep: %s", f1.Name(), tmpDir+"1"),
			partial: true,
			err:     fs.ErrNotExist,
			args:    []string{"nix", f1.Name(), tmpDir + "1"},
		},
		{
			// unless in quiet mode
			output:  fmt.Sprintf("grep: %s", tmpDir+"1"),
			partial: true,
			err:     nil,
			p:       params{quiet: true},
			args:    []string{"nix", tmpDir + "1", f1.Name()},
		},
	}

	for idx, te := range tests {
		test := te
		t.Run(fmt.Sprintf("case_%d", idx), func(t *testing.T) {
			var stdout bytes.Buffer
			cmd := cmd{
				stdin:  nil,
				stdout: bufio.NewWriter(&stdout),
				stderr: &stdout,
				params: test.p,
				args:   test.args,
			}
			err := cmd.run()
			if !errors.Is(err, test.err) {
				t.Errorf("got err %v, want %v", err, test.err)
			}

			res := stdout.String()
			if (test.partial && !strings.Contains(res, test.output)) || (!test.partial && res != test.output) {
				t.Errorf("got %v, want %v", res, test.output)
			}
		})
	}
}

func TestFileErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")

	var stdout bytes.Buffer
	cmd := cmd{
		stdout: bufio.NewWriter(&stdout),
		stderr: &stdout,
		args:   []string{"nix", missing, dir},
	}
	err := cmd.run()
	for _, want := range []error{fs.ErrNotExist, syscall.EISDIR} {
		if !errors.Is(err, want) {
			t.Errorf("got err %v, want it to wrap %v", err, want)
		}
	}
}

func TestReadError(t *testing.T) {
	want := errors.New("read failed")
	rc := io.NopCloser(io.MultiReader(strings.NewReader("nix\n"), iotest.ErrReader(want)))

	var stdout, stderr bytes.Buffer
	// a match does not hide the error
	if err := run(rc, &stdout, &stderr, []string{"grep", "nix"}); !errors.Is(err, want) {
		t.Errorf("got err %v, want %v", err, want)
	}
	if got := stdout.String(); got != "nix\n" {
		t.Errorf("got out %q, want %q", got, "nix\n")
	}
	if got := stderr.String(); got != "grep: <stdin>: read failed\n" {
		t.Errorf("got stderr %q, want %q", got, "grep: <stdin>: read failed\n")
	}
}

func TestDefaultParams(t *testing.T) {
	var stdout bytes.Buffer
	rc := io.NopCloser(strings.NewReader("hix\n"))

	err := run(rc, &stdout, &stdout, []string{"grep", "."})
	if err != nil {
		t.Errorf("got err %v, want %v", err, nil)
	}

	res := stdout.String()
	if res != "hix\n" {
		t.Errorf("got out %q, want %q", res, "hix\n")
	}
}

func TestGrepLongLine(t *testing.T) {
	longLine := strings.Repeat("x", 70000)
	input := "first\n" + longLine + "\nneedle\n"

	t.Run("matches line after >64KiB line", func(t *testing.T) {
		var stdout bytes.Buffer
		rc := io.NopCloser(strings.NewReader(input))
		if err := run(rc, &stdout, &stdout, []string{"grep", "needle"}); err != nil {
			t.Fatalf("got err %v, want nil", err)
		}
		if got := stdout.String(); got != "needle\n" {
			t.Errorf("got %q, want %q", got, "needle\n")
		}
	})

	t.Run("counts all lines including >64KiB line", func(t *testing.T) {
		var stdout bytes.Buffer
		rc := io.NopCloser(strings.NewReader(input))
		if err := run(rc, &stdout, &stdout, []string{"grep", "-c", "."}); err != nil {
			t.Fatalf("got err %v, want nil", err)
		}
		if got := stdout.String(); got != "3\n" {
			t.Errorf("got %q, want %q", got, "3\n")
		}
	})
}
