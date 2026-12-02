// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
	"github.com/zalando/go-keyring"
)

const cliKeyringService = "muxd Hub login"

// RunAccountCLI handles sign-in commands and leaves runtime output on stderr
// available for progress notices. Credentials go to the OS keyring, or to a
// private file in the muxd config dir when no keyring is available.
func RunAccountCLI(command string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		printAccountUsage(command, stdout)
		return 0
	}
	var trust hubTrustOptions
	if command == "login" {
		var err error
		if args, trust, err = parseTrustFlags(args); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
		trust.in = os.Stdin
	}
	headless := len(args) > 0 && args[0] == "--headless" && command == "login"
	if headless {
		args = args[1:]
	}
	if len(args) > 1 || (command == "login" && len(args) != 1) || (len(args) > 0 && strings.HasPrefix(args[0], "-")) {
		printAccountUsage(command, stderr)
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	origin := ""
	if len(args) == 1 {
		origin = args[0]
	}
	var err error
	if command == "login" {
		var openURL func(string) error
		if !headless {
			openURL = openBrowser
		}
		err = loginHub(ctx, origin, trust, stdout, stderr, openURL)
		if err == nil {
			target, _ := accountOrigin(origin)
			err = saveTerminalHub(target)
		}
	} else {
		err = logoutHub(ctx, origin, stdout)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func printAccountUsage(command string, w io.Writer) {
	if command == "login" {
		fmt.Fprintln(w, "Usage: muxd login [--headless] [--fingerprint <sha256>] [--repin] <hub-url>")
		fmt.Fprintln(w, "  --fingerprint  Trust the Hub's certificate only if it has this SHA-256 fingerprint")
		fmt.Fprintln(w, "  --repin        Confirm a Hub certificate that changed since you last trusted it")
	} else {
		fmt.Fprintln(w, "Usage: muxd logout [<hub-url>]")
	}
}

// accountOrigin normalizes a shared Hub's origin. It is https://, or http://
// for a Hub in plain-HTTP mode on a private network (checked at sign-in by
// checkPlainHTTPHub).
func accountOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("enter the Hub's HTTPS origin")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// SavedAccountRemote reads the sign-in for an explicit origin or the active Hub.
func SavedAccountRemote(explicit string) (origin, credential string) {
	if explicit == "" {
		explicit, _ = getCredential(cliKeyringService, "active")
	}
	origin, err := accountOrigin(explicit)
	if err != nil {
		return "", ""
	}
	credential, err = getCredential(cliKeyringService, origin)
	if err != nil || credential == "" {
		return "", ""
	}
	return origin, credential
}

func loginHub(ctx context.Context, rawOrigin string, trust hubTrustOptions, out, stderr io.Writer, openURL func(string) error) error {
	origin, err := accountOrigin(rawOrigin)
	if err != nil {
		return err
	}
	if err := confirmHubCertificate(ctx, origin, trust, out); err != nil {
		return err
	}
	client := accountHTTPClient(origin)
	defer client.CloseIdleConnections()
	if secret, err := getCredential(cliKeyringService, origin); err == nil {
		resp, err := accountPost(ctx, client, origin, "/auth/device/status", nil, secret)
		if err != nil {
			return err
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNoContent:
			saveDefaultHub(origin, stderr)
			fmt.Fprintln(out, "Already signed in to", origin)
			return nil
		case http.StatusUnauthorized:
			if err := deleteCredential(cliKeyringService, origin); err != nil {
				return fmt.Errorf("could not remove the expired Hub sign-in: %w", err)
			}
		default:
			return fmt.Errorf("the Hub could not verify the saved sign-in (HTTP %d)", resp.StatusCode)
		}
	} else if !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("could not read the saved Hub sign-in: %w", err)
	}
	label, _ := os.Hostname()
	if label == "" {
		label = "muxd terminal"
	}
	resp, err := accountPost(ctx, client, origin, "/auth/device/begin", map[string]string{"label": label}, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return hubRejection(resp, "terminal sign-in")
	}
	var pair struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&pair); err != nil ||
		!validDeviceCredential(pair.DeviceCode) || !validUserCode(pair.UserCode) ||
		pair.VerificationURI != origin+"/auth/device" || pair.ExpiresIn < 1 || pair.ExpiresIn > 900 ||
		pair.Interval < 1 || pair.Interval > 60 {
		return errors.New("the Hub returned an invalid terminal sign-in request")
	}
	fmt.Fprintln(out, "Open", pair.VerificationURI, "and enter", pair.UserCode)
	if openURL != nil {
		if err := openURL(pair.VerificationURI); err != nil {
			fmt.Fprintln(stderr, "Open the sign-in URL in your browser.")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(pair.ExpiresIn)*time.Second)
	defer cancel()
	secret, err := waitForCLIApproval(ctx, client, origin, pair.DeviceCode, time.Duration(pair.Interval)*time.Second)
	if err != nil {
		return err
	}
	if err := setCredential(cliKeyringService, origin, secret, stderr); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		if err := revokeCLICredential(cleanup, client, origin, secret); err != nil {
			return errors.New("credential storage failed and the Hub could not revoke the new device")
		}
		return fmt.Errorf("could not store the Hub sign-in: %w", err)
	}
	saveDefaultHub(origin, stderr)
	fmt.Fprintln(out, "Signed in to", origin)
	return nil
}

