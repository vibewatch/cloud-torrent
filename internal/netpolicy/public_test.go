package netpolicy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

func TestPublicDialRejectsEveryNonPublicAnswerBeforeConnecting(t *testing.T) {
	for _, address := range []string{"0.1.2.3", "127.0.0.1", "::1", "10.0.0.1", "169.254.169.254", "::ffff:127.0.0.1", "100.64.0.1", "64:ff9b::7f00:1", "100::1", "2001:2::1", "2001:10::1"} {
		t.Run(address, func(t *testing.T) {
			_, err := dialPublic(context.Background(), "tcp", "example.org:80",
				func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr(address)}, nil
				},
				func(context.Context, string, string) (net.Conn, error) {
					t.Fatal("private or mixed DNS answers reached the dialer")
					return nil, nil
				})
			if err == nil {
				t.Fatal("unsafe destination accepted")
			}
		})
	}
}

func TestPublicDialPinsResolvedAddressesAndPreservesFailures(t *testing.T) {
	want := errors.New("connection refused")
	resolved, dialed := 0, 0
	_, err := dialPublic(context.Background(), "tcp", "example.org:443",
		func(context.Context, string, string) ([]netip.Addr, error) {
			resolved++
			return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")}, nil
		},
		func(_ context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != []string{"8.8.8.8:443", "1.1.1.1:443"}[dialed] {
				t.Fatalf("hostname resolved again or wrong address dialed: %s %s", network, address)
			}
			dialed++
			return nil, want
		})
	if !errors.Is(err, want) || resolved != 1 || dialed != 2 {
		t.Fatalf("lost resolution/dial semantics: %d %d %v", resolved, dialed, err)
	}
}
