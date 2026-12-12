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

func TestValidatePublicHostBlocksNonPublicAndObfuscatedTargets(t *testing.T) {
	neverResolve := func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("resolver must not be called for literal IPs or disallowed local hostnames")
		return nil, nil
	}
	for _, host := range []string{
		"",
		"127.0.0.1",
		"127.0.0.1.",
		"::1",
		"169.254.169.254",
		"10.0.0.1",
		"100.100.100.200",
		"::ffff:127.0.0.1",
		"fe80::1%eth0",
		"2606:4700:4700::1111%eth0",
		"localhost",
		"LOCALHOST.",
		"sub.localhost",
		"metadata.google.internal",
		"printer.local",
		"svc.home.arpa",
		"redis",
		"2130706433",
		"0x7f000001",
		"127.1",
		"0177.0.0.1",
		"0x7f.0.0.1",
	} {
		err := validatePublicHost(context.Background(), host, neverResolve)
		if !errors.Is(err, ErrDisallowedDestination) {
			t.Fatalf("expected ErrDisallowedDestination for %q, got %v", host, err)
		}
	}

	for _, okIP := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if err := validatePublicHost(context.Background(), okIP, neverResolve); err != nil {
			t.Fatalf("expected public literal %q to pass, got %v", okIP, err)
		}
	}

	if err := validatePublicHost(context.Background(), "rebind.example", func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("169.254.169.254")}, nil
	}); !errors.Is(err, ErrDisallowedDestination) {
		t.Fatalf("expected mixed public/private DNS answer to fail with ErrDisallowedDestination, got %v", err)
	}

	if err := validatePublicHost(context.Background(), "public.example", func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}); err != nil {
		t.Fatalf("expected public domain to pass, got %v", err)
	}
}
