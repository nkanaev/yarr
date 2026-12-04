package main

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

// dnsServerAddr normalises a YARR_DNS value ("1.1.1.1", "1.1.1.1:53",
// "2606:4700:4700::1111", "[2606:4700:4700::1111]:53") to host:port.
// An empty value means "no override".
func dnsServerAddr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(raw); err == nil {
		return raw
	}
	return net.JoinHostPort(strings.Trim(raw, "[]"), "53")
}

// Termux/Android has no /etc/resolv.conf, so Go's built-in resolver cannot find
// the LAN gateway's DNS. Setting YARR_DNS (e.g. 1.1.1.1:53) makes the default
// resolver query that server over UDP instead. Unset (the default, e.g. on
// macOS/Linux/Windows) leaves the system resolver untouched.
func init() {
	server := dnsServerAddr(os.Getenv("YARR_DNS"))
	if server == "" {
		return
	}
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			return d.DialContext(ctx, "udp", server)
		},
	}
}
