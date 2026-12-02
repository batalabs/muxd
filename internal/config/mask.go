// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"reflect"
	"strings"
)

// secretSuffixes name the JSON fields that hold credentials.
var secretSuffixes = []string{"_key", "_token", "_secret", "_password"}

// Masked returns a copy of p with every credential field (API keys, tokens,
// secrets and passwords) replaced by MaskKey. An empty field stays empty, so
// callers can still tell whether a credential is configured.
func (p Preferences) Masked() Preferences {
	v := reflect.ValueOf(&p).Elem()
	t := v.Type()
	for i := range t.NumField() {
		field := v.Field(i)
		if field.Kind() != reflect.String || !field.CanSet() {
			continue
		}
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if isSecretField(name) {
			field.SetString(MaskKey(field.String()))
		}
	}
	for _, spec := range secretSpecs {
		field := spec.field(&p)
		*field = MaskKey(*field)
	}
	return p
}

func isSecretField(name string) bool {
	for _, suffix := range secretSuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}
