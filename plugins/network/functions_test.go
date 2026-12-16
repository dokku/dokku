package network

import (
	"testing"
)

func TestIsValidNetworkName(t *testing.T) {
	for _, name := range []string{"bridge", "host", "none", "global-network", "my_net.1", "a"} {
		if !isValidNetworkName(name) {
			t.Fatalf("expected %q to be accepted", name)
		}
	}

	for _, name := range []string{"", "x --privileged", "container:abc", "-net", ".net", "net'", "net\"", "net\\x", "net\nother"} {
		if isValidNetworkName(name) {
			t.Fatalf("expected %q to be refused", name)
		}
	}
}
