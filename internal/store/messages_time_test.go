// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

func TestStore_GetMessagesCarriesTimes(t *testing.T) {
	s := testStore(t)
	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().UTC().Add(-time.Minute)
	if err := s.AppendMessage(sess.ID, "user", "hello", 1); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() ([]time.Time, error){
		"GetMessages": func() ([]time.Time, error) {
			msgs, err := s.GetMessages(sess.ID)
			return times(msgs), err
		},
		"GetMessagesAfterSequence": func() ([]time.Time, error) {
			msgs, err := s.GetMessagesAfterSequence(sess.ID, 0)
			return times(msgs), err
		},
	} {
		t.Run(name+" sets each message's stored time", func(t *testing.T) {
			got, err := read()
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Before(before) || got[0].After(time.Now().Add(time.Minute)) || got[0].Location() != time.UTC {
				t.Fatalf("times = %v, want one UTC time near now", got)
			}
		})
	}
}

func times(msgs []domain.TranscriptMessage) []time.Time {
	out := make([]time.Time, len(msgs))
	for i, msg := range msgs {
		out[i] = msg.CreatedAt
	}
	return out
}

func TestParseStoredTime(t *testing.T) {
	tests := []struct {
		name, in string
		want     time.Time
	}{
		{"reads SQLite datetime as UTC", "2026-11-30 14:05:09", time.Date(2026, 11, 30, 14, 5, 9, 0, time.UTC)},
		{"reads RFC 3339", "2026-11-30T14:05:09+01:00", time.Date(2026, 11, 30, 13, 5, 9, 0, time.UTC)},
		{"returns zero for an unreadable time", "yesterday", time.Time{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseStoredTime(tc.in); !got.Equal(tc.want) {
				t.Fatalf("parseStoredTime(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
