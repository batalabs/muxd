// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"github.com/charmbracelet/bubbles/spinner"

	"github.com/batalabs/muxd/internal/config"
)

type spinnerOption struct {
	Name  string
	Value spinner.Spinner
}

var spinnerOptions = []spinnerOption{
	{Name: "line", Value: spinner.Line},
	{Name: "dot", Value: spinner.Dot},
	{Name: "mini-dot", Value: spinner.MiniDot},
	{Name: "jump", Value: spinner.Jump},
	{Name: "pulse", Value: spinner.Pulse},
	{Name: "points", Value: spinner.Points},
	{Name: "globe", Value: spinner.Globe},
	{Name: "moon", Value: spinner.Moon},
	{Name: "monkey", Value: spinner.Monkey},
	{Name: "meter", Value: spinner.Meter},
	{Name: "hamburger", Value: spinner.Hamburger},
	{Name: "ellipsis", Value: spinner.Ellipsis},
}

func spinnerByName(name string) spinner.Spinner {
	norm, ok := config.NormalizeSpinnerStyle(name)
	if !ok {
		norm = "mini-dot"
	}
	for _, opt := range spinnerOptions {
		if opt.Name == norm {
			return opt.Value
		}
	}
	return spinner.MiniDot
}

func spinnerStyleNames() []string {
	names := make([]string, 0, len(spinnerOptions))
	for _, opt := range spinnerOptions {
		names = append(names, opt.Name)
	}
	return names
}
