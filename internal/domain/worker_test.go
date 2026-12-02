// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkerJSONOmitsSecretFields(t *testing.T) {
	w := Worker{ID: "a1", Name: "Agent", WebhookSecret: "hook-secret", ChannelConfig: `{"slack":{"bot_token":"xoxb-secret"}}`}
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"hook-secret", "xoxb-secret", "channel_config", "webhook_secret"} {
		if strings.Contains(string(data), leaked) {
			t.Errorf("worker JSON %s contains %q", data, leaked)
		}
	}
}
