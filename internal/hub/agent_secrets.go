// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
)

// Agent secrets (Slack tokens, the password of the planned email channel, and
// the GitHub webhook secret) live in the credential store under
// agentSecretService, one entry per agent and field. The agent's row keeps the
// other channel settings and, in its channel config, a "<key>_saved" marker
// for each secret that is stored.
const (
	agentSecretService = "muxd agent secrets"
	savedMarkerSuffix  = "_saved"
)

// agentSecretField names one secret in an agent's channel config.
type agentSecretField struct{ channel, key string }

func (f agentSecretField) name() string { return f.channel + "." + f.key }

var (
	slackBotToken = agentSecretField{"slack", "bot_token"}
	slackAppToken = agentSecretField{"slack", "app_token"}
	emailPassword = agentSecretField{"email", "password"}
	// The Hub generates the webhook secret; clients cannot set it, and rows
	// from earlier releases kept it in their webhook_secret column.
	webhookSecretField = agentSecretField{"webhook", "secret"}

	agentSecretFields = [...]agentSecretField{slackBotToken, slackAppToken, emailPassword, webhookSecretField}
)

var errInvalidChannelConfig = errors.New("invalid channel config")

func agentSecretUser(agentID string, f agentSecretField) string { return agentID + ":" + f.name() }

// agentSecretStore keeps agent secrets, keyed by agentSecretUser.
type agentSecretStore interface {
	Get(user string) (string, error)
	Set(user, value string) error
	Delete(user string) error
}

// credentialAgentSecrets uses the muxd credential store: the operating system
// keyring, or the 0600 credentials file when it is unavailable.
type credentialAgentSecrets struct{}

func (credentialAgentSecrets) Get(user string) (string, error) {
	return config.GetCredential(agentSecretService, user)
}

func (credentialAgentSecrets) Set(user, value string) error {
	return config.SetCredential(agentSecretService, user, value, os.Stderr)
}

func (credentialAgentSecrets) Delete(user string) error {
	return config.DeleteCredential(agentSecretService, user)
}

func (h *Hub) secretStore() agentSecretStore {
	if h.agentSecrets == nil {
		return credentialAgentSecrets{}
	}
	return h.agentSecrets
}

// channelConfig is an agent's channel config: settings per channel. Values
// stay raw so settings this code does not know survive a rewrite.
type channelConfig map[string]map[string]json.RawMessage

func parseChannelConfig(raw string) (channelConfig, error) {
	cfg := channelConfig{}
	if strings.TrimSpace(raw) == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidChannelConfig, err)
	}
	if cfg == nil {
		cfg = channelConfig{}
	}
	return cfg, nil
}

// value returns a secret kept in the config itself, which only rows written
// before secrets moved to the credential store have.
func (c channelConfig) value(f agentSecretField) string {
	var s string
	_ = json.Unmarshal(c[f.channel][f.key], &s)
	return s
}

func (c channelConfig) saved(f agentSecretField) bool {
	var saved bool
	_ = json.Unmarshal(c[f.channel][f.key+savedMarkerSuffix], &saved)
	return saved
}

func (c channelConfig) markSaved(f agentSecretField) {
	if c[f.channel] == nil {
		c[f.channel] = map[string]json.RawMessage{}
	}
	delete(c[f.channel], f.key)
	c[f.channel][f.key+savedMarkerSuffix] = json.RawMessage("true")
}

// takeSecrets removes every secret and saved marker and returns the
// client-settable secrets that had a value.
func (c channelConfig) takeSecrets() map[agentSecretField]string {
	secrets := map[agentSecretField]string{}
	for _, f := range agentSecretFields {
		if v := c.value(f); v != "" && f != webhookSecretField {
			secrets[f] = v
		}
		delete(c[f.channel], f.key)
		delete(c[f.channel], f.key+savedMarkerSuffix)
	}
	return secrets
}

func (c channelConfig) encode() string {
	for channel, settings := range c {
		if len(settings) == 0 {
			delete(c, channel)
		}
	}
	data, err := json.Marshal(c)
	if err != nil {
		return "{}"
	}
	return string(data)
}

