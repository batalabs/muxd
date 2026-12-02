// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/hubtrust"
)

// hubTrustOptions says how to confirm a Hub certificate that the system's
// roots do not vouch for.
type hubTrustOptions struct {
	in          io.Reader // answers the confirmation prompt; nil refuses
	fingerprint string    // --fingerprint: pin only a certificate with this fingerprint
	repin       bool      // --repin: ask again even when a different certificate is pinned
}

// parseTrustFlags removes --fingerprint <value>, --fingerprint=<value> and
// --repin from args.
func parseTrustFlags(args []string) ([]string, hubTrustOptions, error) {
	var rest []string
	var opts hubTrustOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--repin":
			opts.repin = true
		case arg == "--fingerprint":
			if i+1 >= len(args) {
				return nil, opts, errors.New("--fingerprint needs the Hub's SHA-256 fingerprint")
			}
			i++
			opts.fingerprint = args[i]
		case strings.HasPrefix(arg, "--fingerprint="):
			opts.fingerprint = strings.TrimPrefix(arg, "--fingerprint=")
		default:
			rest = append(rest, arg)
		}
	}
	if opts.fingerprint != "" {
		if _, err := hubtrust.NormalizeFingerprint(opts.fingerprint); err != nil {
			return nil, opts, err
		}
	}
	return rest, opts, nil
}

// confirmHubCertificate makes sure this computer trusts origin before any
// credential is sent to it. A certificate the system's roots verify needs
// nothing. Otherwise the user confirms its fingerprint (or passes it with
// --fingerprint) and it is pinned for origin. A pinned certificate that
// changed is refused unless the user asks to re-pin.
func confirmHubCertificate(ctx context.Context, origin string, opts hubTrustOptions, out io.Writer) error {
	if strings.HasPrefix(origin, "http://") {
		return checkPlainHTTPHub(ctx, origin, out)
	}
	store := hubtrust.Store{}
	pinned, _, err := store.Get(origin)
	if err != nil {
		return err
	}
	_, err = hubtrust.Probe(ctx, origin, pinned)
	if err == nil {
		return nil
	}
	var untrusted *hubtrust.UntrustedError
	if !errors.As(err, &untrusted) {
		u, _ := url.Parse(origin)
		return hubConnectionError(u.Hostname(), err)
	}
	if opts.fingerprint != "" {
		want, _ := hubtrust.NormalizeFingerprint(opts.fingerprint)
		if want != untrusted.Fingerprint {
			return fmt.Errorf("the Hub at %s presented the certificate %s, not the fingerprint you gave; check the address and the fingerprint on the Hub", origin, untrusted.Fingerprint)
		}
		return pinHubCertificate(store, origin, untrusted, out)
	}
	if untrusted.PinnedFingerprint != "" && !opts.repin {
		return untrusted
	}
	if untrusted.PinnedFingerprint != "" {
		fmt.Fprintf(out, "\nThe Hub's certificate changed. This computer trusted:\n  %s\n", untrusted.PinnedFingerprint)
	} else {
		fmt.Fprintln(out, "\nThis Hub's certificate is not issued by an authority this computer trusts.")
	}
	fmt.Fprintf(out, "  Hub address: %s\n  Certificate fingerprint (SHA-256):\n  %s\n", origin, untrusted.Fingerprint)
	fmt.Fprintln(out, "Compare it with the fingerprint muxd hub printed when it started, or on the Hub's Settings page under Network.")
	fmt.Fprint(out, "Does it match exactly? [y/N]: ")
	answer := ""
	if opts.in != nil {
		answer, _ = bufio.NewReader(opts.in).ReadString('\n')
	}
	fmt.Fprintln(out)
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return pinHubCertificate(store, origin, untrusted, out)
	}
	return errors.New("the Hub certificate was not confirmed, so nothing was sent to it")
}

func pinHubCertificate(store hubtrust.Store, origin string, untrusted *hubtrust.UntrustedError, out io.Writer) error {
	if err := store.Save(origin, untrusted.Certificate); err != nil {
		return fmt.Errorf("saving the Hub certificate: %w", err)
	}
	fmt.Fprintf(out, "Trusting the Hub at %s with certificate %s\n", origin, untrusted.Fingerprint)
	return nil
}

// checkPlainHTTPHub allows an http:// Hub only when every address its name
// resolves to is private (LAN or VPN), and says what that costs.
func checkPlainHTTPHub(ctx context.Context, origin string, out io.Writer) error {
	u, err := url.Parse(origin)
	if err != nil {
		return err
	}
	host := u.Hostname()
	addresses := []string{host}
	if net.ParseIP(host) == nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addresses, err = net.DefaultResolver.LookupHost(ctx, host)
		if err != nil {
			return fmt.Errorf("could not resolve %s: %w", host, err)
		}
	}
	for _, address := range addresses {
		if !hub.PrivateAddress(address) {
			return fmt.Errorf("plain HTTP is allowed only for a Hub on a private or VPN address, and %s resolves to %s; use the Hub's https:// address", host, address)
		}
	}
	fmt.Fprintf(out, "Warning: %s uses plain HTTP. Your password and sessions are protected only by the network (VPN or LAN) between you and the Hub.\n", origin)
	return nil
}

// accountHTTPClient returns the client for sign-in requests to origin. It
// trusts the system's roots plus the certificate pinned for origin, and
// never follows redirects.
func accountHTTPClient(origin string) *http.Client {
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if strings.HasPrefix(origin, "https://") {
		client.Transport = hubtrust.Transport(origin)
	}
	return client
}
