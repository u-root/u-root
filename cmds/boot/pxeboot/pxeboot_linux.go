// Copyright 2017-2018 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !tinygo || tinygo.enable

// Command pxeboot implements PXE-based booting.
//
// pxeboot combines a DHCP client with a TFTP/HTTP client to download files as
// well as pxelinux and iPXE configuration file parsing.
//
// PXE-based booting requests a DHCP lease, and looks at the BootFileName and
// ServerName options (which may be embedded in the original BOOTP message, or
// as option codes) to find something to boot.
//
// This BootFileName may point to:
//
// - an iPXE script beginning with #!ipxe
//
//   - a pxelinux.0, in which case we will ignore the pxelinux and try to parse
//     pxelinux.cfg/<files>
//
//   - a .efi application, when -crabefi is set to a memory-boot CrabEFI ELF.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/u-root/u-root/pkg/boot"
	"github.com/u-root/u-root/pkg/boot/bootcmd"
	"github.com/u-root/u-root/pkg/boot/crabefi"
	"github.com/u-root/u-root/pkg/boot/menu"
	"github.com/u-root/u-root/pkg/boot/netboot"
	"github.com/u-root/u-root/pkg/curl"
	"github.com/u-root/u-root/pkg/dhclient"
	"github.com/u-root/u-root/pkg/sh"
	"github.com/u-root/u-root/pkg/ulog"
	"github.com/u-root/uio/uio"

	"github.com/insomniacslk/dhcp/dhcpv4"
)

var (
	ifName      = "^e.*"
	noLoad      = flag.Bool("no-load", false, "get DHCP response, print chosen boot configuration, but do not download + exec it")
	noExec      = flag.Bool("no-exec", false, "download boot configuration, but do not exec it")
	noNetConfig = flag.Bool("no-net-config", false, "get DHCP response, but do not apply the network config it to the kernel interface")
	skipBonded  = flag.Bool("skip-bonded", false, "Skip NICs that have already been added to a bond")
	verbose     = flag.Bool("v", false, "Verbose output")
	ipv4        = flag.Bool("ipv4", true, "use IPV4")
	ipv6        = flag.Bool("ipv6", true, "use IPV6")
	cmdAppend   = flag.String("cmd", "", "Kernel command to append for each image")
	bootfile    = flag.String("file", "", "Boot file name (default tftp) or full URI to use instead of DHCP.")
	server      = flag.String("server", "0.0.0.0", "Server IP (Requires -file for effect)")
	crabPayload = flag.String("crabefi", "", "Opt in to booting .efi targets with this local memory-boot CrabEFI ELF")
	efiOptions  = flag.String("efi-load-options", "", "Load options for the .efi target (requires -crabefi)")
	crabConsole = flag.String("crabefi-serial", "", "CrabEFI UART as io|mmio8|mmio32,address,baud,clock-hz (requires -crabefi)")
	serial      *crabefi.Serial
)

const (
	dhcpTimeout = 5 * time.Second
	dhcpTries   = 3
)

func parseCrabSerial(value string) (*crabefi.Serial, error) {
	if value == "" {
		return nil, nil
	}
	f := strings.Split(value, ",")
	if len(f) != 4 {
		return nil, fmt.Errorf("expected UART mode,address,baud,clock-hz")
	}
	s := crabefi.Serial{RegisterWidth: 1}
	switch f[0] {
	case "io":
	case "mmio8":
		s.MMIO = true
	case "mmio32":
		s.MMIO = true
		s.RegisterWidth = 4
	default:
		return nil, fmt.Errorf("unknown UART mode %q", f[0])
	}
	for i, dst := range []*uint32{&s.Address, &s.Baud, &s.ClockHz} {
		v, err := strconv.ParseUint(f[i+1], 0, 32)
		if err != nil || v == 0 {
			return nil, fmt.Errorf("invalid UART field %q", f[i+1])
		}
		*dst = uint32(v)
	}
	return &s, nil
}

func efiBootImage(uri *url.URL, payload, options string, console *crabefi.Serial) *boot.CrabEFIImage {
	if payload == "" || !strings.EqualFold(path.Ext(uri.Path), ".efi") {
		return nil
	}
	return &boot.CrabEFIImage{Payload: uio.NewLazyFile(payload), EFI: uri, LoadOptions: options, Serial: console}
}

