// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hubtrust

import (
	"strings"
	"testing"
)

func TestConnectCodeRoundTrip(t *testing.T) {
	fp := Fingerprint(newTestCA(t, "connect").cert)
	tests := []struct {
		name, origin, fingerprint string
	}{
		{"built-in CA", "https://192.168.1.10:4097", fp},
		{"tailnet name", "https://box.tail1234.ts.net", fp},
		{"publicly trusted, address only", "https://hub.example", ""},
		{"plain HTTP on a VPN", "http://100.64.0.7:4097", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code := EncodeConnectCode(tc.origin, tc.fingerprint)
			if !strings.HasPrefix(code, "muxd1:") || strings.ContainsAny(code, "+/= ") {
				t.Fatalf("code %q is not a muxd1: base64url code", code)
			}
			origin, fingerprint, err := DecodeConnectCode(code)
			if err != nil || origin != tc.origin || fingerprint != tc.fingerprint {
				t.Fatalf("decoded %q %q %v", origin, fingerprint, err)
			}
			if !IsConnectCode("  " + code + " ") {
				t.Fatal("IsConnectCode missed a code with spaces around it")
			}
		})
	}
}

func TestConnectCodeRejectsTypos(t *testing.T) {
	code := EncodeConnectCode("https://192.168.1.10:4097", Fingerprint(newTestCA(t, "typo").cert))
	flip := func(s string, i int) string {
		b := []byte(s)
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		return string(b)
	}
	tests := []struct{ name, code, want string }{
		{"one character changed", flip(code, len(code)/2), "checksum"},
		{"last character changed", flip(code, len(code)-1), ""},
		{"truncated", code[:len(code)-6], ""},
		{"future version", "muxd2:" + strings.TrimPrefix(code, "muxd1:"), "version"},
		{"not base64", "muxd1:%%%%", ""},
		{"empty", "muxd1:", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := DecodeConnectCode(tc.code)
			if err == nil {
				t.Fatal("a damaged code was accepted")
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestConnectCommand(t *testing.T) {
	fp := Fingerprint(newTestCA(t, "command").cert)
	got := ConnectCommand("https://192.168.1.10:4097", fp)
	want := "muxd setup https://192.168.1.10:4097 --fingerprint sha256:" + strings.ReplaceAll(fp, ":", "")
	if got != want {
		t.Fatalf("ConnectCommand = %q, want %q", got, want)
	}
	if normalized, err := NormalizeFingerprint("sha256:" + strings.ReplaceAll(fp, ":", "")); err != nil || normalized != fp {
		t.Fatalf("the printed fingerprint does not parse back: %v", err)
	}
	if got := ConnectCommand("https://hub.example", ""); got != "muxd setup https://hub.example" {
		t.Fatalf("ConnectCommand without a fingerprint = %q", got)
	}
}