// setting returns a non-secret string setting, such as the Slack channel.
func (c channelConfig) setting(channel, key string) string {
	var s string
	_ = json.Unmarshal(c[channel][key], &s)
	return s
}

// publicChannelConfig is an agent's channel config without secrets or saved
// markers, for API responses.
func publicChannelConfig(raw string) string {
	cfg, err := parseChannelConfig(raw)
	if err != nil {
		return "{}"
	}
	cfg.takeSecrets()
	return cfg.encode()
}

// agentSecretStatus reports "saved" or "not set" for each secret field.
func agentSecretStatus(agent *domain.Worker) map[string]string {
	cfg, _ := parseChannelConfig(agent.ChannelConfig)
	status := make(map[string]string, len(agentSecretFields))
	for _, f := range agentSecretFields {
		status[f.name()] = secretStatus(cfg, f)
	}
	if agent.WebhookSecret != "" {
		status[webhookSecretField.name()] = "saved"
	}
	return status
}

func secretStatus(cfg channelConfig, f agentSecretField) string {
	if cfg.saved(f) || cfg.value(f) != "" {
		return "saved"
	}
	return "not set"
}

// agentView is the API form of an agent: its channel config without secrets,
// and whether each secret is saved.
type agentView struct {
	*domain.Worker
	ChannelConfig  string            `json:"channel_config"`
	ChannelSecrets map[string]string `json:"channel_secrets"`
}

func newAgentView(agent *domain.Worker) agentView {
	return agentView{
		Worker:         agent,
		ChannelConfig:  publicChannelConfig(agent.ChannelConfig),
		ChannelSecrets: agentSecretStatus(agent),
	}
}

// storeAgentSecret saves a secret and reads it back, so a store that reports
// success without keeping the value is treated as a failure.
func (h *Hub) storeAgentSecret(agentID string, f agentSecretField, value string) error {
	user := agentSecretUser(agentID, f)
	secrets := h.secretStore()
	if err := secrets.Set(user, value); err != nil {
		return fmt.Errorf("saving the agent's %s: %w", f.name(), err)
	}
	got, err := secrets.Get(user)
	if err != nil {
		return fmt.Errorf("reading back the agent's %s: %w", f.name(), err)
	}
	if got != value {
		return fmt.Errorf("the credential store did not keep the agent's %s", f.name())
	}
	return nil
}

// saveAgentChannelConfig moves the secrets in submitted into the credential
// store and returns the config the agent's row keeps. A secret left blank
// keeps the one already saved for the agent; previous is the row's current
// config ("" for a new agent).
func (h *Hub) saveAgentChannelConfig(agentID, submitted, previous string) (string, error) {
	next, err := parseChannelConfig(submitted)
	if err != nil {
		return "", err
	}
	prev, _ := parseChannelConfig(previous)
	secrets := next.takeSecrets()
	for _, f := range agentSecretFields {
		value := secrets[f]
		if value == "" {
			// A secret a failed migration left in the row moves now.
			value = prev.value(f)
		}
		switch {
		case value != "":
			if err := h.storeAgentSecret(agentID, f, value); err != nil {
				return "", err
			}
			next.markSaved(f)
		case prev.saved(f):
			next.markSaved(f)
		}
	}
	return next.encode(), nil
}

// agentSecret returns one of an agent's channel secrets, or "" when none is
// saved. Every reader of agent secrets goes through it.
func (h *Hub) agentSecret(agent *domain.Worker, f agentSecretField) (string, error) {
	cfg, err := parseChannelConfig(agent.ChannelConfig)
	if err != nil {
		return "", err
	}
	if v := cfg.value(f); v != "" && f != webhookSecretField {
		return v, nil
	}
	if !cfg.saved(f) {
		if f == webhookSecretField {
			return agent.WebhookSecret, nil
		}
		return "", nil
	}
	v, err := h.secretStore().Get(agentSecretUser(agent.ID, f))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading the agent's %s: %w", f.name(), err)
	}
	return v, nil
}

