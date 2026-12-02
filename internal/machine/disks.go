// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"context"
	"sort"
	"strings"

	"github.com/shirou/gopsutil/v4/disk"
)

// pseudoFS are filesystems with no storage of their own (kernel views,
// memory-backed, container layers, read-only images) and network mounts,
// whose usage calls can hang when the server is unreachable.
var pseudoFS = map[string]bool{
	"autofs": true, "binfmt_misc": true, "bpf": true, "cgroup": true, "cgroup2": true, "configfs": true,
	"debugfs": true, "devfs": true, "devpts": true, "devtmpfs": true, "efivarfs": true, "fusectl": true,
	"hugetlbfs": true, "mqueue": true, "nsfs": true, "overlay": true, "overlayfs": true, "proc": true,
	"pstore": true, "ramfs": true, "rpc_pipefs": true, "securityfs": true, "selinuxfs": true,
	"squashfs": true, "sysfs": true, "tmpfs": true, "tracefs": true, "aufs": true, "iso9660": true,
	"udf": true, "nullfs": true, "fdescfs": true, "procfs": true, "linprocfs": true, "zram": true,
	"nfs": true, "nfs4": true, "cifs": true, "smbfs": true, "smb3": true, "afpfs": true, "9p": true,
	"fuse.sshfs": true, "fuse.gvfsd-fuse": true, "fuse.portal": true, "fuse.lxcfs": true,
}

// realFilesystem reports whether a mount is local storage worth showing.
func realFilesystem(p disk.PartitionStat) bool {
	fs := strings.ToLower(p.Fstype)
	if fs == "" || pseudoFS[fs] {
		return false
	}
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/snap/", "/var/lib/docker/", "/System/Volumes/VM",
		"/System/Volumes/Preboot", "/System/Volumes/Update", "/System/Volumes/xarts", "/System/Volumes/iSCPreboot",
		"/System/Volumes/Hardware", "/private/var/vm"} {
		if p.Mountpoint == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(p.Mountpoint, prefix) {
			return false
		}
	}
	return true
}

// maxDisks bounds the work and the page on machines with many mounts.
const maxDisks = 16

func readDisks(ctx context.Context) []Disk {
	parts, err := disk.PartitionsWithContext(ctx, false)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Disk
	for _, p := range parts {
		if !realFilesystem(p) || seen[p.Device+"\x00"+p.Mountpoint] {
			continue
		}
		// Bind mounts and btrfs subvolumes show one device many times.
		if p.Device != "" && seen[p.Device] {
			continue
		}
		u, err := disk.UsageWithContext(ctx, p.Mountpoint)
		if err != nil || u.Total == 0 {
			continue
		}
		seen[p.Device], seen[p.Device+"\x00"+p.Mountpoint] = true, true
		out = append(out, Disk{Mount: p.Mountpoint, Device: p.Device, FSType: p.Fstype, Total: u.Total, Used: u.Used, Free: u.Free})
		if len(out) == maxDisks {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out
}
