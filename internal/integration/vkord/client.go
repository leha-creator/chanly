// Package vkord implements the HTTP contract of VK ORD.
package vkord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/leha-creator/chanly/internal/platform/outbound"
)

const (
	ProductionURL = "https://api.ord.vk.com"
	SandboxURL    = "https://api-sandbox.ord.vk.com"
)

type Environment string

const (
	Production Environment = "production"
	Sandbox    Environment = "sandbox"
)

type sender interface {
	Do(context.Context, outbound.Call) (outbound.Response, error)
}

type Client struct {
	out     sender
	baseURL string
	token   string
}

func New(out *outbound.Client, environment Environment, token string) (*Client, error) {
	if out == nil || out.System() != outbound.SystemVKORD {
		return nil, errors.New("VK ORD requires a dedicated outbound client")
	}
	return newClient(out, environment, token)
}

func newClient(out sender, environment Environment, token string) (*Client, error) {
	var baseURL string
	switch environment {
	case Sandbox:
		baseURL = SandboxURL
	case Production:
		baseURL = ProductionURL
	default:
		return nil, fmt.Errorf("unknown VK ORD environment %q", environment)
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("invalid VK ORD token")
	}
	return &Client{out: out, baseURL: baseURL, token: token}, nil
}

type Creative struct {
	Name                string   `json:"name,omitempty"`
	Description         string   `json:"description,omitempty"`
	Form                string   `json:"form"`
	KKTUs               []string `json:"kktus"`
	ContractExternalIDs []string `json:"contract_external_ids,omitempty"`
	PersonExternalID    string   `json:"person_external_id,omitempty"`
	Texts               []string `json:"texts,omitempty"`
	TargetURLs          []string `json:"target_urls,omitempty"`
	MediaExternalIDs    []string `json:"media_external_ids,omitempty"`
}

type CreativeReceipt struct {
	ERID string `json:"erid"`
}

type Status struct {
	Value    string            `json:"erir_status"`
	Messages []json.RawMessage `json:"messages"`
}

func (c *Client) UpsertCreative(ctx context.Context, id string, creative Creative) (CreativeReceipt, error) {
	return c.getCreativeReceipt(ctx, http.MethodPut, id, creative)
}

func (c *Client) GetCreative(ctx context.Context, id string) (CreativeReceipt, error) {
	return c.getCreativeReceipt(ctx, http.MethodGet, id, nil)
}

func (c *Client) getCreativeReceipt(ctx context.Context, method, id string, body any) (CreativeReceipt, error) {
	var receipt CreativeReceipt
	err := c.object(ctx, method, "creative", "/v3/creative/", id, "", body, &receipt)
	if err == nil && receipt.ERID == "" {
		err = errors.New("VK ORD creative response has no erid")
	}
	return receipt, err
}

func (c *Client) GetStatus(ctx context.Context, objectType, id string) (Status, error) {
	var status Status
	switch objectType {
	case "person", "contract", "cid", "creative", "pad", "invoice", "statistics":
	default:
		return status, errors.New("unsupported VK ORD status object")
	}
	err := c.object(ctx, http.MethodGet, objectType, "/v1/"+objectType+"/", id, "/erir_status", nil, &status)
	if err == nil && status.Value == "" {
		err = errors.New("VK ORD response has no ERIR status")
	}
	return status, err
}

func (c *Client) object(ctx context.Context, method, objectType, prefix, id, suffix string, body, result any) error {
	if !validID(id) {
		return errors.New("invalid VK ORD external identifier")
	}
	route, _, _ := strings.Cut(suffix, "?")
	return c.call(ctx, method, objectType, objectType+route, prefix+url.PathEscape(id)+suffix, id, body, result)
}

func (c *Client) call(ctx context.Context, method, objectType, operation, path, id string, body, result any) error {
	resp, err := c.out.Do(ctx, outbound.Call{
		Operation:  "VKORD." + operation,
		Method:     method,
		URL:        c.baseURL + path,
		Header:     http.Header{"Authorization": {"Bearer " + c.token}},
		Body:       body,
		Sensitive:  true,
		NoRetry:    method != http.MethodGet,
		ObjectType: objectType,
		ObjectID:   id,
	})
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(resp.Body, result); err != nil {
		return errors.New("invalid VK ORD response")
	}
	return nil
}

func validID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\")
}
