// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

// sparklineRunes is the 8-step block character set used by Sparkline.
// U+2581 LOWER ONE EIGHTH BLOCK through U+2588 FULL BLOCK.
var sparklineRunes = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// Sparkline renders the given integer samples as a string of Unicode block
// characters. The output is at most maxWidth runes; if the input is longer,
// it is downsampled by averaging consecutive samples.
// Returns an empty string for nil or empty input.
func Sparkline(samples []int, maxWidth int) string {
	if len(samples) == 0 || maxWidth <= 0 {
		return ""
	}

	// Downsample if needed.
	data := samples
	if len(samples) > maxWidth {
		bucket := len(samples) / maxWidth
		downsampled := make([]int, 0, maxWidth)
		for i := 0; i+bucket <= len(samples); i += bucket {
			sum := 0
			for j := i; j < i+bucket; j++ {
				sum += samples[j]
			}
			downsampled = append(downsampled, sum/bucket)
		}
		data = downsampled
	}

	// Find min and max for scaling.
	minV, maxV := data[0], data[0]
	for _, v := range data {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}

	out := make([]rune, len(data))
	for i, v := range data {
		idx := 0
		if maxV > minV {
			idx = (v - minV) * (len(sparklineRunes) - 1) / (maxV - minV)
		}
		out[i] = sparklineRunes[idx]
	}
	return string(out)
}
