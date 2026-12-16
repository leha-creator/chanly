package rocketwork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/leha-creator/chanly/internal/platform/outbound"
	"github.com/leha-creator/chanly/internal/platform/ratelimit"
)

// ErrUncertain means a write may have reached the provider. Only authoritative
// reconciliation can resolve it; a retry must not repeat the write.
var ErrUncertain = errors.New("rocketwork: write outcome uncertain")

// Keep only redacted provider diagnostics, separate from Error() and job logs.
type uncertainResponse struct{ diagnostic string }

func (e uncertainResponse) Error() string              { return ErrUncertain.Error() }
func (e uncertainResponse) Unwrap() error              { return ErrUncertain }
func (e uncertainResponse) ProviderDiagnostic() string { return e.diagnostic }

func (c *Client) write(ctx context.Context, op, method, path string, body, result any) error {
	return c.writeWithTask(ctx, op, method, path, body, result, nil, nil)
}

func (c *Client) writeWithTask(ctx context.Context, op, method, path string, body, result any, before *TaskSnapshot, claim func(TaskSnapshot) error) error {
	data, err := json.Marshal(body)
	if err != nil {
		return ErrFormat
	}
	if c.opts.Authorizer == nil {
		c.log.WarnContext(ctx, "rocketwork policy_denied", "operation", op, "reason", "readonly")
		return ErrPolicyDenied
	}
	if err := c.limiter.Wait(ctx, ratelimit.Bucket{Key: "rocketwork:global", Rate: c.opts.Rate, Burst: c.opts.Rate}, ratelimit.PriorityPublish); err != nil {
		return fmt.Errorf("%w: write not sent", ErrUnavailable)
	}
	if claim != nil {
		if before == nil {
			return ErrFormat
		}
		if err = claim(*before); err != nil {
			return err
		}
	}
	// Intent is committed immediately before the first possible network effect.
	if err := c.opts.Authorizer.AuthorizeWrite(ctx, WriteRequest{Operation: op, Method: method, Path: path, Body: data, Before: before}); err != nil {
		c.log.WarnContext(ctx, "rocketwork policy_denied", "operation", op, "reason", "authorization")
		return ErrPolicyDenied
	}
	c.log.DebugContext(ctx, "rocketwork write started", "operation", op)
	response, err := c.out.Do(ctx, outbound.Call{Operation: "RocketWork." + op, Method: method, URL: c.opts.BaseURL + path, Body: body, NoRetry: true, Sensitive: true, Redact: RedactFields, Header: http.Header{"Authorization": {"Bearer " + c.opts.Token}, "Accept": {"application/json"}, "Content-Type": {"application/json"}, "User-Agent": {"maxim-rocketwork/1"}}})
	if err != nil {
		detail := strings.ReplaceAll(c.providerDiagnostic(response.Body), "\x00", "")
		c.log.WarnContext(ctx, "rocketwork write not confirmed", "operation", op, "status", response.Status,
			"provider_diagnostic", detail)
		switch detail {
		case "empty", "oversized", "unrecognized_format", "unclassified":
			detail = ""
		}
		if response.Status > 0 {
			detail = strings.TrimSpace(fmt.Sprintf("HTTP %d %s", response.Status, detail))
		}
		if chars := []rune(detail); len(chars) > 2000 {
			detail = string(chars[:1999]) + "…"
		}
		switch response.Status {
		case 400, 401, 403, 404, 422:
			return &RejectedError{Diagnostic: detail, Code: FailureProviderError, Message: fmt.Sprintf("HTTP %d", response.Status)}
		}
		if detail != "" {
			return uncertainResponse{detail}
		}
		return ErrUncertain
	}
	if err := json.Unmarshal(response.Body, result); err != nil {
		return ErrUncertain
	}
	c.log.InfoContext(ctx, "rocketwork write response received", "operation", op, "status", response.Status)
	return nil
}
