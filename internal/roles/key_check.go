// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/batalabs/muxd/internal/config"
)

// testAPIKey makes a minimal request to the provider to validate the key.
func testAPIKey(prefs config.Preferences) error {
	provider := prefs.Provider
	if provider == "" {
		return fmt.Errorf("no provider set")
	}

	baseURL, ok := providerBaseURL[provider]
	if !ok {
		return fmt.Errorf("unknown provider %q", provider)
	}

	if provider == "ollama" {
		if prefs.OllamaURL != "" {
			baseURL = prefs.OllamaURL
		}
		// Ollama: just check if the server is reachable
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(baseURL + "/api/tags")
		if err != nil {
			return fmt.Errorf("ollama not reachable at %s: %w", baseURL, err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("ollama returned status %d", resp.StatusCode)
		}
		return nil
	}

	apiKey := config.ProviderKey(prefs, provider)
	if apiKey == "" {
		return fmt.Errorf("no API key set for %s", provider)
	}

	client := &http.Client{Timeout: 10 * time.Second}

	// Most OpenAI-compatible providers support GET /models
	modelsURL := baseURL + "/models"
	req, err := http.NewRequest("GET", modelsURL, nil)
	if err != nil {
		return err
	}

	switch provider {
	case "anthropic":
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	default:
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()

	switch resp.StatusCode {
	case 200, 403:
		// 200 = ok, 403 = auth works but maybe no model list endpoint (still valid key)
		return nil
	case 401:
		return fmt.Errorf("invalid API key (401 Unauthorized)")
	default:
		// Non-auth errors might mean the key is fine but the endpoint differs
		// Try a minimal chat completion instead
		return testWithCompletion(baseURL, apiKey, prefs.Model, provider)
	}
}

// testWithCompletion makes a minimal chat completion request to validate auth.
func testWithCompletion(baseURL, apiKey, model, provider string) error {
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"max_tokens": 1,
	})

	endpoint := baseURL + "/chat/completions"
	if provider == "anthropic" {
		// Anthropic uses a different endpoint
		return fmt.Errorf("status %d — key may be valid, endpoint differs", 0)
	}

	req, err := http.NewRequest("POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode == 401 {
		return fmt.Errorf("invalid API key (401 Unauthorized)")
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("server error (%d) — key may be valid, provider having issues", resp.StatusCode)
	}
	return nil
}
