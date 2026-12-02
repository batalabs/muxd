// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/host"
)

// readFacts reads what does not change while the worker runs. sysRoot is
// "/" except in tests.
func readFacts(ctx context.Context, sysRoot string) (Facts, uint64) {
	var f Facts
	var boot uint64
	info, err := host.InfoWithContext(ctx)
	if err != nil {
		info = nil
	}
	if info != nil {
		f.Hostname = info.Hostname
		f.Kernel = info.KernelVersion
		f.Arch = info.KernelArch
		boot = info.BootTime
	}
	if f.Hostname == "" {
		f.Hostname, _ = os.Hostname()
	}
	if f.Arch == "" {
		f.Arch = runtime.GOARCH
	}
	if runtime.GOOS == "linux" {
		if file, err := os.Open(filepath.Join(sysRoot, "etc", "os-release")); err == nil {
			f.OS = osName(info, file)
			file.Close()
		}
	}
	if f.OS == "" {
		f.OS = osName(info, nil)
	}
	if infos, err := cpu.InfoWithContext(ctx); err == nil && len(infos) > 0 {
		f.CPUModel = strings.Join(strings.Fields(infos[0].ModelName), " ")
	}
	if n, err := cpu.CountsWithContext(ctx, false); err == nil {
		f.Cores = n
	}
	if n, err := cpu.CountsWithContext(ctx, true); err == nil {
		f.Threads = n
	}
	if f.Threads == 0 {
		f.Threads = runtime.NumCPU()
	}
	return f, boot
}

// interfaceAddresses lists the addresses of interfaces that are up, leaving
// out loopback and link-local addresses.
func interfaceAddresses() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok || !usableAddress(ipnet.IP) {
				continue
			}
			out = append(out, ipnet.IP.String())
		}
	}
	return out
}

func usableAddress(ip net.IP) bool {
	return ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() && !ip.IsMulticast()
}