func saveDefaultHub(origin string, stderr io.Writer) {
	// The sign-in itself already reported where it was saved.
	if err := setCredential(cliKeyringService, "active", origin, nil); err != nil {
		fmt.Fprintln(stderr, "Could not save the default Hub. Use muxd logout", origin, "to sign out.")
	}
}

func logoutHub(ctx context.Context, rawOrigin string, out io.Writer) error {
	if rawOrigin == "" {
		active, err := getCredential(cliKeyringService, "active")
		if errors.Is(err, keyring.ErrNotFound) {
			return errors.New("this terminal is not signed in to a shared Hub")
		}
		if err != nil {
			return fmt.Errorf("could not read the saved Hub sign-in: %w", err)
		}
		rawOrigin = active
	}
	origin, err := accountOrigin(rawOrigin)
	if err != nil {
		return err
	}
	secret, err := getCredential(cliKeyringService, origin)
	if errors.Is(err, keyring.ErrNotFound) {
		return errors.New("no saved sign-in for this Hub")
	}
	if err != nil {
		return fmt.Errorf("could not read the saved Hub sign-in: %w", err)
	}
	client := accountHTTPClient(origin)
	defer client.CloseIdleConnections()
	if err := revokeCLICredential(ctx, client, origin, secret); err != nil {
		return err
	}
	if err := deleteCredential(cliKeyringService, origin); err != nil {
		return fmt.Errorf("the Hub revoked the device but its local record could not be removed: %w", err)
	}
	if active, _ := getCredential(cliKeyringService, "active"); active == origin {
		if err := deleteCredential(cliKeyringService, "active"); err != nil {
			return fmt.Errorf("could not clear the default Hub: %w", err)
		}
	}
	fmt.Fprintln(out, "Signed out of", origin)
	return nil
}

func validDeviceCredential(value string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(raw) == 32
}

func validUserCode(value string) bool {
	if len(value) != 13 || value[6] != '-' {
		return false
	}
	for i, c := range value {
		if i != 6 && !strings.ContainsRune("23456789ABCDEFGHJKLMNPQRSTUVWXYZ", c) {
			return false
		}
	}
	return true
}

func waitForCLIApproval(ctx context.Context, client *http.Client, origin, device string, interval time.Duration) (string, error) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", errors.New("terminal sign-in canceled or expired")
		case <-timer.C:
			resp, err := accountPost(ctx, client, origin, "/auth/device/poll", map[string]string{"device_code": device}, "")
			if err != nil {
				return "", err
			}
			if resp.StatusCode == http.StatusOK {
				var result struct{ Credential string }
				err := json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&result)
				resp.Body.Close()
				if err != nil || !validDeviceCredential(result.Credential) {
					return "", errors.New("the Hub returned an invalid device credential")
				}
				return result.Credential, nil
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusTooManyRequests {
				return "", fmt.Errorf("the Hub rejected terminal approval (HTTP %d)", resp.StatusCode)
			}
			timer.Reset(interval)
		}
	}
}

func revokeCLICredential(ctx context.Context, client *http.Client, origin, secret string) error {
	resp, err := accountPost(ctx, client, origin, "/auth/device/logout", nil, secret)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("the Hub rejected device revocation (HTTP %d)", resp.StatusCode)
	}
	return nil
}

func accountPost(ctx context.Context, client *http.Client, origin, path string, input map[string]string, secret string) (*http.Response, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, errors.New("could not encode Hub sign-in request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid Hub sign-in request")
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, hubConnectionError(req.URL.Hostname(), err)
	}
	return response, nil
}

// hubRejection includes the Hub's one-line plain-text reason when it gives one.
func hubRejection(resp *http.Response, action string) error {
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		if reason := strings.TrimSpace(string(raw)); reason != "" && !strings.ContainsAny(reason, "\r\n") {
			return fmt.Errorf("the Hub rejected %s: %s", action, reason)
		}
	}
	return fmt.Errorf("the Hub rejected %s (HTTP %d)", action, resp.StatusCode)
}

func hubConnectionError(host string, err error) error {
	var hostname x509.HostnameError
	if errors.As(err, &hostname) {
		return fmt.Errorf("the Hub's certificate does not cover %s; use the address the Hub owner configured", host)
	}
	var untrusted *hubtrust.UntrustedError
	if errors.As(err, &untrusted) {
		return untrusted
	}
	var authority x509.UnknownAuthorityError
	var verification *tls.CertificateVerificationError
	if errors.As(err, &authority) || errors.As(err, &verification) {
		return fmt.Errorf("the Hub's certificate at %s is not trusted by this computer; run muxd setup with its address to confirm its fingerprint", host)
	}
	return fmt.Errorf("could not reach the Hub at %s", host)
}
