package store

import (
	"slices"
	"strings"
	"unicode/utf8"

	"maxim/mockapi/internal/api"
)

const minChannelPrice = 10_000
const maxChannelPrice = 1_000_000_000

func hasChannelRights(c *Channel) bool {
	return c.BotIsAdmin && slices.Contains(c.BotPermissions, "write") && slices.Contains(c.BotPermissions, "delete")
}

func (tx *Tx) checkChannelPrices(c *Channel, minimum int64) error {
	offered := false
	for format, p := range c.Prices {
		if !p.IsEnabled || tx.Format(format) == nil {
			continue
		}
		if p.Amount < minimum || p.Amount > maxChannelPrice {
			return Invalid("prices", "out_of_range", "placement price is out of range")
		}
		offered = true
	}
	if !offered {
		return Invalid("prices", "required", "enable a price for an available format")
	}
	return nil
}

func (tx *Tx) checkSubmission(c *Channel) error {
	if !hasChannelRights(c) {
		return Invalid("bot_permissions", "missing_rights", "bot permissions are required")
	}
	if c.CategoryID == nil {
		return Invalid("category_id", "required", "choose a category")
	}
	if cat := tx.Category(*c.CategoryID); cat == nil || cat.Archived {
		return Invalid("category_id", "unknown category", "choose an active category")
	}
	if err := checkChannelRkn(c); err != nil {
		return err
	}
	if c.Subscribers > 10_000 && c.RknStatus == "rejected" {
		return Invalid("rkn_number", "rejected", "correct the rejected registration number")
	}
	return tx.checkChannelPrices(c, minChannelPrice)
}

func checkChannelRkn(c *Channel) error {
	if c.Subscribers > 10_000 && strings.TrimSpace(c.RknNumber) == "" {
		return Invalid("rkn_number", "required", "Укажите номер в реестре РКН.")
	}
	return nil
}

func (tx *Tx) channelPrices(inputs []api.ChannelPriceInput, minimum int64) (map[string]*Price, error) {
	prices := make(map[string]*Price, len(inputs))
	for _, p := range inputs {
		if tx.Format(p.FormatId) == nil {
			return nil, Invalid("prices", "unknown_format", "unknown placement format")
		}
		if _, dup := prices[p.FormatId]; dup {
			return nil, Invalid("prices", "duplicate_format", "duplicate placement format")
		}
		if p.Amount < minimum || p.Amount > maxChannelPrice {
			return nil, Invalid("prices", "out_of_range", "placement price is out of range")
		}
		prices[p.FormatId] = &Price{Amount: p.Amount, IsEnabled: p.IsEnabled}
	}
	return prices, nil
}

// UpdateChannel validates profile and all prices together before publishing the new state.
func (tx *Tx) UpdateChannel(c *Channel, b api.BloggerChannelUpdate) error {
	submit := b.SubmitForModeration != nil && *b.SubmitForModeration
	switch c.Status {
	case "unclaimed", "disconnected", "blocked":
		return Conflict("conflict", "channel is not editable", map[string]any{"status": c.Status})
	case "pending_rights":
		if submit {
			return Invalid("bot_permissions", "missing_rights", "bot permissions are required")
		}
	case "draft", "rejected":
	default:
		if submit {
			return Conflict("conflict", "channel cannot be submitted in this state", map[string]any{"status": c.Status})
		}
	}

	next := *c
	if b.Description != nil {
		next.Description = *b.Description
	}
	if utf8.RuneCountInString(next.Description) > 2000 {
		return Invalid("description", "length", "description exceeds 2000 characters")
	}
	if b.CategoryId != nil {
		if cat := tx.Category(*b.CategoryId); cat == nil || cat.Archived {
			return Invalid("category_id", "unknown category", "choose an active category")
		}
		next.CategoryID = b.CategoryId
	}
	if b.RknNumber != nil {
		next.RknNumber = *b.RknNumber
	}
	if strings.TrimSpace(next.RknNumber) != strings.TrimSpace(c.RknNumber) {
		next.RknStatus, next.RknCheckedAt = "not_required", nil
		if next.Subscribers >= 10_000 {
			next.RknStatus = "pending"
		}
	}
	if utf8.RuneCountInString(next.RknNumber) > 50 {
		return Invalid("rkn_number", "length", "registration number exceeds 50 characters")
	}
	if b.Prices != nil {
		minimum := int64(1)
		if submit || c.Status == "moderation" {
			minimum = minChannelPrice
		}
		prices, err := tx.channelPrices(*b.Prices, minimum)
		if err != nil {
			return err
		}
		next.Prices = prices
		if c.Status == "active" && tx.checkChannelPrices(&next, 1) != nil {
			return Invalid("prices", "active_requires_price", "active channel requires a price")
		}
	}

	switch {
	case submit || c.Status == "moderation":
		if err := tx.checkSubmission(&next); err != nil {
			return err
		}
		if submit {
			next.Status, next.StatusReason = "moderation", ""
		}
	case c.Status == "active" || c.Status == "suspended":
		if err := checkChannelRkn(&next); err != nil {
			return err
		}
	}
	tx.RecheckChannel(&next)
	next.UpdatedAt = tx.Now
	*c = next
	return nil
}
