// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// ErrorKind classifies a provider failure by what the user should do next.
type ErrorKind string

// Provider error kinds.
const (
	KindAuth          ErrorKind = "auth"            // missing, invalid or revoked API key
	KindQuota         ErrorKind = "quota"           // no credit, balance or plan
	KindRateLimited   ErrorKind = "rate_limited"    // too many requests; retry later
	KindModelNotFound ErrorKind = "model_not_found" // model unknown or not installed
	KindUnavailable   ErrorKind = "unavailable"     // overloaded or server error
	KindBadRequest    ErrorKind = "bad_request"     // the provider rejected the request
	KindNetwork       ErrorKind = "network"         // the provider could not be reached
	KindUnknown       ErrorKind = "unknown"
)

// ProviderError is a classified failure from a model provider. Message is a
// short plain-language explanation with the next step; Raw is the
// provider's own text. Detect it with AsProviderError or errors.As with a
// **ProviderError target. It marshals to JSON (Err excluded) so it can cross
// process boundaries and be rebuilt with json.Unmarshal.
type ProviderError struct {
	Kind     ErrorKind `json:"kind"`
	Provider string    `json:"provider"`         // provider ID, e.g. "zai"
	Status   int       `json:"status,omitempty"` // HTTP status, 0 when none
	Message  string    `json:"message"`
	Raw      string    `json:"raw,omitempty"`
	// Err is the underlying error: an *APIError for HTTP and mid-stream
	// failures (keeping retry metadata), or the transport error.
	Err error `json:"-"`
}

// Error returns Message followed by the provider's raw text.
func (e *ProviderError) Error() string {
	if e.Raw == "" {
		return e.Message
	}
	where := e.Provider
	if e.Status > 0 {
		where = fmt.Sprintf("%s HTTP %d", e.Provider, e.Status)
	}
	return fmt.Sprintf("%s (%s: %s)", e.Message, where, e.Raw)
}

// Unwrap returns the underlying error.
func (e *ProviderError) Unwrap() error { return e.Err }

// Is reports whether target is a *ProviderError of the same Kind, and the
// same Provider when target names one, so callers can match a class of
// failure with errors.Is(err, &ProviderError{Kind: KindQuota}).
func (e *ProviderError) Is(target error) bool {
	t, ok := target.(*ProviderError)
	if !ok {
		return false
	}
	return t.Kind == e.Kind && (t.Provider == "" || t.Provider == e.Provider)
}

// Retryable reports whether trying the same request again later can succeed.
func (e *ProviderError) Retryable() bool {
	switch e.Kind {
	case KindRateLimited, KindUnavailable, KindNetwork:
		return true
	}
	return false
}

// AsProviderError returns the first *ProviderError in err's chain.
func AsProviderError(err error) (*ProviderError, bool) {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe, true
	}
	return nil, false
}

// providerLabel returns the display name for a provider ID.
func providerLabel(id string) string {
	switch id {
	case "anthropic":
		return "Anthropic"
	case "openai":
		return "OpenAI"
	case "zai":
		return "Z.ai"
	case "grok":
		return "xAI"
	case "mistral":
		return "Mistral"
	case "fireworks":
		return "Fireworks"
	case "deepinfra":
		return "DeepInfra"
	case "ollama":
		return "Ollama"
	}
	return id
}

// providerErrorBody covers the error bodies of Anthropic, OpenAI-compatible
// providers ({"error":{"type","message","code"}}) and Ollama ({"error":"..."}).
type providerErrorBody struct {
	Error   json.RawMessage `json:"error"`
	Message string          `json:"message"`
}

type providerErrorDetail struct {
	Type    string          `json:"type"`
	Message string          `json:"message"`
	Code    json.RawMessage `json:"code"`
}