func bootImages(lease dhclient.Lease) ([]boot.OSImage, error) {
	if *crabPayload != "" {
		uri, err := lease.Boot()
		if err != nil {
			return nil, err
		}
		if image := efiBootImage(uri, *crabPayload, *efiOptions, serial); image != nil {
			log.Printf("EFI boot URI: %s", uri)
			return []boot.OSImage{image}, nil
		}
	}
	return netboot.BootImages(context.Background(), ulog.Log, curl.DefaultSchemes, lease)
}

// NetbootImages requests DHCP on every ifaceNames interface, and parses
// netboot images from the DHCP leases. Returns bootable OSes.
func NetbootImages(ifaceNames string) ([]boot.OSImage, error) {
	filteredIfs, err := dhclient.Interfaces(ifaceNames)
	if err != nil {
		return nil, err
	}

	if *skipBonded {
		filteredIfs = dhclient.FilterBondedInterfaces(filteredIfs, *verbose)
	}

	ctx, cancel := context.WithTimeout(context.Background(), (1<<dhcpTries)*dhcpTimeout)
	defer cancel()

	c := dhclient.Config{
		Timeout: dhcpTimeout,
		Retries: dhcpTries,
	}
	if *verbose {
		c.LogLevel = dhclient.LogSummary
	}
	r := dhclient.SendRequests(ctx, filteredIfs, *ipv4, *ipv6, c, 30*time.Second)

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()

		case result, ok := <-r:
			if !ok {
				return nil, fmt.Errorf("nothing bootable found, all interfaces are configured or timed out")
			}
			iname := result.Interface.Attrs().Name
			if result.Err != nil {
				log.Printf("Could not configure %s for %s: %v", iname, result.Protocol, result.Err)
				continue
			}

			if *noNetConfig {
				log.Printf("Skipping configuring %s with lease %s", iname, result.Lease)
			} else if err := result.Lease.Configure(); err != nil {
				log.Printf("Failed to configure lease %s: %v", result.Lease, err)
				// Boot further regardless of lease configuration result.
				//
				// If lease failed, fall back to use locally configured
				// ip/ipv6 address.
			}

			// Don't use the other context, as it's for the DHCP timeout.
			imgs, err := bootImages(result.Lease)
			if err != nil {
				log.Printf("Failed to boot lease %v: %v", result.Lease, err)
				continue
			}

			return imgs, nil
		}
	}
}

func newManualLease() (dhclient.Lease, error) {
	filteredIfs, err := dhclient.Interfaces(ifName)
	if err != nil {
		return nil, err
	}

	d, err := dhcpv4.New()
	if err != nil {
		return nil, err
	}

	d.BootFileName = *bootfile
	d.ServerIPAddr = net.ParseIP(*server)

	return dhclient.NewPacket4(filteredIfs[0], d), nil
}

func dumpNetDebugInfo() {
	log.Println("Dump debug info of network status")
	commands := []string{"ip link", "ip addr", "ip route show table all", "ip -6 route show table all", "ip neigh"}
	for _, cmd := range commands {
		cmds := strings.Split(cmd, " ")
		name := cmds[0]
		args := cmds[1:]
		sh.RunWithLogs(name, args...)
	}
}

func main() {
	flag.Parse()
	if len(flag.Args()) > 1 {
		log.Fatalf("Only one regexp-style argument is allowed, e.g.: %s", ifName)
	}
	if len(flag.Args()) > 0 {
		ifName = flag.Args()[0]
	}

	var images []boot.OSImage
	var err error
	if *crabPayload == "" && (*efiOptions != "" || *crabConsole != "") {
		log.Fatal("-efi-load-options and -crabefi-serial require -crabefi")
	}
	serial, err = parseCrabSerial(*crabConsole)
	if err != nil {
		log.Fatalf("-crabefi-serial: %v", err)
	}
	if *bootfile == "" {
		images, err = NetbootImages(ifName)
		if err != nil {
			dumpNetDebugInfo()
		}
	} else {
		log.Printf("Skipping DHCP for manual target..")
		var l dhclient.Lease
		l, err = newManualLease()
		if err == nil {
			images, err = bootImages(l)
		}
	}

	if err != nil {
		log.Printf("Netboot failed: %v", err)
	}

	for _, img := range images {
		img.Edit(func(cmdline string) string {
			return cmdline + " " + *cmdAppend
		})
	}

	menuEntries := menu.OSImages(*verbose, images...)
	menuEntries = append(menuEntries, menu.Reboot{})
	menuEntries = append(menuEntries, menu.StartShell{})

	// Boot does not return.
	bootcmd.ShowMenuAndBoot(menuEntries, nil, *noLoad, *noExec)
}
