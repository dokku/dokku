package ports

import (
	"testing"
)

func TestParsePortMapStringAcceptsSchemes(t *testing.T) {
	portMaps, err := parsePortMapString("http:80:5000 https:443:5000 udp:53:53 grpc+h2c:8080:8080")
	if err != nil {
		t.Fatalf("parsePortMapString returned error: %v", err)
	}
	if len(portMaps) != 4 {
		t.Fatalf("expected 4 port maps, got %d", len(portMaps))
	}
	if portMaps[3].Scheme != "grpc+h2c" || portMaps[3].HostPort != 8080 || portMaps[3].ContainerPort != 8080 {
		t.Errorf("unexpected port map %+v", portMaps[3])
	}
}

func TestParsePortMapStringRejectsInvalidSchemes(t *testing.T) {
	cases := []string{
		"HTTP:80:5000",
		"1http:80:5000",
		"*http:80:5000",
		"ht\rtp:80:5000",
		"ht\ttp:80:5000",
		"{http}:80:5000",
		":80:5000",
	}
	for _, value := range cases {
		if _, err := parsePortMapString(value); err == nil {
			t.Errorf("parsePortMapString(%q) accepted an invalid scheme", value)
		}
	}
}
