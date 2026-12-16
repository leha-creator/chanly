package vkord

import (
	"context"
	"errors"
	"net/http"
)

type TaxAmount struct {
	ExcludingVAT string `json:"excluding_vat"`
	IncludingVAT string `json:"including_vat"`
	VAT          string `json:"vat"`
	VATRate      string `json:"vat_rate,omitempty"`
}

type Shows struct {
	PlatformExternalID string     `json:"pad_external_id"`
	Count              int64      `json:"shows_count"`
	InvoiceCount       *int64     `json:"invoice_shows_count,omitempty"`
	StartActual        string     `json:"date_start_actual"`
	EndActual          string     `json:"date_end_actual"`
	StartPlanned       string     `json:"date_start_planned,omitempty"`
	EndPlanned         string     `json:"date_end_planned,omitempty"`
	Amount             *TaxAmount `json:"amount,omitempty"`
	AmountPerEvent     string     `json:"amount_per_event,omitempty"`
	PayType            string     `json:"pay_type,omitempty"`
}

type Statistic struct {
	CreativeExternalID string `json:"creative_external_id"`
	Shows
}

type InvoiceCreative struct {
	CreativeExternalID string  `json:"creative_external_id"`
	Platforms          []Shows `json:"platforms"`
}

type Allocation struct {
	ContractExternalID string            `json:"contract_external_id"`
	Amount             TaxAmount         `json:"amount"`
	Creatives          []InvoiceCreative `json:"creatives,omitempty"`
}

type InvoiceAmount struct {
	Services   TaxAmount         `json:"services"`
	Commission *CommissionAmount `json:"commission,omitempty"`
}

type CommissionAmount struct {
	TaxAmount
	NotIncluded *bool `json:"not_included,omitempty"`
}

type Invoice struct {
	Type                     string        `json:"type"`
	ContractExternalID       string        `json:"contract_external_id"`
	OrderContractExternalIDs []string      `json:"order_contract_external_ids,omitempty"`
	Serial                   string        `json:"serial,omitempty"`
	Date                     string        `json:"date"`
	Start                    string        `json:"date_start"`
	End                      string        `json:"date_end"`
	ClientRole               string        `json:"client_role"`
	ContractorRole           string        `json:"contractor_role"`
	Amount                   InvoiceAmount `json:"amount"`
	Items                    []Allocation  `json:"items,omitempty"`
}

func (c *Client) UpsertStandaloneStatistic(ctx context.Context, id string, statistic Statistic) (string, error) {
	body := struct {
		Items []Statistic `json:"items"`
	}{Items: []Statistic{statistic}}
	var result struct {
		ExternalIDs []string `json:"external_ids"`
	}
	if err := c.call(ctx, http.MethodPost, "statistics", "statistics", "/v3/statistics", id, body, &result); err != nil {
		return "", err
	}
	if len(result.ExternalIDs) != 1 || result.ExternalIDs[0] == "" {
		return "", errors.New("VK ORD statistics response has no single external ID")
	}
	return result.ExternalIDs[0], nil
}

func (c *Client) SaveInvoiceDraft(ctx context.Context, id string, invoice Invoice) error {
	return c.object(ctx, http.MethodPut, "invoice", "/v5/invoice/", id, "?draft=true", invoice, nil)
}

func (c *Client) SubmitInvoice(ctx context.Context, id string) error {
	return c.object(ctx, http.MethodPost, "invoice", "/v5/invoice/", id, "/ready", nil, nil)
}
