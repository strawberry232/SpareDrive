package main

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"
)

// Android supplies A/AAAA resolution through libc. Go's SRV/TXT lookups
// instead expect resolv.conf, which stock Android does not provide.
func init() {
	var resolvers []string
	for _, value := range strings.Split(os.Getenv("SPAREDRIVE_DNS"), ",") {
		ip, err := netip.ParseAddr(value)
		if err == nil && ip.IsGlobalUnicast() {
			resolvers = append(resolvers, net.JoinHostPort(ip.String(), "53"))
		}
	}
	if len(resolvers) == 0 {
		return
	}
	net.DefaultResolver.Dial = func(ctx context.Context, network, fallback string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: 3 * time.Second}
		index := 0
		if len(resolvers) > 1 && strings.HasPrefix(fallback, "[::1]") {
			index = 1
		}
		return dialer.DialContext(ctx, network, resolvers[index])
	}
}
