// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `
commands:
  minimal:
    - example.com/m/cmd/ls
    - example.com/m/cmd/cat
  globbed:
    - example.com/m/cmd/*

configs:
  default:
    init: init
    shell: gosh
    commands:
      - builder: bb
        commands: [minimal]
  tagged:
    build_tags: [a]
  elsewhere:
    goos: plan9
  withfiles:
    files: [/bin/bash]
  binary:
    commands:
      - builder: binary
        commands: [minimal]
`

func sampleIn(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, configName), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(d, configName)
}

// A name the commands: section defines expands; anything else is a pattern,
// since a pattern is far more common than a name.
func TestExpandReplacesOnlyNamesTheFileDefines(t *testing.T) {
	tpl, err := readTemplates(sampleIn(t), true)
	if err != nil {
		t.Fatal(err)
	}
	got := tpl.expand([]string{"minimal", "example.com/other"})
	want := []string{"example.com/m/cmd/ls", "example.com/m/cmd/cat", "example.com/other"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("expand = %v, want %v", got, want)
	}
}

// A config sets init and shell and names its commands through the templates.
func TestApplyReadsAConfig(t *testing.T) {
	tpl, err := readTemplates(sampleIn(t), true)
	if err != nil {
		t.Fatal(err)
	}
	o := &opts{initCmd: "x", defaultSh: "y"}
	got, err := tpl.apply(o, "default")
	if err != nil {
		t.Fatal(err)
	}
	if o.initCmd != "init" || o.defaultSh != "gosh" {
		t.Errorf("init, shell = %q, %q, want init, gosh", o.initCmd, o.defaultSh)
	}
	if want := "example.com/m/cmd/ls example.com/m/cmd/cat"; strings.Join(got, " ") != want {
		t.Errorf("commands = %v, want %v", got, want)
	}
}

// A config asking for something this command cannot do is refused.
//
// Building without a build tag or a file it asked for gives an image that is
// wrong in a way nothing reports, so these must not be ignored.
func TestApplyRefusesWhatItCannotDo(t *testing.T) {
	tpl, err := readTemplates(sampleIn(t), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tagged", "elsewhere", "withfiles", "binary"} {
		if _, err := tpl.apply(&opts{}, name); err == nil {
			t.Errorf("-config %s was accepted, want an error", name)
		}
	}
	if _, err := tpl.apply(&opts{}, "nosuch"); err == nil {
		t.Error("an undefined config was accepted, want an error")
	}
}

// The config file writes shell globs and the go command has no such thing, so
// a glob is fetched as "..." and narrowed afterwards. Going straight to "..."
// would be wrong: measured on u-root v0.16.0, cmds/core/* is 114 commands and
// cmds/core/... is 115, the extra one a code generator under man/.
func TestAGlobIsFetchedWideAndMatchedExactly(t *testing.T) {
	for _, tt := range []struct{ in, goPath string }{
		{"example.com/m/cmd/ls", "example.com/m/cmd/ls"},
		{"example.com/m/cmd/*", "example.com/m/cmd"},
		{"example.com/m/cmd/*/*", "example.com/m/cmd"},
		{"example.com/m/cmd/*boot*", "example.com/m/cmd"},
		{"example.com/m/cmd/...", "example.com/m/cmd/..."},
	} {
		p, err := parsePattern(tt.in)
		if err != nil {
			t.Fatal(err)
		}
		want := tt.goPath
		if strings.Contains(tt.in, "*") {
			want = tt.goPath + "/..."
		}
		if got := p.goPath(); got != want {
			t.Errorf("goPath(%q) = %q, want %q", tt.in, got, want)
		}
	}

	p, err := parsePattern("example.com/m/cmd/*")
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]bool{
		"example.com/m/cmd/ls":      true,
		"example.com/m/cmd/man/gen": false,
	} {
		if got := p.match(in); got != want {
			t.Errorf("match(%q) = %v, want %v", in, got, want)
		}
	}

	// A pattern with no glob matches whatever the go command listed.
	plain, err := parsePattern("example.com/m/cmd/...")
	if err != nil {
		t.Fatal(err)
	}
	if !plain.match("example.com/m/cmd/anything/at/all") {
		t.Error("a pattern with no glob rejected a listed package")
	}
}

// Without -config or -config-file a missing file is not an error, since most
// people never write one.
func TestAMissingConfigOnlyMattersWhenAskedFor(t *testing.T) {
	d := t.TempDir()
	t.Chdir(d)
	if tpl, err := readTemplates("", false); err != nil || tpl != nil {
		t.Errorf("readTemplates unasked = %v, %v, want nil, nil", tpl, err)
	}
	if _, err := readTemplates("", true); err == nil {
		t.Error("readTemplates asked for = nil, want an error")
	}
}

// The file is looked for in this directory and then upwards.
func TestFindConfigWalksUp(t *testing.T) {
	top := t.TempDir()
	deep := filepath.Join(top, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(top, configName)
	if err := os.WriteFile(want, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := findConfig(deep)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("findConfig = %q, want %q", got, want)
	}
}
