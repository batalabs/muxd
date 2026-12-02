// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hubtrust

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
)

// connectPrefix starts every connect code. The digit is the format version.
const connectPrefix = "muxd1:"

const connectChecksumLen = 4

// A connect code carries what a terminal needs to reach a Hub safely: its
// public address and, for a Hub with its own CA, the fingerprint to pin. It
// holds no secret. Layout before base64url: origin, then a zero byte and the
// 32-byte fingerprint when there is one, then the first 4 bytes of the
// SHA-256 of everything before them, so a mistyped code fails clearly.

// EncodeConnectCode returns the code for origin and fingerprint (canonical
// form, or empty for a Hub whose certificate the system's roots trust).
func EncodeConnectCode(origin, fingerprint string) string {
	payload := []byte(origin)
	if raw, err := fingerprintBytes(fingerprint); err == nil {
		payload = append(append(payload, 0), raw...)
	}
	sum := sha256.Sum256(payload)
	payload = append(payload, sum[:connectChecksumLen]...)
	return connectPrefix + base64.RawURLEncoding.EncodeToString(payload)
}

// IsConnectCode reports whether value looks like a connect code of any
// version, so callers can decode it instead of treating it as an address.
func IsConnectCode(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return strings.HasPrefix(value, "muxd") && strings.Contains(value, ":") && !strings.Contains(value, "://") &&
		len(value) > len(connectPrefix) && value[4] >= '0' && value[4] <= '9'
}

// DecodeConnectCode checks a connect code and returns the Hub origin and the
// fingerprint it carries (empty when it carries none).
func DecodeConnectCode(code string) (origin, fingerprint string, err error) {
	code = strings.TrimSpace(code)
	if !strings.HasPrefix(strings.ToLower(code), "muxd") || !IsConnectCode(code) {
		return "", "", errors.New("not a muxd connect code")
	}
	if !strings.HasPrefix(strings.ToLower(code), connectPrefix) {
		return "", "", errors.New("this connect code is from a newer muxd version; update muxd and try again")
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(code[len(connectPrefix):])
	if err != nil || len(payload) <= connectChecksumLen {
		return "", "", errors.New("the connect code is damaged or incomplete; copy it again from the Hub")
	}
	body, check := payload[:len(payload)-connectChecksumLen], payload[len(payload)-connectChecksumLen:]
	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:connectChecksumLen], check) {
		return "", "", errors.New("the connect code failed its checksum, so it was mistyped; copy it again from the Hub")
	}
	if i := bytes.IndexByte(body, 0); i >= 0 {
		if len(body)-i-1 != sha256.Size {
			return "", "", errors.New("the connect code is damaged; copy it again from the Hub")
		}
		fingerprint = formatFingerprint(body[i+1:])
		body = body[:i]
	}
	origin = string(body)
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", "", errors.New("the connect code does not contain a Hub address")
	}
	return origin, fingerprint, nil
}

// ConnectCommand is the command a new terminal runs to reach origin, with
// the fingerprint to pin when there is one.
func ConnectCommand(origin, fingerprint string) string {
	command := "muxd setup " + origin
	if raw, err := fingerprintBytes(fingerprint); err == nil {
		command += " --fingerprint sha256:" + strings.ToUpper(hex.EncodeToString(raw))
	}
	return command
}

func fingerprintBytes(fingerprint string) ([]byte, error) {
	if fingerprint == "" {
		return nil, errors.New("no fingerprint")
	}
	canonical, err := NormalizeFingerprint(fingerprint)
	if err != nil {
		return nil, err
	}
	return hex.DecodeString(strings.ReplaceAll(canonical, ":", ""))
}
