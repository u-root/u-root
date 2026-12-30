// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package dhclient

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
)

func TestProxyDHCP4DirectOffer(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	clientIP := net.IPv4(192, 168, 0, 10)
	proxyIP := net.IPv4(192, 168, 0, 5)

	serverConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer serverConn.Close()

	clientConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer clientConn.Close()

	go func() {
		buf := make([]byte, 1500)
		n, peer, err := serverConn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		req, err := dhcpv4.FromBytes(buf[:n])
		if err != nil {
			return
		}

		// First send a plain main-DHCP offer (no PXEClient, no bootfile),
		// which ProxyDHCP4 must ignore.
		plainOffer, _ := dhcpv4.NewReplyFromRequest(req,
			dhcpv4.WithMessageType(dhcpv4.MessageTypeOffer),
			dhcpv4.WithYourIP(clientIP),
			dhcpv4.WithOption(dhcpv4.OptServerIdentifier(net.IPv4(192, 168, 0, 1))),
		)
		_, _ = serverConn.WriteToUDP(plainOffer.ToBytes(), peer)

		// Then send a ProxyDHCP offer with bootfile directly included.
		proxyOffer, _ := dhcpv4.NewReplyFromRequest(req,
			dhcpv4.WithMessageType(dhcpv4.MessageTypeOffer),
			dhcpv4.WithYourIP(net.IPv4zero),
			dhcpv4.WithServerIP(proxyIP),
			dhcpv4.WithOption(dhcpv4.OptServerIdentifier(proxyIP)),
			dhcpv4.WithOption(dhcpv4.OptClassIdentifier("PXEClient")),
		)
		proxyOffer.BootFileName = "http://192.168.0.5/netboot.ipxe"
		_, _ = serverConn.WriteToUDP(proxyOffer.ToBytes(), peer)
	}()

	discClient, err := nclient4.NewWithConn(
		clientConn,
		mac,
		nclient4.WithServerAddr(serverConn.LocalAddr().(*net.UDPAddr)),
		nclient4.WithTimeout(2*time.Second),
		nclient4.WithRetry(1),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer discClient.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pkt, err := proxyDHCP4WithClients(ctx, nil, clientIP, discClient, func(net.IP) (*nclient4.Client, error) {
		t.Fatal("should not open port 4011 client when DHCPOFFER already includes BootFileName")
		return nil, nil
	})
	if err != nil {
		t.Fatalf("proxyDHCP4WithClients() error = %v", err)
	}

	got, err := pkt.Boot()
	if err != nil {
		t.Fatalf("Boot() error = %v", err)
	}
	if want := "http://192.168.0.5/netboot.ipxe"; got.String() != want {
		t.Errorf("Boot() = %q, want %q", got.String(), want)
	}
}

func TestProxyDHCP4Port4011(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}
	clientIP := net.IPv4(192, 168, 0, 10)
	proxyIP := net.IPv4(192, 168, 0, 5)

	discServerConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer discServerConn.Close()

	proxy4011Conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer proxy4011Conn.Close()

	discClientConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer discClientConn.Close()

	reqClientConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer reqClientConn.Close()

	// Stage 1: UDP 67 ProxyDHCP offer with PXEClient and no BootFileName.
	go func() {
		buf := make([]byte, 1500)
		n, peer, err := discServerConn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		req, err := dhcpv4.FromBytes(buf[:n])
		if err != nil {
			return
		}
		if !strings.HasPrefix(req.ClassIdentifier(), "PXEClient:") {
			return
		}
		offer, _ := dhcpv4.NewReplyFromRequest(req,
			dhcpv4.WithMessageType(dhcpv4.MessageTypeOffer),
			dhcpv4.WithYourIP(net.IPv4zero),
			dhcpv4.WithOption(dhcpv4.OptServerIdentifier(proxyIP)),
			dhcpv4.WithOption(dhcpv4.OptClassIdentifier("PXEClient")),
		)
		_, _ = discServerConn.WriteToUDP(offer.ToBytes(), peer)
	}()

	// Stage 2: UDP 4011 unicast DHCPREQUEST -> DHCPACK with BootFileName.
	go func() {
		buf := make([]byte, 1500)
		n, peer, err := proxy4011Conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		req, err := dhcpv4.FromBytes(buf[:n])
		if err != nil {
			return
		}
		if req.MessageType() != dhcpv4.MessageTypeRequest || !req.ClientIPAddr.Equal(clientIP) {
			return
		}
		ack, _ := dhcpv4.NewReplyFromRequest(req,
			dhcpv4.WithMessageType(dhcpv4.MessageTypeAck),
			dhcpv4.WithServerIP(proxyIP),
			dhcpv4.WithOption(dhcpv4.OptServerIdentifier(proxyIP)),
			dhcpv4.WithOption(dhcpv4.OptClassIdentifier("PXEClient")),
		)
		ack.BootFileName = "http://192.168.0.5/netboot.ipxe"
		_, _ = proxy4011Conn.WriteToUDP(ack.ToBytes(), peer)
	}()

	discClient, err := nclient4.NewWithConn(
		discClientConn,
		mac,
		nclient4.WithServerAddr(discServerConn.LocalAddr().(*net.UDPAddr)),
		nclient4.WithTimeout(2*time.Second),
		nclient4.WithRetry(1),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer discClient.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var gotServerIP net.IP
	pkt, err := proxyDHCP4WithClients(ctx, nil, clientIP, discClient, func(serverIP net.IP) (*nclient4.Client, error) {
		gotServerIP = serverIP
		return nclient4.NewWithConn(
			reqClientConn,
			mac,
			nclient4.WithServerAddr(proxy4011Conn.LocalAddr().(*net.UDPAddr)),
			nclient4.WithTimeout(2*time.Second),
			nclient4.WithRetry(1),
		)
	})
	if err != nil {
		t.Fatalf("proxyDHCP4WithClients() error = %v", err)
	}

	if !gotServerIP.Equal(proxyIP) {
		t.Errorf("port 4011 serverIP = %v, want %v", gotServerIP, proxyIP)
	}
	got, err := pkt.Boot()
	if err != nil {
		t.Fatalf("Boot() error = %v", err)
	}
	if want := "http://192.168.0.5/netboot.ipxe"; got.String() != want {
		t.Errorf("Boot() = %q, want %q", got.String(), want)
	}
}
