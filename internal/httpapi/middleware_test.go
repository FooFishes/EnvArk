package httpapi

import "testing"

func TestParseTrustedProxies(t *testing.T) {
	p, err := ParseTrustedProxies(" 10.0.0.0/8, ,192.168.1.0/24,::1/128 ")
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 3 {
		t.Fatalf("got %d prefixes, want 3", len(p))
	}
	if _, err := ParseTrustedProxies("10.0.0.1"); err == nil {
		t.Fatal("a bare address was accepted")
	}
	if p, err := ParseTrustedProxies(""); err != nil || len(p) != 0 {
		t.Fatalf("empty list: %v %v", p, err)
	}
}

func TestClientIP(t *testing.T) {
	proxies, err := ParseTrustedProxies("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		proxies TrustedProxies
		remote  string
		xff     string
		want    string
	}{
		{"no proxies ignores header", nil, "203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},
		{"untrusted peer ignores header", proxies, "203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},
		{"trusted peer without header", proxies, "10.1.2.3:5000", "", "10.1.2.3"},
		{"trusted peer uses last hop", proxies, "10.1.2.3:5000", "1.2.3.4", "1.2.3.4"},
		{"skips trusted hops", proxies, "10.1.2.3:5000", "1.2.3.4, 10.9.9.9", "1.2.3.4"},
		{"spoofed left entries are ignored", proxies, "10.1.2.3:5000", "6.6.6.6, 1.2.3.4", "1.2.3.4"},
		{"all hops trusted returns the first", proxies, "10.1.2.3:5000", "10.5.5.5, 10.9.9.9", "10.5.5.5"},
		{"garbage hop stops at the peer", proxies, "10.1.2.3:5000", "nonsense", "10.1.2.3"},
		{"ipv4-mapped peer", proxies, "[::ffff:10.1.2.3]:5000", "1.2.3.4", "1.2.3.4"},
		{"no port", nil, "203.0.113.9", "", "203.0.113.9"},
	}
	for _, c := range cases {
		if got := c.proxies.ClientIP(c.remote, c.xff); got != c.want {
			t.Errorf("%s: ClientIP(%q, %q) = %q, want %q", c.name, c.remote, c.xff, got, c.want)
		}
	}
}
