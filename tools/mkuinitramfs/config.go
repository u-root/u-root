// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v2"
)

// configName is the file u-root and mkuimage both keep their templates in.
const configName = ".mkuimage.yaml"

// templates is the part of .mkuimage.yaml this command reads.
//
// The file is mkuimage's, and the fields it holds that we cannot act on yet
// are listed here so that a config using one is refused instead of quietly
// built without it.
type templates struct {
	// Configs are named builds.
	Configs map[string]config

	// Commands expands a name into package patterns. This is the part
	// worth having: u-root's own "minimal" is 55 of them.
	Commands map[string][]string
}

// config is one named build.
type config struct {
	GOOS      string
	GOARCH    string
	BuildTags []string `yaml:"build_tags"`
	Commands  []struct {
		Builder  string
		Commands []string
	}
	Files []string
	Init  *string
	Uinit *string
	Shell *string
}

// findConfig returns the first configName in dir or any parent.
func findConfig(dir string) (string, error) {
	for {
		p := filepath.Join(dir, configName)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s in %w", configName, os.ErrNotExist)
		}
		dir = parent
	}
}

// readTemplates parses path, or searches for a config file if path is empty.
//
// A missing file is not an error when nothing asked for a config, since the
// command names its own patterns and most people never write one.
func readTemplates(path string, want bool) (*templates, error) {
	if path == "" {
		p, err := findConfig(mustGetwd())
		if err != nil {
			if want {
				return nil, err
			}
			return nil, nil
		}
		path = p
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t templates
	if err := yaml.UnmarshalStrict(b, &t); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &t, nil
}

func mustGetwd() string {
	d, err := os.Getwd()
	if err != nil {
		return "/"
	}
	return d
}

// expand replaces any name that a commands: entry defines with its patterns,
// and leaves everything else alone. A pattern is more common than a name, so
// an unknown name is a pattern rather than an error.
func (t *templates) expand(names []string) []string {
	if t == nil {
		return names
	}
	var out []string
	for _, n := range names {
		if cmds, ok := t.Commands[n]; ok {
			out = append(out, cmds...)
			continue
		}
		out = append(out, n)
	}
	return out
}

// apply reads the named config into o and returns the patterns it asks for.
func (t *templates) apply(o *opts, name string) ([]string, error) {
	if t == nil {
		return nil, fmt.Errorf("-config %s: no %s found", name, configName)
	}
	c, ok := t.Configs[name]
	if !ok {
		return nil, fmt.Errorf("-config %s: no such config in %s", name, configName)
	}
	// Refuse what we would otherwise drop on the floor. Building without a
	// build tag or a file the config asked for gives an image that is
	// wrong in a way nothing reports.
	for _, u := range []struct {
		set  bool
		name string
	}{
		{c.GOOS != "", "goos"},
		{c.GOARCH != "", "goarch"},
		{len(c.BuildTags) > 0, "build_tags"},
		{len(c.Files) > 0, "files"},
		{c.Uinit != nil, "uinit"},
	} {
		if u.set {
			return nil, fmt.Errorf("-config %s: %s is not supported yet", name, u.name)
		}
	}
	if c.Init != nil {
		o.initCmd = *c.Init
	}
	if c.Shell != nil {
		o.defaultSh = *c.Shell
	}
	var names []string
	for _, cmd := range c.Commands {
		switch cmd.Builder {
		case "", "bb", "gbb":
		default:
			return nil, fmt.Errorf("-config %s: builder %q is not supported", name, cmd.Builder)
		}
		names = append(names, cmd.Commands...)
	}
	return t.expand(names), nil
}
