// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"errors"
	"net/http"

	"github.com/batalabs/muxd/internal/domain"
)

// runningChannel is one agent's channel and, once routing, how to end it.
type runningChannel struct {
	ch     Channel
	cancel context.CancelFunc
}

func (run *runningChannel) start(r *ChannelRouter, base context.Context) {
	ctx, cancel := context.WithCancel(base)
	run.cancel = cancel
	go r.routeChannel(ctx, run.ch)
}

func (run *runningChannel) stop() {
	if run.cancel != nil {
		run.cancel()
	}
	run.ch.Stop()
}

// setAgentChannel replaces the channel that serves one agent; nil removes it.
// A channel set after Start begins routing at once.
func (r *ChannelRouter) setAgentChannel(agentID string, ch Channel) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old := r.agents[agentID]; old != nil {
		old.stop()
		delete(r.agents, agentID)
	}
	if ch == nil || r.stopped {
		return
	}
	run := &runningChannel{ch: agentChannel{Channel: ch, agentID: agentID}}
	r.agents[agentID] = run
	if r.base != nil {
		run.start(r, r.base)
	}
}

// agentChannel addresses every message it receives to one agent, so replies
// go out with that agent's own Slack app.
type agentChannel struct {
	Channel
	agentID string
}

func (c agentChannel) Start(ctx context.Context) (<-chan ChannelMessage, error) {
	in, err := c.Channel.Start(ctx)
	if err != nil {
		return nil, err
	}
	out := make(chan ChannelMessage)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-in:
				if !ok {
					return
				}
				msg.WorkerID = c.agentID
				select {
				case out <- msg:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// agentSlackConfig returns the Slack app an agent answers with, reporting
// false until both of its tokens are saved.
func (h *Hub) agentSlackConfig(agent *domain.Worker) (SlackChannelConfig, bool, error) {
	bot, err := h.agentSecret(agent, slackBotToken)
	if err != nil {
		return SlackChannelConfig{}, false, err
	}
	app, err := h.agentSecret(agent, slackAppToken)
	if err != nil {
		return SlackChannelConfig{}, false, err
	}
	if bot == "" || app == "" {
		return SlackChannelConfig{}, false, nil
	}
	return SlackChannelConfig{BotToken: bot, AppToken: app}, true, nil
}

func (h *Hub) buildAgentChannel(cfg SlackChannelConfig) Channel {
	if h.newAgentChannel != nil {
		return h.newAgentChannel(cfg)
	}
	return NewSlackChannel(cfg)
}

// loadAgentChannels gives each agent with saved Slack tokens its own channel.
func (h *Hub) loadAgentChannels() {
	if h.store == nil || h.router == nil {
		return
	}
	agents, err := h.store.ListWorkers()
	if err != nil {
		h.warnf("listing agents for their channels: %v", err)
		return
	}
	for i := range agents {
		h.applyAgentChannel(&agents[i])
	}
}

// refreshAgentChannel applies an agent's saved channel settings after an edit.
func (h *Hub) refreshAgentChannel(agentID string) {
	if h.store == nil || h.router == nil {
		return
	}
	agent, err := h.store.GetWorker(agentID)
	if err != nil {
		h.router.setAgentChannel(agentID, nil)
		return
	}
	h.applyAgentChannel(agent)
}

func (h *Hub) applyAgentChannel(agent *domain.Worker) {
	cfg, ok, err := h.agentSlackConfig(agent)
	if err != nil {
		h.warnf("agent %s: Slack channel not started: %v", agent.ID, err)
	}
	if !ok {
		h.router.setAgentChannel(agent.ID, nil)
		return
	}
	h.router.setAgentChannel(agent.ID, h.buildAgentChannel(cfg))
}

// forgetAgent stops a deleted agent's channel and removes its secrets.
func (h *Hub) forgetAgent(agentID string) {
	if h.router != nil {
		h.router.setAgentChannel(agentID, nil)
	}
	if err := h.deleteAgentSecrets(agentID); err != nil {
		h.warnf("agent %s: %v", agentID, err)
	}
}

// discardAgentSecrets removes secrets saved for an agent that was not created.
func (h *Hub) discardAgentSecrets(agentID string) {
	if err := h.deleteAgentSecrets(agentID); err != nil {
		h.warnf("agent %s: %v", agentID, err)
	}
}

// writeAgentConfigError answers a channel config that could not be saved. It
// never echoes the config, which may hold secrets.
func (h *Hub) writeAgentConfigError(w http.ResponseWriter, agentID string, err error) {
	if errors.Is(err, errInvalidChannelConfig) {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "channel_config must be a JSON object of channel settings"})
		return
	}
	h.warnf("agent %s: %v", agentID, err)
	writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save the agent's channel secrets"})
}
