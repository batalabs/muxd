// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import "testing"

func TestPreferences_Suggestions(t *testing.T) {
	tests := []struct {
		value    string
		wantHide bool
		wantErr  bool
	}{
		{"off", true, false},
		{"false", true, false},
		{"on", false, false},
		{"true", false, false},
		{"maybe", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.value, func(t *testing.T) {
			p := DefaultPreferences()
			err := p.Set("suggestions", tc.value)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if tc.wantErr {
				return
			}
			if p.HideSuggestions != tc.wantHide {
				t.Errorf("HideSuggestions = %v, want %v", p.HideSuggestions, tc.wantHide)
			}
			if got, want := p.Get("suggestions"), map[bool]string{true: "false", false: "true"}[tc.wantHide]; got != want {
				t.Errorf("Get = %q, want %q", got, want)
			}
		})
	}
	if DefaultPreferences().HideSuggestions {
		t.Error("suggestions should be on by default")
	}
	found := false
	for _, k := range ValidConfigKeys() {
		found = found || k == "suggestions"
	}
	if !found {
		t.Error("suggestions is not a valid config key")
	}
}
