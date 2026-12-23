package common

import "testing"

func TestValidateIPList(t *testing.T) {
	valid := []string{
		"127.0.0.1",
		"0.0.0.0",
		"127.0.0.1,10.0.0.2",
		"::1",
		"[::1]",
		"127.0.0.1,::1",
		"127.0.0.1,[fd00::2]",
	}
	for _, value := range valid {
		if err := ValidateIPList(value); err != nil {
			t.Errorf("ValidateIPList(%q) returned error: %v", value, err)
		}
	}

	invalid := []string{
		"",
		",",
		"127.0.0.1,",
		",127.0.0.1",
		"localhost",
		"127.0.0.1,localhost",
		"127.0.0.1, 10.0.0.2",
		"127.0.0.1;10.0.0.2",
		"[127.0.0.1]",
		"[::1",
		"127.0.0.1:80",
	}
	for _, value := range invalid {
		if err := ValidateIPList(value); err == nil {
			t.Errorf("ValidateIPList(%q) returned no error", value)
		}
	}
}
