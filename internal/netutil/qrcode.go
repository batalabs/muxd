// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package netutil

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	qrcode "github.com/skip2/go-qrcode"
)

// ConnectionInfo holds the data encoded in QR codes for mobile connections.
type ConnectionInfo struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// GenerateQRCode creates a QR code PNG containing connection info.
// The connection info is JSON-encoded and then base64-encoded for safe scanning.
func GenerateQRCode(host string, port int, token string, size int) ([]byte, error) {
	info := ConnectionInfo{
		Host:  host,
		Port:  port,
		Token: token,
	}
	data, err := json.Marshal(info)
	if err != nil {
		return nil, fmt.Errorf("marshal connection info: %w", err)
	}

	encoded := base64.StdEncoding.EncodeToString(data)

	png, err := qrcode.Encode(encoded, qrcode.Medium, size)
	if err != nil {
		return nil, fmt.Errorf("generate QR code: %w", err)
	}
	return png, nil
}

// GenerateQRCodeASCII creates an ASCII art QR code for terminal display.
func GenerateQRCodeASCII(host string, port int, token string) (string, error) {
	info := ConnectionInfo{
		Host:  host,
		Port:  port,
		Token: token,
	}
	data, err := json.Marshal(info)
	if err != nil {
		return "", fmt.Errorf("marshal connection info: %w", err)
	}

	encoded := base64.StdEncoding.EncodeToString(data)

	qr, err := qrcode.New(encoded, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("generate QR code: %w", err)
	}

	return qr.ToSmallString(false), nil
}
