// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"strings"
	"testing"
)

var sharedHubEnv = []string{
	"MUXD_HUB_PUBLIC_ORIGIN", "MUXD_HUB_OIDC_ISSUER", "MUXD_HUB_OIDC_CLIENT_ID", "MUXD_HUB_OIDC_OWNER_SUBJECT",
	"MUXD_HUB_OIDC_CLIENT_SECRET",
}

func TestSharedHubConfig(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		wantMissing []string
		wantOIDC    bool
	}{
		{name: "requires the public origin", wantMissing: []string{"MUXD_HUB_PUBLIC_ORIGIN"}},
		{
			name: "uses password accounts when only the origin is set",
			env:  map[string]string{"MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example"},
		},
		{
			name:        "lists the missing OIDC settings once any is set",
			env:         map[string]string{"MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example", "MUXD_HUB_OIDC_CLIENT_SECRET": "fixture-secret"},
			wantMissing: []string{"MUXD_HUB_OIDC_ISSUER", "MUXD_HUB_OIDC_CLIENT_ID", "MUXD_HUB_OIDC_OWNER_SUBJECT"},
		},
		{
			name:        "lists the origin and other OIDC settings for a partial OIDC configuration",
			env:         map[string]string{"MUXD_HUB_OIDC_ISSUER": "https://issuer.example"},
			wantMissing: []string{"MUXD_HUB_PUBLIC_ORIGIN", "MUXD_HUB_OIDC_CLIENT_ID", "MUXD_HUB_OIDC_OWNER_SUBJECT"},
		},
		{
			name: "uses OIDC for a complete configuration",
			env: map[string]string{
				"MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example", "MUXD_HUB_OIDC_ISSUER": "https://issuer.example",
				"MUXD_HUB_OIDC_CLIENT_ID": "fixture-client", "MUXD_HUB_OIDC_OWNER_SUBJECT": "fixture-owner",
			},
			wantOIDC: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range sharedHubEnv {
				t.Setenv(name, tc.env[name])
			}
			settings, err := sharedHubConfig()
			if len(tc.wantMissing) == 0 {
				if err != nil || settings.origin != "https://hub.example" {
					t.Fatalf("sharedHubConfig() = %+v, %v", settings, err)
				}
				if got := settings.oidc != nil; got != tc.wantOIDC {
					t.Fatalf("OIDC mode = %v, want %v", got, tc.wantOIDC)
				}
				if tc.wantOIDC && settings.oidc.OwnerSubject != "fixture-owner" {
					t.Fatalf("OIDC owner = %q", settings.oidc.OwnerSubject)
				}
				return
			}
			if err == nil {
				t.Fatal("sharedHubConfig() accepted an incomplete configuration")
			}
			for _, name := range tc.wantMissing {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error %q does not name %s", err, name)
				}
			}
			if strings.Contains(err.Error(), "fixture-secret") {
				t.Error("error exposed the client secret")
			}
		})
	}
}
