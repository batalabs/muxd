// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// passwordIssuer is the member issuer for built-in username/password accounts.
const passwordIssuer = "muxd:password"

// argon2Params are the argon2id cost settings. They are stored with every
// hash, so raising the defaults later does not invalidate existing passwords.
type argon2Params struct {
	memory  uint32 // KiB
	time    uint32
	threads uint8
	keyLen  uint32
}

var defaultArgon2Params = argon2Params{memory: 64 * 1024, time: 3, threads: 2, keyLen: 32}

const argon2SaltLen = 16

var errMalformedHash = errors.New("malformed password hash")

// formError is a message shown to the person filling in a form.
type formError string

func (e formError) Error() string { return string(e) }

// hashPassword returns a PHC string: $argon2id$v=19$m=65536,t=3,p=2$<salt>$<hash>.
func hashPassword(password string, p argon2Params) (string, error) {
	salt := make([]byte, argon2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, p.time, p.memory, p.threads, p.keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.memory, p.time, p.threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// parsePasswordHash reads the parameters, salt and key from a PHC string.
// Bounds keep a corrupted row from demanding unbounded memory or time.
func parsePasswordHash(encoded string) (argon2Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return argon2Params{}, nil, nil, errMalformedHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return argon2Params{}, nil, nil, errMalformedHash
	}
	var p argon2Params
	if n, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil || n != 3 {
		return argon2Params{}, nil, nil, errMalformedHash
	}
	if p.threads == 0 || p.time == 0 || p.time > 64 || p.memory < 8*uint32(p.threads) || p.memory > 4*1024*1024 {
		return argon2Params{}, nil, nil, errMalformedHash
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return argon2Params{}, nil, nil, errMalformedHash
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > 128 {
		return argon2Params{}, nil, nil, errMalformedHash
	}
	p.keyLen = uint32(len(key))
	return p, salt, key, nil
}

// verifyPassword reports whether password matches the stored PHC hash.
func verifyPassword(password, encoded string) (bool, error) {
	p, salt, key, err := parsePasswordHash(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, p.time, p.memory, p.threads, p.keyLen)
	return subtle.ConstantTimeCompare(got, key) == 1, nil
}

// dummyPasswordSalt is used for the decoy hash run on an unknown username, so
// a sign-in costs the same whether or not the account exists.
var dummyPasswordSalt = []byte("muxd-dummy-salt!")

func burnPasswordHash(password string, p argon2Params) {
	_ = argon2.IDKey([]byte(password), dummyPasswordSalt, p.time, p.memory, p.threads, p.keyLen)
}

// normalizeUsername lowercases a username and checks its shape:
// 3 to 32 characters of [a-z0-9._-], starting with a letter or digit.
func normalizeUsername(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if len(name) < 3 || len(name) > 32 {
		return "", formError("Username must be 3 to 32 characters.")
	}
	for i, c := range name {
		alnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !alnum {
			return "", formError("Username must start with a letter or digit.")
		}
		if !alnum && c != '.' && c != '_' && c != '-' {
			return "", formError("Username may contain only letters, digits, dots, underscores and hyphens.")
		}
	}
	return name, nil
}

// checkPassword applies the password policy: 12 to 256 characters and not the
// username. There are deliberately no composition rules.
func checkPassword(password, confirm, username string) error {
	n := utf8.RuneCountInString(password)
	switch {
	case n < 12:
		return formError("Password must be at least 12 characters.")
	case n > 256:
		return formError("Password must be at most 256 characters.")
	case strings.EqualFold(password, username):
		return formError("Password must not be the same as the username.")
	case subtle.ConstantTimeCompare([]byte(password), []byte(confirm)) != 1:
		return formError("The passwords do not match.")
	}
	return nil
}
