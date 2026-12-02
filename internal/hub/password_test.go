// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"strings"
	"testing"
)

// fastArgon2Params keeps handler tests quick; the format and code path are the same.
var fastArgon2Params = argon2Params{memory: 1024, time: 1, threads: 1, keyLen: 32}

func TestHashPassword(t *testing.T) {
	stored, err := hashPassword("correct horse battery", fastArgon2Params)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		password string
		want     bool
	}{
		{name: "accepts the same password", password: "correct horse battery", want: true},
		{name: "rejects a different password", password: "correct horse batterY"},
		{name: "rejects an empty password", password: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := verifyPassword(tc.password, stored)
			if err != nil || got != tc.want {
				t.Fatalf("verifyPassword() = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	t.Run("uses a fresh salt for every hash", func(t *testing.T) {
		again, err := hashPassword("correct horse battery", fastArgon2Params)
		if err != nil || again == stored {
			t.Fatal("two hashes of one password are identical")
		}
	})
}

func TestHashPasswordDefaultFormat(t *testing.T) {
	stored, err := hashPassword("correct horse battery", defaultArgon2Params)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("hash %q does not use the documented PHC parameters", stored)
	}
	p, salt, key, err := parsePasswordHash(stored)
	if err != nil || p != defaultArgon2Params || len(salt) != 16 || len(key) != 32 {
		t.Fatalf("parsePasswordHash() = %+v, %d, %d, %v", p, len(salt), len(key), err)
	}
}

func TestParsePasswordHash(t *testing.T) {
	const salt, key = "c2FsdHNhbHRzYWx0c2FsdA", "a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U"
	t.Run("reads raised parameters", func(t *testing.T) {
		p, _, _, err := parsePasswordHash("$argon2id$v=19$m=131072,t=4,p=4$" + salt + "$" + key)
		want := argon2Params{memory: 131072, time: 4, threads: 4, keyLen: 32}
		if err != nil || p != want {
			t.Fatalf("parsePasswordHash() = %+v, %v; want %+v", p, err, want)
		}
	})
	malformed := []struct{ name, hash string }{
		{"empty", ""},
		{"argon2i variant", "$argon2i$v=19$m=65536,t=3,p=2$" + salt + "$" + key},
		{"wrong version", "$argon2id$v=16$m=65536,t=3,p=2$" + salt + "$" + key},
		{"missing parameter", "$argon2id$v=19$m=65536,t=3$" + salt + "$" + key},
		{"zero threads", "$argon2id$v=19$m=65536,t=3,p=0$" + salt + "$" + key},
		{"huge memory", "$argon2id$v=19$m=99999999,t=3,p=2$" + salt + "$" + key},
		{"bad salt", "$argon2id$v=19$m=65536,t=3,p=2$!!!$" + key},
		{"short key", "$argon2id$v=19$m=65536,t=3,p=2$" + salt + "$a2V5"},
		{"extra field", "$argon2id$v=19$m=65536,t=3,p=2$" + salt + "$" + key + "$x"},
	}
	for _, tc := range malformed {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			if _, _, _, err := parsePasswordHash(tc.hash); !errors.Is(err, errMalformedHash) {
				t.Fatalf("parsePasswordHash(%q) error = %v", tc.hash, err)
			}
			if ok, err := verifyPassword("anything at all", tc.hash); ok || err == nil {
				t.Fatal("verifyPassword accepted a malformed hash")
			}
		})
	}
}

func TestNormalizeUsername(t *testing.T) {
	tests := []struct {
		name, input, want string
		wantErr           bool
	}{
		{name: "lowercases", input: "Alice", want: "alice"},
		{name: "trims spaces", input: "  bob.smith ", want: "bob.smith"},
		{name: "allows digits first", input: "7of9", want: "7of9"},
		{name: "allows dot underscore hyphen", input: "a.b_c-d", want: "a.b_c-d"},
		{name: "allows 32 characters", input: strings.Repeat("a", 32), want: strings.Repeat("a", 32)},
		{name: "rejects 2 characters", input: "ab", wantErr: true},
		{name: "rejects 33 characters", input: strings.Repeat("a", 33), wantErr: true},
		{name: "rejects a leading dot", input: ".alice", wantErr: true},
		{name: "rejects a leading hyphen", input: "-alice", wantErr: true},
		{name: "rejects spaces inside", input: "al ice", wantErr: true},
		{name: "rejects an at sign", input: "alice@example", wantErr: true},
		{name: "rejects non-ASCII letters", input: "jösé", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeUsername(tc.input)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("normalizeUsername(%q) = %q, %v", tc.input, got, err)
			}
		})
	}
}

func TestCheckPassword(t *testing.T) {
	tests := []struct {
		name, password, confirm, username string
		wantErr                           bool
	}{
		{name: "accepts 12 characters", password: "abcdefghijkl", confirm: "abcdefghijkl", username: "alice"},
		{name: "accepts 256 characters", password: strings.Repeat("x", 256), confirm: strings.Repeat("x", 256), username: "alice"},
		{name: "counts characters, not bytes", password: "ééééééééééé", confirm: "ééééééééééé", username: "alice", wantErr: true},
		{name: "accepts no composition rules", password: "aaaaaaaaaaaa", confirm: "aaaaaaaaaaaa", username: "alice"},
		{name: "rejects 11 characters", password: "abcdefghijk", confirm: "abcdefghijk", username: "alice", wantErr: true},
		{name: "rejects 257 characters", password: strings.Repeat("x", 257), confirm: strings.Repeat("x", 257), username: "alice", wantErr: true},
		{name: "rejects the username", password: "AliceExample", confirm: "AliceExample", username: "aliceexample", wantErr: true},
		{name: "rejects a mismatched confirmation", password: "abcdefghijkl", confirm: "abcdefghijkm", username: "alice", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkPassword(tc.password, tc.confirm, tc.username); (err != nil) != tc.wantErr {
				t.Fatalf("checkPassword() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
