package vkord

import (
	"context"
	"net/http"
)

type Person struct {
	Name             string           `json:"name"`
	Address          string           `json:"address,omitempty"`
	Roles            []string         `json:"roles"`
	JuridicalDetails JuridicalDetails `json:"juridical_details"`
}

type JuridicalDetails struct {
	Type string `json:"type"`
	INN  string `json:"inn,omitempty"`
	KPP  string `json:"kpp,omitempty"`
}

type Contract struct {
	ClientExternalID     string   `json:"client_external_id"`
	ContractorExternalID string   `json:"contractor_external_id"`
	Date                 string   `json:"date"`
	Type                 string   `json:"type"`
	Serial               string   `json:"serial,omitempty"`
	ActionType           string   `json:"action_type,omitempty"`
	SubjectType          string   `json:"subject_type,omitempty"`
	Flags                []string `json:"flags,omitempty"`
}

type Platform struct {
	PersonExternalID string `json:"person_external_id"`
	IsOwner          bool   `json:"is_owner"`
	Name             string `json:"name"`
	Type             string `json:"type"`
	URL              string `json:"url,omitempty"`
}

func (c *Client) UpsertPerson(ctx context.Context, id string, person Person) error {
	return c.object(ctx, http.MethodPut, "person", "/v1/person/", id, "", person, nil)
}

func (c *Client) UpsertContract(ctx context.Context, id string, contract Contract) error {
	return c.object(ctx, http.MethodPut, "contract", "/v1/contract/", id, "", contract, nil)
}

func (c *Client) UpsertPlatform(ctx context.Context, id string, platform Platform) error {
	return c.object(ctx, http.MethodPut, "pad", "/v1/pad/", id, "", platform, nil)
}