// parseErrorBody extracts the error type, code and message from a provider
// error body. The message falls back to the trimmed body.
func parseErrorBody(body []byte) (errType, code, message string) {
	var parsed providerErrorBody
	if json.Unmarshal(body, &parsed) == nil {
		var detail providerErrorDetail
		var text string
		switch {
		case json.Unmarshal(parsed.Error, &detail) == nil && (detail.Message != "" || detail.Type != ""):
			return detail.Type, strings.Trim(string(detail.Code), `"`), detail.Message
		case json.Unmarshal(parsed.Error, &text) == nil && text != "":
			return "", "", text
		case parsed.Message != "":
			return "", "", parsed.Message
		}
	}
	return "", "", strings.TrimSpace(string(body))
}

// newHTTPError builds the ProviderError for an HTTP error response from
// provider, wrapping an *APIError that keeps the retry metadata.
func newHTTPError(provider, model string, status int, header http.Header, body []byte) *ProviderError {
	errType, code, message := parseErrorBody(body)
	if message == "" {
		message = http.StatusText(status)
	}
	kind := classifyError(provider, status, errType, code, message)
	return &ProviderError{
		Kind:     kind,
		Provider: provider,
		Status:   status,
		Message:  kindMessage(kind, provider, model),
		Raw:      rawText(errType, code, message),
		Err:      NewAPIError(status, errType, message, header),
	}
}

// newStreamAPIError builds the ProviderError for an error event sent in the
// middle of a stream.
func newStreamAPIError(provider, model string, apiErr *APIError) *ProviderError {
	kind := classifyError(provider, 0, apiErr.ErrorType, "", apiErr.Message)
	if kind == KindUnknown && apiErr.IsRetryable() {
		kind = KindUnavailable
	}
	return &ProviderError{
		Kind:     kind,
		Provider: provider,
		Message:  kindMessage(kind, provider, model),
		Raw:      rawText(apiErr.ErrorType, "", apiErr.Message),
		Err:      apiErr,
	}
}

// newNetworkError builds the ProviderError for a request that never got an
// HTTP response.
func newNetworkError(provider, model string, err error) *ProviderError {
	return &ProviderError{
		Kind:     KindNetwork,
		Provider: provider,
		Message:  kindMessage(KindNetwork, provider, model),
		Raw:      err.Error(),
		Err:      err,
	}
}

// rawText is the provider's error text, led by its error type or code so
// the detail line identifies the failure exactly.
func rawText(errType, code, message string) string {
	switch {
	case errType != "":
		return errType + ": " + message
	case code != "":
		return code + ": " + message
	}
	return message
}

var quotaHints = []string{"insufficient balance", "credit balance", "billing", "recharge", "exceeded your current quota", "payment required", "out of credits"}

// classifyError maps a provider failure to an ErrorKind. Provider-specific
// codes win over the error type, which wins over the HTTP status.
func classifyError(provider string, status int, errType, code, message string) ErrorKind {
	lower := strings.ToLower(message)
	if provider == "zai" {
		// Z.ai business codes: 1000-1004 authentication, 1113 no balance or
		// plan, 1301/1302/1303 content or rate limits.
		switch code {
		case "1000", "1001", "1002", "1003", "1004":
			return KindAuth
		case "1113":
			return KindQuota
		case "1302", "1303", "1305":
			return KindRateLimited
		case "1211":
			return KindModelNotFound
		}
	}
	if provider == "ollama" && strings.Contains(lower, "not found") && strings.Contains(lower, "model") {
		return KindModelNotFound
	}
	if code == "insufficient_quota" || errType == "insufficient_quota" {
		return KindQuota
	}
	for _, hint := range quotaHints {
		if strings.Contains(lower, hint) {
			return KindQuota
		}
	}
	switch errType {
	case "authentication_error", "permission_error":
		return KindAuth
	case "billing_error":
		return KindQuota
	case "rate_limit_error":
		return KindRateLimited
	case "not_found_error":
		return KindModelNotFound
	case "overloaded_error", "api_error":
		return KindUnavailable
	}
	switch code {
	case "invalid_api_key":
		return KindAuth
	case "model_not_found":
		return KindModelNotFound
	case "rate_limit_exceeded":
		return KindRateLimited
	}
	switch {
	case status == 401 || status == 403:
		return KindAuth
	case status == 402:
		return KindQuota
	case status == 404:
		return KindModelNotFound
	case status == 429:
		return KindRateLimited
	case status == 408 || status == 529 || status >= 500:
		return KindUnavailable
	case status == 400 || status == 413 || status == 422:
		return KindBadRequest
	}
	return KindUnknown
}

