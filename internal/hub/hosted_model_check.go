// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// modelKeyCheckTimeout bounds the provider call made before saving a key.
const modelKeyCheckTimeout = 12 * time.Second

// modelKeyCheck is what trying a provider key before saving it found.
type modelKeyCheck struct {
	// rejected means the provider refused the key; it is not saved.
	rejected bool
	// warning is shown with the saved notice when something looks off.
	warning string
}

const rejectedKeyMessage = "The provider rejected this key. Check that you copied the API key itself (not its ID or name) and chose the right provider or plan."

// providerStatus is the HTTP status in a provider error, or 0.
func providerStatus(err error) int {
	var apiErr *provider.APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode
	}
	if m := httpStatusInError.FindStringSubmatch(err.Error()); m != nil {
		status, _ := strconv.Atoi(m[1])
		return status
	}
	return 0
}

// checkModelKey lists the provider's models with key, which every hosted
// provider supports without spending tokens. A refused key is rejected; any
// other failure only warns, since the Hub may simply be unable to check.
func (h *Hub) checkModelKey(ctx context.Context, providerID, model, key string) modelKeyCheck {
	if !h.accounts.verifyModelKeys {
		return modelKeyCheck{}
	}
	factory := h.accounts.modelProvider
	if factory == nil {
		factory = hostedUpstream
	}
	upstream, err := factory(providerID)
	if err != nil {
		return modelKeyCheck{}
	}
	type listing struct {
		models []domain.APIModelInfo
		err    error
	}
	done := make(chan listing, 1)
	go func() {
		models, err := upstream.FetchModels(key)
		done <- listing{models, err}
	}()
	ctx, cancel := context.WithTimeout(ctx, modelKeyCheckTimeout)
	defer cancel()
	var got listing
	select {
	case got = <-done:
	case <-ctx.Done():
		return modelKeyCheck{warning: "The Hub could not reach the provider to check the key; it was saved anyway."}
	}
	if got.err != nil {
		switch status := providerStatus(got.err); status {
		case 401, 403:
			return modelKeyCheck{rejected: true}
		case 0:
			return modelKeyCheck{warning: "The Hub could not reach the provider to check the key; it was saved anyway."}
		default:
			h.warnf("checking a %s key: HTTP %d", providerID, status)
			return modelKeyCheck{warning: "The provider could not confirm the key (HTTP " + strconv.Itoa(status) + "); it was saved anyway."}
		}
	}
	if model != "" && len(got.models) > 0 && !listsModel(got.models, model) {
		return modelKeyCheck{warning: "The key works, but the provider's model list does not include " + model + ". Check the model ID if it fails."}
	}
	return modelKeyCheck{}
}

func listsModel(models []domain.APIModelInfo, id string) bool {
	for _, m := range models {
		if m.ID == id {
			return true
		}
	}
	return false
}
