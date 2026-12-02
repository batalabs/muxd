// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
)

func TestOSName(t *testing.T) {
	tests := []struct {
		name      string
		info      *host.InfoStat
		osRelease string
		want      string
	}{
		{
			name:      "uses PRETTY_NAME with double quotes",
			info:      &host.InfoStat{OS: "linux", Platform: "ubuntu", PlatformVersion: "24.04"},
			osRelease: "NAME=\"Ubuntu\"\nVERSION=\"24.04.1 LTS (Noble Numbat)\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\nID=ubuntu\n",
			want:      "Ubuntu 24.04.1 LTS",
		},
		{
			name:      "unquoted and single-quoted values, comments and blank lines",
			osRelease: "# comment\n\nNAME=Alpine\nPRETTY_NAME='Alpine Linux v3.20'\n",
			want:      "Alpine Linux v3.20",
		},
		{
			name:      "falls back to NAME and VERSION without PRETTY_NAME",
			osRelease: "NAME=\"Fedora Linux\"\nVERSION=\"41 (Workstation Edition)\"\n",
			want:      "Fedora Linux 41 (Workstation Edition)",
		},
		{
			name:      "falls back to the platform when os-release says nothing",
			info:      &host.InfoStat{OS: "linux", Platform: "arch", PlatformVersion: "rolling"},
			osRelease: "ID=arch\n",
			want:      "arch rolling",
		},
		{
			name: "macOS",
			info: &host.InfoStat{OS: "darwin", Platform: "darwin", PlatformVersion: "15.1"},
			want: "macOS 15.1",
		},
		{
			name: "Windows drops the build suffix",
			info: &host.InfoStat{OS: "windows", Platform: "Microsoft Windows 11 Pro", PlatformVersion: "10.0.26100.4061 Build 26100.4061"},
			want: "Microsoft Windows 11 Pro 10.0.26100.4061",
		},
		{name: "nothing known", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var release io.Reader // a nil *strings.Reader would not be a nil io.Reader
			if tc.osRelease != "" {
				release = strings.NewReader(tc.osRelease)
			}
			got := osName(tc.info, release)
			if got != tc.want {
				t.Fatalf("osName = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseNvidiaSMI(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	tests := []struct {
		name string
		in   string
		want []GPU
	}{
		{name: "no output", in: "", want: nil},
		{
			name: "two GPUs",
			in:   "NVIDIA GeForce RTX 4090, 37, 10240, 24564, 61, 182.45\nNVIDIA A100-SXM4-80GB, 0, 3, 81920, 33, 54.10\n",
			want: []GPU{
				{Name: "NVIDIA GeForce RTX 4090", Utilization: f(37), MemoryUsed: f(10240), MemoryTotal: f(24564), Temperature: f(61), PowerDraw: f(182.45)},
				{Name: "NVIDIA A100-SXM4-80GB", Utilization: f(0), MemoryUsed: f(3), MemoryTotal: f(81920), Temperature: f(33), PowerDraw: f(54.1)},
			},
		},
		{
			name: "values the card does not report are empty",
			in:   "Tesla T4, [N/A], 0, 15360, 40, [Not Supported]\r\n",
			want: []GPU{{Name: "Tesla T4", MemoryUsed: f(0), MemoryTotal: f(15360), Temperature: f(40)}},
		},
		{name: "short and blank lines are skipped", in: "garbage\n\n, 1, 2, 3, 4, 5\n", want: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseNvidiaSMI([]byte(tc.in))
			if len(got) != len(tc.want) {
				t.Fatalf("got %d GPUs, want %d: %+v", len(got), len(tc.want), got)
			}
			for i := range got {
				g, w := got[i], tc.want[i]
				if g.Name != w.Name || !sameNum(g.Utilization, w.Utilization) || !sameNum(g.MemoryUsed, w.MemoryUsed) ||
					!sameNum(g.MemoryTotal, w.MemoryTotal) || !sameNum(g.Temperature, w.Temperature) || !sameNum(g.PowerDraw, w.PowerDraw) {
					t.Errorf("GPU %d = %s, want %s", i, gpuString(g), gpuString(w))
				}
			}
		})
	}
}

func sameNum(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func gpuString(g GPU) string {
	num := func(p *float64) string {
		if p == nil {
			return "nil"
		}
		return fmt.Sprint(*p)
	}
	return fmt.Sprintf("%s{%s %s %s %s %s}", g.Name, num(g.Utilization), num(g.MemoryUsed), num(g.MemoryTotal), num(g.Temperature), num(g.PowerDraw))
}

func TestRealFilesystem(t *testing.T) {
	tests := []struct {
		name string
		part disk.PartitionStat
		want bool
	}{
		{name: "ext4 root", part: disk.PartitionStat{Device: "/dev/nvme0n1p2", Mountpoint: "/", Fstype: "ext4"}, want: true},
		{name: "NTFS drive", part: disk.PartitionStat{Device: "C:", Mountpoint: "C:", Fstype: "NTFS"}, want: true},
		{name: "APFS data volume", part: disk.PartitionStat{Device: "/dev/disk3s5", Mountpoint: "/System/Volumes/Data", Fstype: "apfs"}, want: true},
		{name: "tmpfs", part: disk.PartitionStat{Device: "tmpfs", Mountpoint: "/tmp", Fstype: "tmpfs"}, want: false},
		{name: "overlay", part: disk.PartitionStat{Device: "overlay", Mountpoint: "/", Fstype: "overlay"}, want: false},
		{name: "snap squashfs", part: disk.PartitionStat{Device: "/dev/loop3", Mountpoint: "/snap/core/1", Fstype: "squashfs"}, want: false},
		{name: "proc", part: disk.PartitionStat{Device: "proc", Mountpoint: "/proc", Fstype: "proc"}, want: false},
		{name: "network share", part: disk.PartitionStat{Device: "nas:/x", Mountpoint: "/mnt/nas", Fstype: "nfs4"}, want: false},
		{name: "real fs under /sys", part: disk.PartitionStat{Device: "/dev/sda1", Mountpoint: "/sys/firmware/efi", Fstype: "vfat"}, want: false},
		{name: "macOS VM volume", part: disk.PartitionStat{Device: "/dev/disk3s6", Mountpoint: "/System/Volumes/VM", Fstype: "apfs"}, want: false},
		{name: "no type", part: disk.PartitionStat{Device: "x", Mountpoint: "/x"}, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := realFilesystem(tc.part); got != tc.want {
				t.Fatalf("realFilesystem(%+v) = %v, want %v", tc.part, got, tc.want)
			}
		})
	}
}

func TestProcessName(t *testing.T) {
	tests := []struct{ in, want string }{
		{in: "nginx", want: "nginx"},
		{in: `C:\Program Files\App\app.exe`, want: "app.exe"},
		{in: "/usr/bin/python3", want: "python3"},
		{in: "evil\x1b[31mname\n", want: "evil[31mname"},
		{in: strings.Repeat("x", 100), want: strings.Repeat("x", maxProcessName)},
	}
	for _, tc := range tests {
		t.Run(tc.want, func(t *testing.T) {
			if got := processName(tc.in); got != tc.want {
				t.Fatalf("processName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
