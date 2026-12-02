// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"context"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/tools"
)

// hubDispatchCallbacks adapts an enrolled worker's Hub client to the
// hub_discovery and hub_dispatch tool callbacks. Both pass the calling
// session's ID, so the Hub acts for that session's owner.
func hubDispatchCallbacks(client *hub.NodeClient) (
	func(context.Context, string) ([]tools.HubNodeInfo, error),
	func(context.Context, tools.HubDispatchRequest) (tools.HubDispatchResult, error),
) {
	discover := func(ctx context.Context, sessionID string) ([]tools.HubNodeInfo, error) {
		peers, err := client.Peers(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		workers := make([]tools.HubNodeInfo, 0, len(peers))
		for _, p := range peers {
			workers = append(workers, tools.HubNodeInfo{ID: p.ID, Name: p.Name, Status: p.Status, Version: p.Version,
				Platform: p.Platform, Arch: p.Arch, Model: p.Model, Models: p.Models, Tools: p.Tools, MCPTools: p.MCPTools})
		}
		return workers, nil
	}
	dispatch := func(ctx context.Context, req tools.HubDispatchRequest) (tools.HubDispatchResult, error) {
		r, err := client.Dispatch(ctx, hub.DispatchRequest{Session: req.SessionID, Target: req.Worker, Prompt: req.Prompt, Model: req.Model})
		if err != nil {
			return tools.HubDispatchResult{}, err
		}
		return tools.HubDispatchResult{Worker: r.Worker, SessionID: r.SessionID, Model: r.Model, Status: r.Status,
			Text: r.Text, Truncated: r.Truncated, Error: r.Error, AskPrompt: r.AskPrompt}, nil
	}
	return discover, dispatch
}
