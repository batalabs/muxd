// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"
)

// memModelSecrets keeps hosted model keys in memory for tests.
type memModelSecrets struct {
	mu   sync.Mutex
	keys map[string]string
}

func (m *memModelSecrets) Get(id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key, ok := m.keys[id]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return key, nil
}

func (m *memModelSecrets) Set(id, credential string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[id] = credential
	return nil
}

func (m *memModelSecrets) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.keys[id]; !ok {
		return keyring.ErrNotFound
	}
	delete(m.keys, id)
	return nil
}

func TestKeyringModelSecrets_FallsBackWithoutAKeyring(t *testing.T) {
	// A headless server has no secret service; keys must still be saved.
	keyring.MockInitWithError(errors.New("org.freedesktop.secrets was not provided"))
	t.Cleanup(keyring.MockInit)
	var secrets keyringModelSecrets
	if err := secrets.Set("model-1", "fixture-fallback-key"); err != nil {
		t.Fatalf("Set without a keyring: %v", err)
	}
	if got, err := secrets.Get("model-1"); err != nil || got != "fixture-fallback-key" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	if err := secrets.Delete("model-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := secrets.Get("model-1"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
}

// postJSON posts a form the way the React Models page does.
func (f *passwordHub) postJSON(client *http.Client, path string, form url.Values) (int, string) {
	f.t.Helper()
	req, err := http.NewRequest(http.MethodPost, f.origin+path, strings.NewReader(form.Encode()))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", f.origin)
	resp, err := client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestHostedModelsPage(t *testing.T) {
	f := newPasswordHub(t)
	secrets := &memModelSecrets{keys: map[string]string{}}
	f.h.accounts.modelSecrets = secrets
	owner := f.setupOwner()
	add := url.Values{"label": {"GLM"}, "provider": {"zai"}, "model": {"glm-5.3"}, "credential": {"fixture-hosted-key-1"}}

	var view hostedModelView
	t.Run("adding returns the page data with the model and no key", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/models", add)
		if status != http.StatusOK {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		if strings.Contains(body, "fixture-hosted-key") {
			t.Fatal("the page data contains the provider key")
		}
		if err := json.Unmarshal([]byte(body), &view); err != nil {
			t.Fatal(err)
		}
		if view.Page != "hosted_models" || len(view.Models) != 1 || view.Notice == "" {
			t.Fatalf("view = %+v", view)
		}
		row := view.Models[0]
		if row.Label != "GLM" || row.ProviderLabel != "Z.ai" || row.KeyStatus != "key saved on the Hub" {
			t.Fatalf("row = %+v", row)
		}
	})

	t.Run("a duplicate comes back as a message the page can show", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/models", add)
		var failure struct{ Error string }
		if status != http.StatusConflict || json.Unmarshal([]byte(body), &failure) != nil || failure.Error == "" {
			t.Fatalf("HTTP %d: %s", status, body)
		}
	})

	t.Run("a plain form post still redirects", func(t *testing.T) {
		got := f.post(owner, "/access/models/"+view.Models[0].ID+"/credential", url.Values{"credential": {"fixture-hosted-key-2"}})
		if got.status != http.StatusSeeOther || got.location != "/access/models?keyed=1" {
			t.Fatalf("HTTP %d to %q", got.status, got.location)
		}
	})

	t.Run("remove deletes the model and its key", func(t *testing.T) {
		id := view.Models[0].ID
		status, body := f.postJSON(owner, "/access/models/"+id+"/delete", url.Values{})
		if status != http.StatusOK {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		models, err := f.h.hostedModels(context.Background())
		if err != nil || len(models) != 0 {
			t.Fatalf("models left: %d (%v)", len(models), err)
		}
		if _, err := secrets.Get(id); err == nil {
			t.Fatal("the provider key was not deleted")
		}
		if status, _ := f.postJSON(owner, "/access/models/"+id+"/delete", url.Values{}); status != http.StatusNotFound {
			t.Fatalf("removing twice = HTTP %d", status)
		}
	})

	t.Run("members cannot remove models", func(t *testing.T) {
		link := f.createLink(owner, "/access/members/invite")
		member := f.join(link, "member", "member password 1")
		got := f.post(member, "/access/models/anything/delete", url.Values{})
		if got.status != http.StatusForbidden {
			t.Fatalf("member remove = HTTP %d", got.status)
		}
	})
}
