package webhooks

import (
	"net/netip"
	"testing"
)

func TestAddrAllowed(t *testing.T) {
	for addr, want := range map[string][2]bool{ // [strict, allowPrivate]
		"93.184.216.34":          {true, true},
		"2606:4700::1111":        {true, true},
		"127.0.0.1":              {false, true},
		"::1":                    {false, true},
		"10.1.2.3":               {false, true},
		"172.16.0.1":             {false, true},
		"192.168.1.10":           {false, true},
		"100.64.0.1":             {false, true},
		"fd00::1":                {false, true},
		"169.254.169.254":        {false, false}, // cloud metadata
		"fe80::1":                {false, false},
		"0.0.0.0":                {false, false},
		"::":                     {false, false},
		"224.0.0.1":              {false, false},
		"::ffff:127.0.0.1":       {false, true},
		"::ffff:169.254.169.254": {false, false},
	} {
		ip := netip.MustParseAddr(addr)
		if got := addrAllowed(ip, false); got != want[0] {
			t.Errorf("%s strict = %v", addr, got)
		}
		if got := addrAllowed(ip, true); got != want[1] {
			t.Errorf("%s allowPrivate = %v", addr, got)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://hooks.example.com/x?y=1": true,
		"http://n8n.example:5678/webhook": true,
		"ftp://example.com":               false,
		"https://":                        false,
		"example.com/hook":                false,
		"https://user:pw@example.com":     false,
		"http://127.0.0.1:8080/":          false,
		"http://[::1]/":                   false,
		"http://localhost:3000/":          false,
		"http://169.254.169.254/latest":   false,
	} {
		if _, err := checkURL(raw, false); (err == nil) != ok {
			t.Errorf("%s: err = %v", raw, err)
		}
	}
	if _, err := checkURL("http://192.168.1.5:5678/hook", true); err != nil {
		t.Errorf("LAN with allowPrivate: %v", err)
	}
	if _, err := checkURL("http://169.254.169.254/", true); err == nil {
		t.Error("metadata allowed with allowPrivate")
	}
	if u, _ := checkURL("  https://example.com/a#frag ", false); u != "https://example.com/a" {
		t.Errorf("cleaned = %q", u)
	}
}
