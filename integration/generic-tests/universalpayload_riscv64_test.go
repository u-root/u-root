// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build riscv64 && !race

package integration

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Netflix/go-expect"
	"github.com/hugelgupf/vmtest/qemu"
	"github.com/hugelgupf/vmtest/scriptvm"
	"github.com/u-root/gobusybox/src/pkg/golang"
	"github.com/u-root/mkuimage/uimage"
)

// TestUPLBootRiscv64 tests '/bbin/kexec --debug /ext/upl' boot to UEFI Shell.
func TestUPLBootRiscv64(t *testing.T) {
	// CAUTION: Before running this VM test, environment variable must be set:
	//     "VMTEST_ARCH=riscv64"
	// Since "github.com/hugelgupf/vmtest/qemu" package parses .vmtest.yaml
	// with $VMTEST_ARCH to get $VMTEST_QEMU.

	qemu.SkipIfNotArch(t, qemu.ArchRiscv64)

	// Check required images, including:
	//   RISCV_VIRT_CODE.fd	-- UEFI code pflash (UEFI_CODE)
	//   RISCV_VIRT_VARS.fd	-- UEFI variable pflash (UEFI_VARS)
	//   Image			-- Linuxboot kernel Image
	//   UplFitRISCV64.fit	-- UPL RISC-V 64 image with FDT enabled

	var code string
	var vars string
	var image string
	var upl string

	if code = os.Getenv("UEFI_CODE"); len(code) == 0 {
		t.Skipf("UEFI_CODE not set!!")
	}

	if _, err := os.Stat(code); err != nil {
		t.Skipf("RISCV_VIRT_CODE.fd image is not found: %s\n", code)
	}

	if vars = os.Getenv("UEFI_VARS"); len(vars) == 0 {
		t.Skipf("UEFI_VARS not set!!")
	}

	if _, err := os.Stat(vars); err != nil {
		t.Skipf("RISCV_VIRT_VARS.fd image is not found: %s\n", vars)
	}

	if image = os.Getenv("VMTEST_KERNEL"); len(image) == 0 {
		t.Skipf("VMTEST_KERNEL not set!!")
	}

	if _, err := os.Stat(image); err != nil {
		t.Skipf("Linux kernel image is not found: %s\n", image)
	}

	if upl = os.Getenv("UROOT_TEST_UPLFIT"); len(upl) == 0 {
		t.Skipf("UROOT_TEST_UPLFIT not set!!")
	}

	if _, err := os.Stat(upl); err != nil {
		t.Skipf("UniversalPaylad image is not found: %s\n", upl)
	}

	vm := scriptvm.Start(t, "upl-vm", "",
		scriptvm.WithUimage(
			uimage.WithEnv(golang.WithGOARCH("riscv64")),
			uimage.WithBusyboxCommands(
				"github.com/u-root/u-root/cmds/core/init",
				"github.com/u-root/u-root/cmds/core/kexec",
				"github.com/u-root/u-root/cmds/core/gosh",
			),
			uimage.WithFiles(fmt.Sprintf("%s:/ext/upl", upl)),
			uimage.WithUinitCommand("/bbin/kexec --debug /ext/upl"),
		),
		scriptvm.WithQEMUFn(
			qemu.WithVMTimeout(5*time.Minute),
			qemu.ArbitraryArgs("-M", "virt,pflash0=pflash0,pflash1=pflash1,acpi=off"),
			qemu.ArbitraryArgs("-smp", "1"),
			qemu.ArbitraryArgs("-m", "1G"),
			qemu.ArbitraryArgs("-blockdev", fmt.Sprintf("node-name=pflash0,driver=file,read-only=on,filename=%s", code)),
			qemu.ArbitraryArgs("-blockdev", fmt.Sprintf("node-name=pflash1,driver=file,filename=%s", vars)),
			qemu.ArbitraryArgs("-serial", "mon:stdio"),
			qemu.ArbitraryArgs("-kernel", image),
		),
	)

	if _, err := vm.Console.Expect(expect.All(
		// Boot target prompted from BDS
		expect.String("[Bds]Booting UEFI Shell"),
		// Last code before booting to UEFI Shell
		expect.String("PROGRESS CODE: V03058001 I0"),
	)); err != nil {
		t.Errorf("VM output did not match expectations: %v", err)
	}

	if err := vm.Kill(); err != nil {
		t.Errorf("Wait for VM process to be killed: %v", err)
	}

	vm.Wait()
}
