//go:build linux

package core

import "testing"

func TestParseHexAddr(t *testing.T) {
	ip, port, err := parseHexAddr("0100007F:0BB8")
	if err != nil || ip.String() != "127.0.0.1" || port != 3000 {
		t.Fatalf("got %v %d %v", ip, port, err)
	}
	ip, port, err = parseHexAddr("00000000000000000000000001000000:1F90")
	if err != nil || ip.String() != "::1" || port != 8080 {
		t.Fatalf("got %v %d %v", ip, port, err)
	}
	if _, _, err = parseHexAddr("garbage"); err == nil {
		t.Fatal("expected error")
	}
}

func TestScanRuns(t *testing.T) {
	if _, err := Scan(); err != nil {
		t.Fatal(err)
	}
}
