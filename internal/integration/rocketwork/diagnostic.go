package rocketwork

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Preserve the provider's wording and variable names. Never serialize the
// response, nested service rows, executor objects or request headers into logs.
var diagnosticPrivate = regexp.MustCompile(
	`(?i:https?://\S+|bearer\s+\S+|[\w.+-]+@[\w.-]+|(?:token|secret|password)\s*[:=]\s*\S+)` +
		`|\+?[0-9](?:[ ()-]*[0-9]){9,}|[А-ЯЁ][а-яё]+(?:[- ][А-ЯЁ][а-яё]+){1,2}`)

func (c *Client) providerDiagnostic(body []byte) string {
	if len(body) == 0 {
		return "empty"
	}
	if len(body) > 64<<10 {
		return "oversized"
	}
	var response map[string]any
	if json.Unmarshal(body, &response) != nil {
		return "unrecognized_format"
	}
	var messages []string
	add := func(v any) {
		if s, ok := v.(string); ok && s != "" {
			messages = append(messages, s)
		}
	}
	addError := func(v any) {
		switch v := v.(type) {
		case string:
			add(v)
		case map[string]any:
			for _, k := range []string{"field", "code", "title", "error", "message", "detail"} {
				add(v[k])
			}
		}
	}
	if items, ok := response["errors"].([]any); ok {
		for _, item := range items {
			addError(item)
		}
	} else {
		addError(response["errors"])
	}
	addError(response)
	if nested, ok := response["error"].(map[string]any); ok {
		addError(nested)
	}
	if len(messages) == 0 {
		return "unclassified"
	}
	text := strings.Join(messages, " | ")
	for _, secret := range []string{c.opts.Token, string(c.opts.WebhookSecret), string(c.opts.PreviousWebhookSecret)} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return diagnosticPrivate.ReplaceAllString(text, "[redacted]")
}
