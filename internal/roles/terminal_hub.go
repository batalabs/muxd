// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/batalabs/muxd/internal/config"
	"github.com/charmbracelet/x/term"
)

const localhostHub = "localhost"

func normalizeTerminalHub(address string) (string, error) {
	address = strings.TrimSpace(address)
	hasScheme := strings.Contains(address, "://")
	if !hasScheme {
		if ip := net.ParseIP(address); ip != nil && strings.Contains(address, ":") {
			address = "[" + address + "]"
		}
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("enter a Hub URL, IP address, or localhost")
	}
	host := strings.ToLower(u.Hostname())
	local := host == localhostHub || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
	port := u.Port()
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", errors.New("enter a Hub port between 1 and 65535")
		}
	}
	if local && (!hasScheme || u.Scheme == "http") {
		if port == "" {
			return localhostHub, nil
		}
		return "http://" + net.JoinHostPort(host, port), nil
	}
	return accountOrigin(u.String())
}

// LocalTerminalHub reports whether target is the built-in Hub on this
// computer. A plain-HTTP shared Hub on a private address is not.
func LocalTerminalHub(target string) bool {
	if target == localhostHub {
		return true
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	return host == localhostHub || (ip != nil && ip.IsLoopback())
}

// TerminalHub reads the explicitly selected Hub without loading credentials.
func TerminalHub() (string, error) {
	dir := config.ConfigDir()
	if dir == "" {
		return "", nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "terminal-hub"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return normalizeTerminalHub(string(raw))
}

func saveTerminalHub(target string) error {
	dir := config.ConfigDir()
	if dir == "" {
		return errors.New("cannot determine where to save the terminal Hub")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".terminal-hub-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(target + "\n")
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, "terminal-hub"))
}

// ResolveTerminalHub keeps existing account sign-ins and configured local profiles
// usable while prompting new terminal users for a Hub.
func ResolveTerminalHub() (target, credential string, err error) {
	target, err = TerminalHub()
	if err != nil {
		return "", "", err
	}
	interactive := term.IsTerminal(os.Stdin.Fd())
	if target == "" {
		if origin, saved := SavedAccountRemote(""); saved != "" {
			return origin, saved, nil
		}
		if config.LoadPreferences().Model != "" || !interactive {
			return localhostHub, "", nil
		}
		target, err = SetupTerminalHub(nil, os.Stdin, os.Stdout, os.Stderr)
		if err != nil {
			return "", "", err
		}
	}
	if LocalTerminalHub(target) {
		return target, "", nil
	}
	if _, credential = SavedAccountRemote(target); credential != "" {
		return target, credential, nil
	}
	return "", "", fmt.Errorf("sign in to %s with muxd setup %s", target, target)
}
