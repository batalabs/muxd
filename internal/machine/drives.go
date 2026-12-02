// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// virtualBlock are block devices with no physical drive behind them.
var virtualBlock = []string{"loop", "ram", "zram", "dm-", "md", "sr", "nbd", "fd"}

// readDrives lists physical drives from Linux sysfs under root: the model,
// the size and, where a hwmon sensor exposes it to everyone, the
// temperature. It needs no root and reads nothing on other systems.
func readDrives(root string) []Drive {
	blockDir := filepath.Join(root, "sys", "block")
	entries, err := os.ReadDir(blockDir)
	if err != nil {
		return nil
	}
	var out []Drive
	for _, e := range entries {
		name := e.Name()
		if isVirtualBlock(name) {
			continue
		}
		dev := filepath.Join(blockDir, name)
		sectors, err := readUint(filepath.Join(dev, "size"))
		if err != nil || sectors == 0 {
			continue
		}
		model := readTrimmed(filepath.Join(dev, "device", "model"))
		if model == "" {
			// No device/model: a partition-less virtual disk or similar.
			continue
		}
		out = append(out, Drive{
			Name:        name,
			Model:       model,
			Size:        sectors * 512, // sysfs counts 512-byte sectors whatever the drive's block size
			Temperature: hwmonTemperature(filepath.Join(dev, "device")),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func isVirtualBlock(name string) bool {
	for _, prefix := range virtualBlock {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// hwmonTemperature reads temp1_input (millidegrees Celsius) from the first
// hwmon sensor under dir. An NVMe controller has it directly; a SATA drive
// has it when the drivetemp module is loaded.
func hwmonTemperature(dir string) *float64 {
	matches, _ := filepath.Glob(filepath.Join(dir, "hwmon", "hwmon*", "temp1_input"))
	direct, _ := filepath.Glob(filepath.Join(dir, "hwmon*", "temp1_input"))
	matches = append(matches, direct...)
	sort.Strings(matches)
	for _, path := range matches {
		milli, err := strconv.ParseInt(readTrimmed(path), 10, 64)
		if err != nil {
			continue
		}
		c := round1(float64(milli) / 1000)
		return &c
	}
	return nil
}

func readTrimmed(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readUint(path string) (uint64, error) {
	return strconv.ParseUint(readTrimmed(path), 10, 64)
}
