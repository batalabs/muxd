// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// HostedProvider connects an enrolled worker to its Hub's inference endpoint.
type HostedProvider struct {
	endpoint   string
	credential string
	client     *http.Client
}

func NewHostedProvider(origin, workerID, credential string) (*HostedProvider, error) {
	host, err := workerHubURL(origin)
	if err != nil || (host.Path != "" && host.Path != "/") || !sessionIdentifier.MatchString(workerID) || credential == "" {
		return nil, errors.New("invalid worker inference configuration")
	}
	return &HostedProvider{
		endpoint:   host.Scheme + "://" + host.Host + "/api/worker/" + workerID + "/inference",
		credential: credential,
		client:     &http.Client{Timeout: hostedExecutionLifetime, CheckRedirect: noHubRedirect, Transport: workerHubTransport(origin)},
	}, nil
}

func (p *HostedProvider) Name() string { return "hub" }

func (p *HostedProvider) FetchModels(_ string) ([]domain.APIModelInfo, error) {
	return nil, errors.New("select hosted models through the Hub")
}

func (p *HostedProvider) StreamMessage(ctx context.Context, _ string, model string, history []domain.TranscriptMessage,
	tools []provider.ToolSpec, system string, callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	var zero provider.Usage
	turn, ok := provider.HostedExecutionFrom(ctx)
	modelID, hosted := provider.HostedModelID(model)
	if !ok || !hosted {
		return nil, "", zero, errors.New("this hosted session must be submitted through its Hub")
	}
	payload, err := json.Marshal(provider.HostedStreamRequest{SessionID: turn.SessionID, ModelID: modelID, History: history, Tools: tools, System: system})
	if err != nil || len(payload) > maxHostedRequestBytes {
		return nil, "", zero, errors.New("hosted inference request exceeds the supported context size")
	}
	resp, err := p.request(ctx, p.endpoint, turn.Grant, bytes.NewReader(payload))
	if err != nil {
		return nil, "", zero, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil, "", zero, errors.New("the Hub refused this hosted model call: the turn's permission to use the model expired or was withdrawn; send the message again")
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != provider.HostedStreamMediaType {
		return nil, "", zero, fmt.Errorf("hosted inference unavailable (HTTP %d)", resp.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
	for {
		var event provider.HostedStreamEvent
		if err := decoder.Decode(&event); err != nil {
			if ctx.Err() != nil {
				return nil, "", zero, ctx.Err()
			}
			return nil, "", zero, errors.New("Hub inference stream ended before the result")
		}
		switch event.Kind {
		case "text":
			if callbacks.OnText != nil {
				callbacks.OnText(event.Text)
			}
		case "thinking":
			if callbacks.OnThinking != nil {
				callbacks.OnThinking(event.Text)
			}
		case "result":
			if event.Usage == nil {
				return nil, "", zero, errors.New("Hub inference result was incomplete")
			}
			return event.Blocks, event.StopReason, *event.Usage, nil
		case "error":
			return nil, "", zero, errors.New(event.Text)
		}
	}
}

func (p *HostedProvider) CloseHostedExecution(grant string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := p.request(ctx, p.endpoint+"/close", grant, nil); err == nil {
		resp.Body.Close()
	}
}

func (p *HostedProvider) request(ctx context.Context, endpoint, grant string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, errors.New("could not construct Hub inference request")
	}
	req.Header.Set("Authorization", "Bearer "+p.credential)
	req.Header.Set(provider.HostedGrantHeader, grant)
	req.Header.Set("Content-Type", "application/json")
	return p.client.Do(req)
}