// saveAgentWebhookSecret stores a new agent's webhook secret and returns its
// channel config with the saved marker.
func (h *Hub) saveAgentWebhookSecret(agentID, config, secret string) (string, error) {
	if err := h.storeAgentSecret(agentID, webhookSecretField, secret); err != nil {
		return "", err
	}
	cfg, err := parseChannelConfig(config)
	if err != nil {
		return "", err
	}
	cfg.markSaved(webhookSecretField)
	return cfg.encode(), nil
}

// deleteAgentSecrets removes every secret saved for an agent.
func (h *Hub) deleteAgentSecrets(agentID string) error {
	var errs []error
	for _, f := range agentSecretFields {
		if err := h.secretStore().Delete(agentSecretUser(agentID, f)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			errs = append(errs, fmt.Errorf("removing the agent's %s: %w", f.name(), err))
		}
	}
	return errors.Join(errs...)
}

// migrateAgentSecrets moves channel secrets that earlier releases kept in
// agent rows into the credential store. A secret that cannot be saved stays
// in its row, is still used, and is moved at the next start or edit.
func (h *Hub) migrateAgentSecrets() {
	if h.store == nil {
		return
	}
	agents, err := h.store.ListWorkers()
	if err != nil {
		h.warnf("listing agents to move their channel secrets: %v", err)
		return
	}
	for i := range agents {
		h.migrateAgentRow(&agents[i])
	}
}

func (h *Hub) migrateAgentRow(agent *domain.Worker) {
	cfg, err := parseChannelConfig(agent.ChannelConfig)
	if err != nil {
		h.warnf("agent %s: channel config left unchanged: %v", agent.ID, err)
		return
	}
	moved := false
	for _, f := range agentSecretFields {
		value := cfg.value(f)
		if f == webhookSecretField {
			value = ""
			if !cfg.saved(f) {
				value = agent.WebhookSecret
			}
		}
		if value == "" {
			continue
		}
		if err := h.storeAgentSecret(agent.ID, f, value); err != nil {
			h.warnf("agent %s: keeping its %s in the agent database: %v", agent.ID, f.name(), err)
			continue
		}
		cfg.markSaved(f)
		moved = true
	}
	if moved {
		agent.ChannelConfig = cfg.encode()
		if err := h.store.UpdateWorker(agent); err != nil {
			// The secrets are now in both places; the row is rewritten next start.
			h.warnf("agent %s: removing moved secrets from the agent database: %v", agent.ID, err)
			return
		}
		h.logf("agent %s: secrets moved to the credential store", agent.ID)
	}
	if agent.WebhookSecret != "" && cfg.saved(webhookSecretField) {
		h.clearWebhookColumn(agent)
	}
}

// clearWebhookColumn empties the webhook_secret column of an agent whose
// secret is marked saved, first saving the column's value again if the
// credential store no longer has one.
func (h *Hub) clearWebhookColumn(agent *domain.Worker) {
	if stored, err := h.secretStore().Get(agentSecretUser(agent.ID, webhookSecretField)); err != nil || stored == "" {
		if err := h.storeAgentSecret(agent.ID, webhookSecretField, agent.WebhookSecret); err != nil {
			h.warnf("agent %s: keeping its webhook secret in the agent database: %v", agent.ID, err)
			return
		}
	}
	if err := h.store.ClearWorkerWebhookSecret(agent.ID); err != nil {
		h.warnf("agent %s: %v", agent.ID, err)
		return
	}
	agent.WebhookSecret = ""
}

// createAgent inserts a new agent. Its webhook secret, if any, lives in the
// credential store, so the row's webhook_secret column is always empty.
func (h *Hub) createAgent(agent *domain.Worker) error {
	agent.WebhookSecret = ""
	return h.store.CreateWorker(agent)
}

// warnf logs a problem to the Hub log and stderr.
func (h *Hub) warnf(format string, args ...any) {
	h.logf(format, args...)
	fmt.Fprintf(os.Stderr, "muxd hub: "+format+"\n", args...)
}