// kindMessage returns the plain-language explanation and next step for kind.
func kindMessage(kind ErrorKind, provider, model string) string {
	label := providerLabel(provider)
	switch kind {
	case KindAuth:
		if provider == "ollama" {
			return "Ollama refused the request. Check the Ollama server's access settings."
		}
		return fmt.Sprintf("%s rejected the API key. Set a valid key with /config set %s.api_key <key>.", label, provider)
	case KindQuota:
		if provider == "zai" {
			return "Your Z.ai account has no balance or plan. Top up or subscribe to a coding plan at z.ai, then try again."
		}
		return fmt.Sprintf("Your %s account has no credit or active plan. Add credit in the %s console, then try again.", label, label)
	case KindRateLimited:
		return fmt.Sprintf("%s is rate limiting requests. Wait a moment and try again, or switch models with /model.", label)
	case KindModelNotFound:
		if provider == "ollama" {
			return fmt.Sprintf("Model %q is not installed in Ollama. Run `ollama pull %s`, then try again.", model, model)
		}
		return fmt.Sprintf("%s does not offer model %q. Pick another model with /model.", label, model)
	case KindUnavailable:
		return fmt.Sprintf("%s is overloaded or unavailable right now. Try again in a minute, or switch models with /model.", label)
	case KindBadRequest:
		return fmt.Sprintf("%s rejected the request. If the conversation is very long, /compact can help.", label)
	case KindNetwork:
		if provider == "ollama" {
			return fmt.Sprintf("Ollama is not running at %s. Start it with `ollama serve`, then try again.", ollamaBaseURL)
		}
		return fmt.Sprintf("Could not reach %s. Check your network connection or proxy, then try again.", label)
	}
	return fmt.Sprintf("%s returned an error. The provider's message is below.", label)
}

// imageErrorMessage replaces Message for a 400 on a request carrying images.
// The agent matches "may not support images" to strip images from history.
const imageErrorMessage = "This model may not support images. Switch to a vision-capable model, or send the message without the image."

// maxErrorBody caps how much of a provider's error response is read. Error
// bodies are short JSON; a misbehaving endpoint must not exhaust memory.
const maxErrorBody = 64 << 10

// readErrorBody reads at most maxErrorBody bytes of an error response body.
// A short or failed read still lets the caller classify by status.
func readErrorBody(r io.Reader) []byte {
	raw, _ := io.ReadAll(io.LimitReader(r, maxErrorBody))
	return raw
}

// httpErrorResponse reads an HTTP error response from provider and returns
// its ProviderError. A 400 on a request carrying images gets the image hint.
func httpErrorResponse(provider, model string, resp *http.Response, history []domain.TranscriptMessage) error {
	raw := readErrorBody(resp.Body)
	pe := newHTTPError(provider, model, resp.StatusCode, resp.Header, raw)
	if resp.StatusCode == http.StatusBadRequest && historyHasImages(history) {
		pe.Kind = KindBadRequest
		pe.Message = imageErrorMessage
	}
	return pe
}

// requestError wraps a failed HTTP send. A done context is the caller's
// cancellation, not a provider failure, so it stays a plain error.
func requestError(ctx context.Context, provider, model string, err error) error {
	err = fmt.Errorf("sending request: %w", err)
	if ctx.Err() != nil {
		return err
	}
	return newNetworkError(provider, model, err)
}
