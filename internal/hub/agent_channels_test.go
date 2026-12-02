// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// fakeChannel records its config and lifecycle instead of connecting to Slack.
type fakeChannel struct {
	cfg      SlackChannelConfig
	in       chan ChannelMessage
	started  chan struct{}
	stopOnce sync.Once
	stopped  chan struct{}
}

func newFakeChannel(cfg SlackChannelConfig) *fakeChannel {
	return &fakeChannel{cfg: cfg, in: make(chan ChannelMessage, 1), started: make(chan struct{}), stopped: make(chan struct{})}
}

func (f *fakeChannel) Type() string { return "slack" }
func (f *fakeChannel) Start(context.Context) (<-chan ChannelMessage, error) {
	close(f.started)
	return f.in, nil
}
func (f *fakeChannel) Send(context.Context, ChannelMessage) error { return nil }
func (f *fakeChannel) Stop()                                      { f.stopOnce.Do(func() { close(f.stopped) }) }

// recordChannels makes h build fake channels and returns them by bot token.
func recordChannels(h *Hub) func() map[string]*fakeChannel {
	var mu sync.Mutex
	made := map[string]*fakeChannel{}
	h.newAgentChannel = func(cfg SlackChannelConfig) Channel {
		mu.Lock()
		defer mu.Unlock()
		ch := newFakeChannel(cfg)
		made[cfg.BotToken] = ch
		return ch
	}
	return func() map[string]*fakeChannel {
		mu.Lock()
		defer mu.Unlock()
		out := make(map[string]*fakeChannel, len(made))
		for k, v := range made {
			out[k] = v
		}
		return out
	}
}

func createAgentWithConfig(t *testing.T, h *Hub, id, submitted string) {
	t.Helper()
	config, err := h.saveAgentChannelConfig(id, submitted, "")
	if err != nil {
		t.Fatal(err)
	}
	a := &domain.Worker{ID: id, Name: id, Role: "agent", Channels: "[]", Triggers: "[]", ToolScope: "[]", Scope: "{}",
		ReviewMode: "auto", Status: "idle", ChannelConfig: config}
	if err := h.store.CreateWorker(a); err != nil {
		t.Fatal(err)
	}
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestAgentChannelsReceiveSavedTokens(t *testing.T) {
	h, _, _ := newAgentSecretsHub(t)
	h.router = NewChannelRouter(h)
	made := recordChannels(h)
	createAgentWithConfig(t, h, "slack-agent", `{"slack":{"bot_token":"`+testBotToken+`","app_token":"`+testAppToken+`"}}`)
	createAgentWithConfig(t, h, "half-agent", `{"slack":{"bot_token":"only-bot"}}`)
	createAgentWithConfig(t, h, "quiet-agent", `{}`)

	h.loadAgentChannels()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.router.Start(ctx)
	t.Cleanup(h.router.Stop)

	channels := made()
	if len(channels) != 1 {
		t.Fatalf("built %d channels, want 1 for the agent with both tokens", len(channels))
	}
	ch := channels[testBotToken]
	if ch == nil || ch.cfg.AppToken != testAppToken {
		t.Fatalf("channel config = %+v", ch)
	}
	waitClosed(t, ch.started, "the agent channel to start")

	t.Run("an edit restarts the channel with the new token", func(t *testing.T) {
		agent := mustGetAgent(t, h, "slack-agent")
		config, err := h.saveAgentChannelConfig(agent.ID, `{"slack":{"bot_token":"xoxb-next"}}`, agent.ChannelConfig)
		if err != nil {
			t.Fatal(err)
		}
		agent.ChannelConfig = config
		if err := h.store.UpdateWorker(agent); err != nil {
			t.Fatal(err)
		}
		h.refreshAgentChannel(agent.ID)
		waitClosed(t, ch.stopped, "the old channel to stop")
		next := made()["xoxb-next"]
		if next == nil || next.cfg.AppToken != testAppToken {
			t.Fatalf("restarted channel = %+v", next)
		}
		waitClosed(t, next.started, "the new channel to start")
	})

	t.Run("deleting the agent stops its channel and removes its secrets", func(t *testing.T) {
		if err := h.store.DeleteWorker("slack-agent"); err != nil {
			t.Fatal(err)
		}
		h.forgetAgent("slack-agent")
		waitClosed(t, made()["xoxb-next"].stopped, "the channel to stop")
		if got, _ := h.secretStore().Get(agentSecretUser("slack-agent", slackBotToken)); got != "" {
			t.Fatalf("bot token %q left after delete", got)
		}
	})
}

func TestAgentChannelStampsAgentID(t *testing.T) {
	inner := newFakeChannel(SlackChannelConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, err := agentChannel{Channel: inner, agentID: "agent-7"}.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inner.in <- ChannelMessage{Body: "hi", WorkerID: "someone-else"}
	select {
	case msg := <-out:
		if msg.WorkerID != "agent-7" || msg.Body != "hi" {
			t.Fatalf("message = %+v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
	cancel()
	select {
	case _, ok := <-out:
		if ok {
			t.Fatal("unexpected message after cancel")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not close after cancel")
	}
}
