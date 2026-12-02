// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"
)

// SlackChannel implements the Channel interface using Slack's Socket Mode.
// Socket Mode maintains a persistent WebSocket connection — no public
// endpoint or webhook URL needed. The bot receives DMs and channel messages
// in real-time.
type SlackChannel struct {
	botToken string
	appToken string
	client   *slack.Client
	socket   *socketmode.Client

	mu         sync.Mutex
	channelMap map[string]string // channel ID → name cache
	userMap    map[string]string // user ID → display name cache
}

// NewSlackChannel creates a new Slack channel from config.
func NewSlackChannel(cfg SlackChannelConfig) *SlackChannel {
	return &SlackChannel{
		botToken:   cfg.BotToken,
		appToken:   cfg.AppToken,
		channelMap: make(map[string]string),
		userMap:    make(map[string]string),
	}
}

func (s *SlackChannel) Type() string { return "slack" }

// Start connects to Slack via Socket Mode and returns a stream of inbound messages.
func (s *SlackChannel) Start(ctx context.Context) (<-chan ChannelMessage, error) {
	s.client = slack.New(
		s.botToken,
		slack.OptionAppLevelToken(s.appToken),
	)
	s.socket = socketmode.New(s.client)

	incoming := make(chan ChannelMessage, 100)

	go func() {
		defer close(incoming)
		for {
			select {
			case <-ctx.Done():
				return
			case evt, ok := <-s.socket.Events:
				if !ok {
					return
				}
				msg := s.handleEvent(evt)
				if msg != nil {
					select {
					case incoming <- *msg:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()

	// Run Socket Mode in background
	go func() {
		if err := s.socket.RunContext(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "slack: socket mode error: %v\n", err)
		}
	}()

	return incoming, nil
}

// Send delivers a message back through Slack.
func (s *SlackChannel) Send(_ context.Context, msg ChannelMessage) error {
	if s.client == nil {
		return fmt.Errorf("slack: client not initialized")
	}

	text := msg.Body
	if len(text) > 2900 {
		text = text[:2897] + "..."
	}

	channelID := msg.ConversationID
	_, _, err := s.client.PostMessage(channelID,
		slack.MsgOptionText(text, false),
		slack.MsgOptionAsUser(true),
	)
	return err
}

// Stop shuts down the Slack connection.
func (s *SlackChannel) Stop() {
	// socketmode.Client closes via context cancellation in Start
}

// handleEvent processes a Socket Mode event and returns a ChannelMessage if relevant.
func (s *SlackChannel) handleEvent(evt socketmode.Event) *ChannelMessage {
	switch evt.Type {
	case socketmode.EventTypeEventsAPI:
		eventsAPIEvent, ok := evt.Data.(slackevents.EventsAPIEvent)
		if !ok {
			return nil
		}
		s.socket.Ack(*evt.Request) //nolint:errcheck

		switch ev := eventsAPIEvent.InnerEvent.Data.(type) {
		case *slackevents.MessageEvent:
			return s.handleMessage(ev)
		case *slackevents.AppMentionEvent:
			return s.handleMention(ev)
		}

	case socketmode.EventTypeSlashCommand:
		cmd, ok := evt.Data.(slack.SlashCommand)
		if !ok {
			return nil
		}
		s.socket.Ack(*evt.Request) //nolint:errcheck
		return &ChannelMessage{
			ChannelType:    "slack",
			ConversationID: cmd.ChannelID,
			From:           cmd.UserID,
			FromName:       s.getUserName(cmd.UserID),
			Body:           cmd.Text,
			IsDM:           false,
			Timestamp:      time.Now(),
		}
	}

	return nil
}

func (s *SlackChannel) handleMessage(ev *slackevents.MessageEvent) *ChannelMessage {
	// Ignore bot messages and messages with no text
	if ev.BotID != "" || ev.Text == "" {
		return nil
	}
	if ev.SubType != "" {
		return nil
	}

	return &ChannelMessage{
		ChannelType:    "slack",
		ConversationID: ev.Channel,
		From:           ev.User,
		FromName:       s.getUserName(ev.User),
		Body:           ev.Text,
		IsDM:           isDirectMessage(ev.Channel),
		Metadata: map[string]string{
			"channel_name": s.getChannelName(ev.Channel),
			"thread_ts":    ev.ThreadTimeStamp,
		},
		Timestamp: time.Now(),
	}
}

func (s *SlackChannel) handleMention(ev *slackevents.AppMentionEvent) *ChannelMessage {
	if ev.BotID != "" {
		return nil
	}

	text := ev.Text
	if idx := strings.Index(text, ">"); idx != -1 {
		text = strings.TrimSpace(text[idx+1:])
	}

	return &ChannelMessage{
		ChannelType:    "slack",
		ConversationID: ev.Channel,
		From:           ev.User,
		FromName:       s.getUserName(ev.User),
		Body:           text,
		IsDM:           false,
		Metadata: map[string]string{
			"channel_name": s.getChannelName(ev.Channel),
			"thread_ts":    ev.ThreadTimeStamp,
		},
		Timestamp: time.Now(),
	}
}

// getUserName resolves a Slack user ID to a display name with caching.
func (s *SlackChannel) getUserName(userID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if name, ok := s.userMap[userID]; ok {
		return name
	}
	if s.client == nil {
		return userID
	}
	user, err := s.client.GetUserInfo(userID)
	if err != nil {
		return userID
	}
	name := user.RealName
	if name == "" {
		name = user.Name
	}
	s.userMap[userID] = name
	return name
}

// getChannelName resolves a Slack channel ID to a name with caching.
func (s *SlackChannel) getChannelName(channelID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if name, ok := s.channelMap[channelID]; ok {
		return name
	}
	if s.client == nil {
		return channelID
	}
	ch, err := s.client.GetConversationInfo(&slack.GetConversationInfoInput{
		ChannelID: channelID,
	})
	if err != nil {
		return channelID
	}
	s.channelMap[channelID] = ch.Name
	return ch.Name
}

// isDirectMessage checks if a channel ID is a DM (starts with "D").
func isDirectMessage(channelID string) bool {
	return len(channelID) > 0 && channelID[0] == 'D'
}
