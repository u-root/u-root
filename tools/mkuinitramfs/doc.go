// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Command mkuinitramfs builds a u-root initramfs from the Go module cache,
// without a source checkout.
//
//	mkuinitramfs -o initramfs.cpio github.com/u-root/u-root/cmds/core/...@v0.16.0
//
// It writes a module requiring what you named. That module stands in for the
// checkout. It holds no source, only the go.mod and go.sum saying what your
// patterns resolved to, and that is enough for the go command to list the
// packages and build them. The source stays in the module cache.
//
// The archive uses u-root's own pkg/cpio, so fixes that land there reach this
// tool.
//
// # Installing
//
// This command type-checks your source in process, so the Go it was built
// with has to be at least as new as the Go your modules declare. Build it
// with a current toolchain:
//
//	GOTOOLCHAIN=go1.27.2 go install github.com/u-root/u-root/tools/mkuinitramfs@latest
//
// GOTOOLCHAIN matters here and nowhere else. It picks the Go that compiles
// the command. Setting it when you run the command does nothing, since by
// then the type-checker is already compiled in.
//
// The command then uses that toolchain for everything. Fetching, listing and
// compiling all run the go sitting beside the type-checker, so you need no go
// in PATH at all, and there is no second toolchain to disagree with this one.
//
// # Arguments
//
// Each argument is a package pattern, optionally followed by @ and a version
// query. The query is anything the go command takes: a version, a branch, a
// commit, or latest.
//
//	mkuinitramfs -o initramfs.cpio \
//		github.com/u-root/u-root/cmds/core/...@v0.16.0
//
// Name commands from other modules and they are built into the same binary
// and linked into /bbin like any other:
//
//	mkuinitramfs -o initramfs.cpio \
//		github.com/u-root/u-root/cmds/core/...@main \
//		golang.org/x/tools/gopls@latest
//
//	mkuinitramfs -o initramfs.cpio \
//		github.com/u-root/u-root/cmds/core/...@main \
//		github.com/microsoft/typescript-go/cmd/tsgo@latest
//
// A trailing /... takes a whole subtree, and that costs more than it looks.
// Against the same cmds/core, perkeep's cmd/pk gives a 22 MB archive and
// cmd/... gives 64 MB, since five more commands come with it:
//
//	mkuinitramfs -o initramfs.cpio \
//		github.com/u-root/u-root/cmds/core/...@main \
//		perkeep.org/cmd/pk@latest
//
// # Configs
//
// A name that .mkuimage.yaml defines under commands: stands for the patterns
// it lists, which saves typing the long ones. u-root's minimal is 55 package
// paths:
//
//	mkuinitramfs -o initramfs.cpio minimal
//
// -config picks a named build from the configs: section, taking its commands
// and its init and shell:
//
//	mkuinitramfs -o initramfs.cpio -config default
//
// The file is the first .mkuimage.yaml in this directory or a parent, or the
// one -config-file names. A config that asks for something this command
// cannot do yet, such as build_tags or files, is refused instead of built
// without it.
//
// The patterns in these files are shell globs, so cmds/core/* is every
// command directly under core and not the ones below it.
//
// # When it goes wrong
//
// These four account for most of what people hit. The first three are not
// this command refusing to work. They are the Go build rules showing through.
//
// # The command itself is too old
//
//	package requires newer Go version go1.27 (application built with go1.26)
//
// "application" means mkuinitramfs, not the package it is building. Check
// what it was built with and what it carries, then rebuild it:
//
//	go version ./mkuinitramfs
//	go version -m ./mkuinitramfs
//
// Running it under a newer GOTOOLCHAIN will not help, for the reason under
// Installing. Usually the binary is just old.
//
// # A module in the build declares an old Go version
//
//	implicit function instantiation requires go1.18 or later
//
// Or any other language version error in a module you did not name. That
// module declares an old go directive and its own source has outgrown it.
// You usually see this when one argument drags a shared dependency up: the go
// command takes the highest version anything asks for, and a module pinned to
// an old language version cannot always compile against it.
//
// The go command rejects the same combination and says so more clearly, so
// ask it. Build with -keep-tmp, then in the module it kept:
//
//	go build <the package named in the error>
//
// It names the language version it used. Then pick versions that agree: a
// newer version of the module with the old directive, or an older version of
// whatever dragged it up.
//
// # A build that worked yesterday now fails
//
// @latest means the newest semver tag, not the tip of the default branch. If
// a repository's newest tag is months behind main, you get the tag, with
// whatever dependencies it had then. Use @main if you want the branch.
//
//	go list -m github.com/u-root/u-root@latest
//	go list -m github.com/u-root/u-root@main
//
// These print different versions whenever the tag is not the tip. Only when a
// module has no tags at all does @latest mean the tip.
//
// # The archive has no init
//
//	cannot link /init to "init": no such command was built
//
// Nothing would run. u-root's cmds/core provides init, and patterns naming
// only other modules do not. Add a pattern that supplies it, name a different
// command with -initcmd, or pass -initcmd= to leave /init out. The same goes
// for -defaultsh and /bin/sh.
package main
