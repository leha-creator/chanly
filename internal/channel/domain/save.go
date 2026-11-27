package domain

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leha-creator/chanly/internal/platform/money"
)

var ErrRknNumberRequired = &RuleError{Field: "rkn_number", Reason: "required"}

// CheckSubmissionState validates the command against the locked channel.
func (c *Channel) CheckSubmissionState() error {
	switch c.Status {
	case StatusDraft, StatusRejected, StatusPendingRights:
		if c.problem() != "" {
			return &RuleError{Field: "bot_permissions", Reason: ReasonMissingRights}
		}
		if c.Status != StatusPendingRights {
			return nil
		}
	}
	return ErrNotEditable
}

func (c *Channel) CheckSubmissionProfile(threshold int, minimum money.Kopecks) error {
	if c.problem() != "" {
		return &RuleError{Field: "bot_permissions", Reason: ReasonMissingRights}
	}
	if c.CategoryID == nil {
		return &RuleError{Field: "category_id", Reason: "required"}
	}
	if n := utf8.RuneCountInString(c.Description); n > 2000 {
		return &RuleError{Field: "description", Reason: "length"}
	}
	if n := utf8.RuneCountInString(c.RknNumber); n > 50 {
		return &RuleError{Field: "rkn_number", Reason: "length"}
	}
	if err := c.checkSubmissionRkn(threshold); err != nil {
		return err
	}
	if !c.HasOfferedPrice() {
		return ErrSubmissionPriceRequired
	}
	if !c.OfferedPricesWithinRange(minimum) {
		return ErrPriceOutOfRange
	}
	return nil
}

func (c *Channel) OfferedPricesWithinRange(minimum money.Kopecks) bool {
	if minimum <= 0 {
		minimum = MinPriceAmount
	}
	return !slices.ContainsFunc(c.Prices, func(p Price) bool {
		return p.Offered() && (p.Amount < minimum || p.Amount > MaxPriceAmount)
	})
}

// CheckRknNumber validates the saved number independently of registry verification.
func (c *Channel) CheckRknNumber(threshold int) error {
	if c.SubscribersCount > threshold && strings.TrimSpace(c.RknNumber) == "" {
		return ErrRknNumberRequired
	}
	return nil
}

func (c *Channel) checkSubmissionRkn(threshold int) error {
	if err := c.CheckRknNumber(threshold); err != nil {
		return err
	}
	if c.SubscribersCount > threshold && c.RknStatus == RknRejected {
		return &RuleError{Field: "rkn_number", Reason: "rejected"}
	}
	return nil
}

// UpdateProfileWithPrices validates a complete proposed state before changing the
// channel. Price eligibility is checked against both the original and final
// status, so changing RKN cannot bypass the active-channel price requirement.
func (c *Channel) UpdateProfileWithPrices(p ProfileUpdate, formats []Format, threshold int, now time.Time, minimum money.Kopecks) (StatusChange, error) {
	next := *c
	if p.SubmitForModeration {
		if err := c.CheckSubmissionState(); err != nil {
			return StatusChange{}, err
		}
	}
	if p.Prices != nil {
		if err := next.SetPricesWithMinimum(*p.Prices, formats, now, minimum); err != nil {
			return StatusChange{}, err
		}
	}
	change, err := next.updateProfile(p, threshold, now)
	if err != nil {
		return StatusChange{}, err
	}
	if p.SubmitForModeration || c.Status == StatusModeration {
		if err := next.CheckSubmissionProfile(threshold, minimum); err != nil {
			return StatusChange{}, err
		}
	} else if c.Status == StatusActive || c.Status == StatusSuspended {
		if err := next.CheckRknNumber(threshold); err != nil {
			return StatusChange{}, err
		}
	}
	if p.Prices != nil && next.Status == StatusActive && !next.HasOfferedPrice() {
		return StatusChange{}, ErrActiveRequiresPrice
	}
	*c = next
	return change, nil
}
