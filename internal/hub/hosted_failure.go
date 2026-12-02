// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"regexp"
	"strconv"
)

var httpStatusInError = regexp.MustCompile(`\bHTTP (\d{3})\b`)

// hostedFailureMessage tells a member why a hosted model failed, in words
// they can act on, without the provider's response (which the Hub logs).
func hostedFailureMessage(err error) string {
	status := providerStatus(err)
	switch {
	case status == 401 || status == 403:
		return "The provider rejected the Hub's key for this model. Ask the Hub owner to replace the key on the Models page."
	case status == 404:
		return "The provider does not offer this model ID. Ask the Hub owner to check the model on the Models page."
	case status == 400:
		return "The provider refused the request (HTTP 400), often a wrong model ID or a key for a different plan. The Hub log has the provider's reason."
	case status == 402 || status == 429:
		return "The provider's rate limit or quota for this model was reached. Try again later, or ask the Hub owner to check the plan."
	case status >= 500:
		return "The provider is having problems (HTTP " + strconv.Itoa(status) + "). Try again in a moment."
	case status == 0:
		return "The Hub could not complete the request to the provider. The Hub log has the reason."
	}
	return "The provider rejected the request (HTTP " + strconv.Itoa(status) + "). The Hub log has the provider's reason."
}
