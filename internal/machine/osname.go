// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"bufio"
	"io"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v4/host"
)

// parseOSRelease reads the KEY=value lines of an os-release file, removing
// shell quoting from the values.
func parseOSRelease(r io.Reader) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if unq, err := strconv.Unquote(value); err == nil {
			value = unq
		} else if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
			value = value[1 : len(value)-1]
		}
		out[strings.TrimSpace(key)] = value
	}
	return out
}

// osReleaseName is the friendly name in an os-release file: PRETTY_NAME, or
// NAME and VERSION when it has none.
func osReleaseName(fields map[string]string) string {
	if name := fields["PRETTY_NAME"]; name != "" {
		return name
	}
	return strings.TrimSpace(fields["NAME"] + " " + fields["VERSION"])
}

// osName is the operating system's name and version for display. osRelease
// is the content of /etc/os-release on Linux, or nil.
func osName(info *host.InfoStat, osRelease io.Reader) string {
	if osRelease != nil {
		if name := osReleaseName(parseOSRelease(osRelease)); name != "" {
			return name
		}
	}
	if info == nil {
		return ""
	}
	switch info.OS {
	case "darwin":
		return strings.TrimSpace("macOS " + info.PlatformVersion)
	case "windows":
		// Platform is "Microsoft Windows 11 Pro"; PlatformVersion is
		// "10.0.26100.4061 Build 26100.4061".
		version, _, _ := strings.Cut(info.PlatformVersion, " Build")
		return strings.TrimSpace(info.Platform + " " + version)
	}
	return strings.TrimSpace(info.Platform + " " + info.PlatformVersion)
}
