// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"github.com/batalabs/muxd/internal/provider"
)

const zaiAPIOrigin = "https://api.z.ai"

// hostedUpstream returns the provider client for a hosted model's stored
// provider name. A hosted model stores zaiCodingChoice for the Z.ai GLM
// Coding Plan, the same value the built-in Hub's Models page uses.
func hostedUpstream(name string) (provider.Provider, error) {
	return hostedUpstreamAt(name, zaiAPIOrigin)
}

// hostedUpstreamAt is hostedUpstream with the Z.ai origin given, for tests.
// Each Z.ai model gets its endpoint explicitly: provider.SetZAICodingPlan is
// process-wide, so the Hub must neither flip it per request nor depend on how
// a worker in the same process has set it.
func hostedUpstreamAt(name, zaiOrigin string) (provider.Provider, error) {
	switch name {
	case "zai":
		return zaiEndpoint(zaiOrigin + "/api/paas/v4"), nil
	case zaiCodingChoice:
		return zaiEndpoint(zaiOrigin + "/api/coding/paas/v4"), nil
	}
	return provider.GetProvider(name)
}

// zaiEndpoint is a Z.ai provider bound to one endpoint, so a Hub can serve
// pay-as-you-go and Coding Plan models side by side.
func zaiEndpoint(baseURL string) provider.Provider {
	return &provider.ZAIProvider{BaseURL: baseURL}
}
