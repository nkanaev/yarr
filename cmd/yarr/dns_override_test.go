package main

import "testing"

func TestDNSServerAddr(t *testing.T) {
	for raw, want := range map[string]string{
		"":                          "",
		"  ":                        "",
		"1.1.1.1":                   "1.1.1.1:53",
		"1.1.1.1:5353":              "1.1.1.1:5353",
		"2606:4700:4700::1111":      "[2606:4700:4700::1111]:53",
		"[2606:4700:4700::1111]":    "[2606:4700:4700::1111]:53",
		"[2606:4700:4700::1111]:53": "[2606:4700:4700::1111]:53",
	} {
		if got := dnsServerAddr(raw); got != want {
			t.Errorf("dnsServerAddr(%q) = %q, want %q", raw, got, want)
		}
	}
}
