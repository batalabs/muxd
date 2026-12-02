// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// ConnectionQRCode gets mobile pairing data from the currently connected daemon.
func (c *DaemonClient) ConnectionQRCode(rotate bool) (string, error) {
	base, err := url.Parse(c.BaseURL())
	if err != nil || base.Hostname() == "" {
		return "", fmt.Errorf("invalid worker origin")
	}
	if base.Path != "" && base.Path != "/" {
		return "", fmt.Errorf("mobile QR pairing works only on a direct worker connection, not through a Hub")
	}
	if base.Scheme != "http" {
		return "", fmt.Errorf("mobile QR pairing requires a direct HTTP origin")
	}

	origin := strings.TrimRight(base.String(), "/")
	if rotate {
		req, err := http.NewRequest(http.MethodPost, origin+"/api/qrcode/regenerate", nil)
		if err != nil {
			return "", err
		}
		res, err := c.do(req)
		if err != nil {
			return "", fmt.Errorf("rotate worker token: %w", err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return "", fmt.Errorf("rotate worker token: HTTP %d", res.StatusCode)
		}
		var response struct {
			Token string
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&response); err != nil || strings.TrimSpace(response.Token) == "" {
			return "", fmt.Errorf("worker returned an invalid token rotation response")
		}
		c.SetAuthToken(response.Token)
	}

	query := url.Values{"format": {"ascii"}}
	host := base.Hostname()
	if !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
		query.Set("host", host)
		port := base.Port()
		if port == "" {
			port = "80"
		}
		query.Set("port", port)
	}
	req, err := http.NewRequest(http.MethodGet, origin+"/api/qrcode?"+query.Encode(), nil)
	if err != nil {
		return "", err
	}
	res, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("fetch worker QR: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch worker QR: HTTP %d", res.StatusCode)
	}
	const maxQR = 64 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, maxQR+1))
	if err != nil {
		return "", fmt.Errorf("read worker QR: %w", err)
	}
	if len(body) == 0 || len(body) > maxQR {
		return "", fmt.Errorf("invalid worker QR response size")
	}
	return string(body), nil
}
