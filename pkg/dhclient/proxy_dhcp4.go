// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package dhclient

import (
	"context"
	"fmt"
	"log"
	"net"
	"runtime"
	"strings"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
	"github.com/insomniacslk/dhcp/iana"
	"github.com/vishvananda/netlink"
)

// ProxyDHCPPort is the UDP port used by PXE ProxyDHCP servers (PXE 2.1 spec).
const ProxyDHCPPort = 4011

func pxeClientArch() (iana.Arch, string) {
	switch runtime.GOARCH {
	case "amd64":
		return iana.EFI_X86_64, "PXEClient:Arch:00007:UNDI:003016"
	case "386":
		return iana.INTEL_X86PC, "PXEClient:Arch:00000:UNDI:002001"
	case "arm64":
		return iana.EFI_ARM64, "PXEClient:Arch:00011:UNDI:003016"
	case "arm":
		return iana.EFI_ARM32, "PXEClient:Arch:00010:UNDI:003016"
	case "riscv64":
		return iana.EFI_RISCV64, "PXEClient:Arch:00027:UNDI:003016"
	default:
		return iana.INTEL_X86PC, "PXEClient:Arch:00000:UNDI:002001"
	}
}

func pxeModifiers(extra ...dhcpv4.Modifier) []dhcpv4.Modifier {
	arch, classID := pxeClientArch()
	mods := []dhcpv4.Modifier{
		dhcpv4.WithOption(dhcpv4.OptClassIdentifier(classID)),
		dhcpv4.WithOption(dhcpv4.OptClientArch(arch)),
		dhcpv4.WithOption(dhcpv4.OptGeneric(dhcpv4.OptionClientNetworkInterfaceIdentifier, []byte{0x01, 0x03, 0x10})),
		dhcpv4.WithOption(dhcpv4.OptUserClass("u-root")),
		dhcpv4.WithNetboot,
	}
	return append(mods, extra...)
}

func isProxyDHCPOffer(p *dhcpv4.DHCPv4) bool {
	if p.MessageType() != dhcpv4.MessageTypeOffer {
		return false
	}
	if strings.HasPrefix(p.ClassIdentifier(), "PXEClient") {
		return true
	}
	return len(strings.TrimRight(p.BootFileNameOption(), "\x00")) > 0 || len(p.BootFileName) > 0
}

func proxyServerIP(p *dhcpv4.DHCPv4) net.IP {
	if id := p.ServerIdentifier(); id != nil && !id.IsUnspecified() {
		return id
	}
	if p.ServerIPAddr != nil && !p.ServerIPAddr.IsUnspecified() {
		return p.ServerIPAddr
	}
	return nil
}

func clientOpts(c Config) []nclient4.ClientOpt {
	mods := []nclient4.ClientOpt{
		nclient4.WithTimeout(c.Timeout),
		nclient4.WithRetry(c.Retries),
	}
	switch c.LogLevel {
	case LogSummary:
		mods = append(mods, nclient4.WithSummaryLogger())
	case LogDebug:
		mods = append(mods, nclient4.WithDebugLogger())
	}
	return mods
}

// ProxyDHCP4 discovers PXE boot options from a ProxyDHCP server on iface.
//
// It should be called after the interface has already been configured with an
// IPv4 address (clientIP) from a main DHCP server that did not provide boot
// information. If the ProxyDHCP DHCPOFFER already includes a bootfile name, it
// is returned directly; otherwise, ProxyDHCP4 sends a unicast DHCPREQUEST to
// the ProxyDHCP server on UDP port 4011 per the PXE 2.1 specification.
func ProxyDHCP4(ctx context.Context, iface netlink.Link, clientIP net.IP, c Config) (*Packet4, error) {
	discOpts := clientOpts(c)
	if c.V4ServerAddr != nil {
		discOpts = append(discOpts, nclient4.WithServerAddr(c.V4ServerAddr))
	}
	discClient, err := nclient4.New(iface.Attrs().Name, discOpts...)
	if err != nil {
		return nil, err
	}
	defer discClient.Close()

	return proxyDHCP4WithClients(
		ctx,
		iface,
		clientIP,
		discClient,
		func(serverIP net.IP) (*nclient4.Client, error) {
			reqOpts := append(
				clientOpts(c),
				nclient4.WithUnicast(&net.UDPAddr{IP: clientIP, Port: 0}),
				nclient4.WithServerAddr(&net.UDPAddr{IP: serverIP, Port: ProxyDHCPPort}),
				nclient4.WithHWAddr(iface.Attrs().HardwareAddr),
			)
			return nclient4.New("", reqOpts...)
		},
		c.Modifiers4...,
	)
}

func proxyDHCP4WithClients(
	ctx context.Context,
	iface netlink.Link,
	clientIP net.IP,
	discClient *nclient4.Client,
	newProxyReqClient func(serverIP net.IP) (*nclient4.Client, error),
	extraMods ...dhcpv4.Modifier,
) (*Packet4, error) {
	discMods := pxeModifiers(
		append([]dhcpv4.Modifier{
			dhcpv4.WithOption(dhcpv4.OptMaxMessageSize(nclient4.MaxMessageSize)),
			dhcpv4.WithBroadcast(true),
		}, extraMods...)...,
	)
	discover, err := dhcpv4.NewDiscovery(discClient.InterfaceAddr(), discMods...)
	if err != nil {
		return nil, fmt.Errorf("creating ProxyDHCP discovery: %w", err)
	}

	offer, err := discClient.SendAndRead(ctx, discClient.RemoteAddr(), discover, isProxyDHCPOffer)
	if err != nil {
		return nil, fmt.Errorf("ProxyDHCP discovery failed: %w", err)
	}

	pkt := NewPacket4(iface, offer)
	if len(pkt.bootfilename()) > 0 {
		log.Printf("Got ProxyDHCP boot info directly in DHCPOFFER: %v", offer.Summary())
		return pkt, nil
	}

	serverIP := proxyServerIP(offer)
	if serverIP == nil {
		return nil, fmt.Errorf("ProxyDHCP offer missing server IP: %v", offer.Summary())
	}

	reqClient, err := newProxyReqClient(serverIP)
	if err != nil {
		return nil, fmt.Errorf("creating ProxyDHCP port %d client: %w", ProxyDHCPPort, err)
	}
	defer reqClient.Close()

	reqMods := pxeModifiers(
		append([]dhcpv4.Modifier{
			dhcpv4.WithMessageType(dhcpv4.MessageTypeRequest),
			dhcpv4.WithHwAddr(reqClient.InterfaceAddr()),
			dhcpv4.WithClientIP(clientIP),
			dhcpv4.WithBroadcast(false),
			dhcpv4.WithOption(dhcpv4.OptMaxMessageSize(nclient4.MaxMessageSize)),
		}, extraMods...)...,
	)
	req, err := dhcpv4.New(reqMods...)
	if err != nil {
		return nil, fmt.Errorf("creating ProxyDHCP request: %w", err)
	}

	ack, err := reqClient.SendAndRead(ctx, reqClient.RemoteAddr(), req, nclient4.IsMessageType(dhcpv4.MessageTypeAck))
	if err != nil {
		return nil, fmt.Errorf("ProxyDHCP request to %s:%d failed: %w", serverIP, ProxyDHCPPort, err)
	}

	log.Printf("Got ProxyDHCP ACK from %s:%d: %v", serverIP, ProxyDHCPPort, ack.Summary())
	return NewPacket4(iface, ack), nil
}
