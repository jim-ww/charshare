package network

import (
	"net/netip"
	"testing"
)

func TestScopes(t *testing.T) {
	for _, test := range []struct {
		settings          Settings
		read, publish, ai Scope
	}{
		{Settings{Mode: Offline}, Nowhere, Nowhere, ThisComputer},
		{Settings{Mode: Offline, RemoteAI: true}, Nowhere, Nowhere, ThisComputer},
		{Settings{Mode: Download}, Anywhere, Nowhere, LocalNetwork},
		{Settings{Mode: Download, RemoteAI: true}, Anywhere, Nowhere, Anywhere},
		{Settings{Mode: Full}, Anywhere, Anywhere, Anywhere},
		{Settings{}, Nowhere, Nowhere, Nowhere},
		{Settings{Mode: "typo"}, Nowhere, Nowhere, Nowhere},
	} {
		p := NewPolicy(test.settings)
		if p.Scope(Read) != test.read || p.Scope(Publish) != test.publish || p.Scope(AI) != test.ai {
			t.Errorf("%+v: %d %d %d", test.settings, p.Scope(Read), p.Scope(Publish), p.Scope(AI))
		}
		for _, unknown := range []Purpose{0, 99} {
			if p.Scope(unknown) != Nowhere {
				t.Errorf("%+v allows unknown purpose %d", test.settings, unknown)
			}
		}
	}
}

func TestAddresses(t *testing.T) {
	for address, want := range map[string]Scope{
		"127.0.0.1": ThisComputer, "127.9.9.9": ThisComputer, "::1": ThisComputer, "::ffff:127.0.0.1": ThisComputer,
		"192.168.1.5": LocalNetwork, "10.0.0.1": LocalNetwork, "172.16.0.1": LocalNetwork, "fd00::1": LocalNetwork,
		"169.254.1.1": LocalNetwork, "fe80::1": LocalNetwork, "::ffff:192.168.1.5": LocalNetwork,
		"8.8.8.8": Anywhere, "172.32.0.1": Anywhere, "2606:4700::1": Anywhere, "::ffff:8.8.8.8": Anywhere, "0.0.0.0": Anywhere,
	} {
		ip := netip.MustParseAddr(address)
		for scope := Nowhere; scope <= Anywhere; scope++ {
			if got := scope.contains(ip); got != (scope >= want) {
				t.Errorf("%s in scope %d: %v", address, scope, got)
			}
		}
	}
}
