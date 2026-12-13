package proxy

import (
	"testing"
)

func TestValidatePath(t *testing.T) {
	t.Parallel()

	valid := []string{"/api", "/api/v0", "/api/v0/admin", "/a.b~c", "/%20x", "/web_socket"}
	for _, path := range valid {
		if err := ValidatePath(path); err != nil {
			t.Errorf("ValidatePath(%q) returned error: %v", path, err)
		}
	}

	invalid := []string{"", "/", "api", "/api/", "//api", "/api//v0", "/a`b", "/a b", "/a;b", "/a{b}", "/a\nb", "/a'b", "/a$b"}
	for _, path := range invalid {
		if err := ValidatePath(path); err == nil {
			t.Errorf("ValidatePath(%q) accepted an invalid path", path)
		}
	}
}

func TestDecodeRouteRejectsInvalidStoredValues(t *testing.T) {
	t.Parallel()

	route, err := DecodeRoute("/api", "api:5000:1")
	if err != nil {
		t.Fatalf("DecodeRoute returned error: %v", err)
	}
	if route.Process != "api" || route.Port != 5000 || !route.StripPrefix {
		t.Errorf("unexpected route %+v", route)
	}

	if _, err := DecodeRoute("/api\nother", "api:5000"); err == nil {
		t.Error("expected a stored path with a newline to be rejected")
	}
	if _, err := DecodeRoute("/api", "api other:5000"); err == nil {
		t.Error("expected a stored process with a space to be rejected")
	}
}
