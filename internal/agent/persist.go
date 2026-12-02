// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import "github.com/batalabs/muxd/internal/domain"

// persistMessage stores msg for the current session and returns it with Seq
// set to its store sequence. Without a store or session, or when the write
// fails, msg is returned unchanged with Seq 0.
func (a *Service) persistMessage(msg domain.TranscriptMessage, tokens int) domain.TranscriptMessage {
	if a.store == nil || a.session == nil {
		return msg
	}
	var err error
	if len(msg.Blocks) > 0 {
		err = a.store.AppendMessageBlocks(a.session.ID, msg.Role, msg.Blocks, tokens)
	} else {
		err = a.store.AppendMessage(a.session.ID, msg.Role, msg.Content, tokens)
	}
	if err != nil {
		a.errorf("agent: persist %s message: %v", msg.Role, err)
		return msg
	}
	// The agent is the session's only writer, so the newest sequence is ours.
	seq, err := a.store.MessageMaxSequence(a.session.ID)
	if err != nil {
		a.errorf("agent: read message sequence: %v", err)
		return msg
	}
	msg.Seq = seq
	return msg
}

// assignLoadedSequences sets Seq on messages just loaded from the store,
// which are the session's most recent messages in order. Sequences are
// assigned contiguously and never deleted, so the last message holds the
// session's highest sequence.
func (a *Service) assignLoadedSequences(msgs []domain.TranscriptMessage) {
	if len(msgs) == 0 || a.store == nil || a.session == nil {
		return
	}
	maxSeq, err := a.store.MessageMaxSequence(a.session.ID)
	if err != nil {
		a.errorf("agent: read message sequence: %v", err)
		return
	}
	for i := range msgs {
		msgs[i].Seq = maxSeq - (len(msgs) - 1 - i)
	}
}

// compactionCutoff returns the store sequence to cut at so that loading every
// message after it yields exactly the persisted part of tail. It prefers the
// first persisted tail message and falls back to the last persisted dropped
// message. It returns 0 when neither carries a sequence.
func compactionCutoff(dropped, tail []domain.TranscriptMessage) int {
	for _, m := range tail {
		if m.Seq > 0 {
			return m.Seq - 1
		}
	}
	cutoff := 0
	for _, m := range dropped {
		cutoff = max(cutoff, m.Seq)
	}
	return cutoff
}
