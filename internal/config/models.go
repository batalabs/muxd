// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// SavedModelKeyService is the credential-store service that holds the API
// keys of saved models, one entry per SavedModel.ID.
const SavedModelKeyService = "muxd saved models"

// savedModelsFileName holds the built-in Hub's saved model list. It is kept
// apart from config.json so a terminal that rewrites its preferences on exit
// cannot drop models the Hub added meanwhile.
const savedModelsFileName = "models.json"

// migratedModelID names the entry created from the single model that
// preferences held before the list existed.
const migratedModelID = "migrated"

// savedModelsMu serializes read-modify-write cycles within this process.
var savedModelsMu sync.Mutex

// SavedModel is one model the built-in worker can switch to. Its API key, if
// one was entered for it, lives in the credential store, never in this list.
type SavedModel struct {
	ID            string `json:"id"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	ZAICodingPlan bool   `json:"zai_coding_plan,omitempty"`
	OllamaURL     string `json:"ollama_url,omitempty"`
	KeySaved      bool   `json:"key_saved,omitempty"`
}

type savedModelsDoc struct {
	Models []SavedModel `json:"models"`
}

// Same reports whether m and o name the same provider model. Z.ai's Coding
// Plan uses a different endpoint and key, so it counts as a separate model.
func (m SavedModel) Same(o SavedModel) bool {
	return m.Provider == o.Provider && m.Model == o.Model && (m.Provider != "zai" || m.ZAICodingPlan == o.ZAICodingPlan)
}

// Active reports whether prefs select m as the worker's model.
func (m SavedModel) Active(prefs Preferences) bool {
	return m.Same(SavedModel{Provider: prefs.Provider, Model: prefs.Model, ZAICodingPlan: prefs.ZAICodingPlan})
}

// ActivateSavedModel makes m the worker's model in prefs, the same fields
// the single-model form used to write. The caller saves prefs.
func ActivateSavedModel(prefs *Preferences, m SavedModel) {
	prefs.Provider, prefs.Model = m.Provider, m.Model
	if m.Provider == "zai" {
		prefs.ZAICodingPlan = m.ZAICodingPlan
	}
	if m.Provider == "ollama" && m.OllamaURL != "" {
		prefs.OllamaURL = m.OllamaURL
	}
	if prefs.LocalModels == nil {
		prefs.LocalModels = make(map[string]string)
	}
	prefs.LocalModels[m.Provider] = m.Model
}

// LoadSavedModels returns the saved model list. Until a list has been saved,
// the model configured in prefs is returned as its only entry.
func LoadSavedModels(prefs Preferences) ([]SavedModel, error) {
	models, exists, err := readSavedModels()
	if err != nil || exists {
		return models, err
	}
	if prefs.Provider == "" || prefs.Model == "" {
		return []SavedModel{}, nil
	}
	migrated := SavedModel{ID: migratedModelID, Provider: prefs.Provider, Model: prefs.Model}
	if prefs.Provider == "zai" {
		migrated.ZAICodingPlan = prefs.ZAICodingPlan
	}
	if prefs.Provider == "ollama" {
		migrated.OllamaURL = prefs.OllamaURL
	}
	return []SavedModel{migrated}, nil
}

// SaveSavedModels replaces the saved model list.
func SaveSavedModels(models []SavedModel) error {
	path, err := savedModelsPath()
	if err != nil {
		return err
	}
	if models == nil {
		models = []SavedModel{}
	}
	data, err := json.MarshalIndent(savedModelsDoc{Models: models}, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding saved models: %w", err)
	}
	savedModelsMu.Lock()
	defer savedModelsMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}
	return writePrivateFile(path, data)
}

// NewSavedModelID returns a random identifier for a new saved model.
func NewSavedModelID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return hex.EncodeToString(b[:])
}

// SetSavedModelKey stores the API key for a saved model in the credential
// store (the OS keyring, or the private credentials file without one).
func SetSavedModelKey(id, key string) error {
	return SetCredential(SavedModelKeyService, id, key, nil)
}

// DeleteSavedModelKey removes a saved model's API key. A missing key is not
// an error.
func DeleteSavedModelKey(id string) error {
	return DeleteCredential(SavedModelKeyService, id)
}

// SavedModelAPIKey resolves the key m would use: the provider's environment
// variable, then the key saved for m, then the provider-wide key in prefs.
func SavedModelAPIKey(prefs Preferences, m SavedModel) (string, error) {
	if m.Provider == "ollama" {
		return "", nil
	}
	if envVar, ok := ProviderEnvVars[m.Provider]; ok {
		if key := strings.TrimSpace(os.Getenv(envVar)); key != "" {
			return key, nil
		}
	}
	if m.KeySaved {
		if key, err := GetCredential(SavedModelKeyService, m.ID); err == nil && key != "" {
			return key, nil
		}
	}
	if key := PrefsProviderKey(prefs, m.Provider); key != "" {
		return key, nil
	}
	return "", fmt.Errorf("no API key saved for %s", m.Provider)
}

// savedModelKey returns a credential-store key saved for providerName: the
// active entry's when activeOnly is set, otherwise the first entry's that has
// one. The credential store is only consulted for entries that saved a key.
func savedModelKey(prefs Preferences, providerName string, activeOnly bool) string {
	models, _, err := readSavedModels()
	if err != nil {
		return ""
	}
	for _, m := range models {
		if m.Provider != providerName || !m.KeySaved || (activeOnly && !m.Active(prefs)) {
			continue
		}
		if key, err := GetCredential(SavedModelKeyService, m.ID); err == nil && key != "" {
			return key
		}
	}
	return ""
}

func savedModelsPath() (string, error) {
	dir := ConfigDir()
	if dir == "" {
		return "", errors.New("could not determine the muxd config directory")
	}
	return filepath.Join(dir, savedModelsFileName), nil
}

// readSavedModels reads the list and reports whether it has ever been saved.
func readSavedModels() ([]SavedModel, bool, error) {
	path, err := savedModelsPath()
	if err != nil {
		return nil, false, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []SavedModel{}, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("reading %s: %w", savedModelsFileName, err)
	}
	var doc savedModelsDoc
	if err := json.Unmarshal(stripBOM(raw), &doc); err != nil {
		return nil, true, fmt.Errorf("parsing %s: %w", savedModelsFileName, err)
	}
	if doc.Models == nil {
		doc.Models = []SavedModel{}
	}
	return doc.Models, true, nil
}
