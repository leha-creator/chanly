package domain

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestExplicitSubmissionValidatesResult(t *testing.T) {
	for _, tc := range []struct {
		name, field, reason string
		invalid             func(*Channel)
	}{
		{"no link", "link", "required", func(c *Channel) { c.Link = "" }},
		{"no category", "category_id", "required", func(c *Channel) { c.CategoryID = nil }},
		{"rights lost", "bot_permissions", "missing_rights", func(c *Channel) { c.BotIsAdmin = false }},
		{"archived format", "prices", "required", func(c *Channel) { c.Prices[0].FormatActive = false }},
		{"disabled price", "prices", "required", func(c *Channel) { c.Prices[0].IsEnabled = false }},
		{"old price below floor", "prices", "out_of_range", func(c *Channel) { c.Prices[0].Amount = 9999 }},
		{"old price above maximum", "prices", "out_of_range", func(c *Channel) { c.Prices[0].Amount = MaxPriceAmount + 1 }},
		{"long description", "description", "length", func(c *Channel) { c.Description = strings.Repeat("я", 2001) }},
		{"long number", "rkn_number", "length", func(c *Channel) { c.RknNumber = strings.Repeat("я", 51) }},
	} {
		for _, status := range []Status{StatusDraft, StatusRejected} {
			t.Run(string(status)+"/"+tc.name, func(t *testing.T) {
				c := priced(status)
				tc.invalid(c)
				before := *c
				_, err := c.UpdateProfile(ProfileUpdate{SubmitForModeration: true}, rkn, t0.Add(time.Hour))
				var rule *RuleError
				if !errors.As(err, &rule) || rule.Field != tc.field || rule.Reason != tc.reason || !reflect.DeepEqual(*c, before) {
					t.Fatalf("submission changed invalid state or returned wrong error: %+v, %v", c, err)
				}
			})
		}
	}
}

func TestModerateWithoutRknNumber(t *testing.T) {
	c := priced(StatusDraft)
	c.SubscribersCount = rkn + 1
	if _, err := c.UpdateProfile(ProfileUpdate{SubmitForModeration: true}, rkn, t0); err != nil {
		t.Fatal(err)
	}
	for _, result := range []RknCheckResult{RknCheckRejected, RknCheckConfirmed} {
		if _, err := c.Approve(admin, rkn, t0); err == nil {
			t.Fatal("approved without registry confirmation")
		}
		if _, err := c.RknChecked(result, admin, rkn, t0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Approve(admin, rkn, t0); err != nil {
		t.Fatal(err)
	}
}

func TestSubmissionValidatesAllInheritedOfferedPrices(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		enabled, active, valid bool
	}{
		{"second offered price below floor", true, true, false},
		{"disabled old price", false, true, true},
		{"retired format", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := priced(StatusDraft)
			c.Prices = append(c.Prices, Price{FormatID: "f_2_48", IsEnabled: tc.enabled, FormatActive: tc.active, Amount: MinPriceAmount - 1})
			_, err := c.UpdateProfile(ProfileUpdate{SubmitForModeration: true}, rkn, t0)
			if tc.valid {
				if err != nil || c.Status != StatusModeration {
					t.Fatalf("submission: %s, %v", c.Status, err)
				}
			} else if !errors.Is(err, ErrPriceOutOfRange) || c.Status != StatusDraft {
				t.Fatalf("invalid mixed prices: %s, %v", c.Status, err)
			}
		})
	}
}

func TestUnblockRequiresExplicitSubmission(t *testing.T) {
	for _, origin := range []Status{StatusUnclaimed, StatusDraft, StatusModeration, StatusActive, StatusRejected} {
		c := priced(origin)
		if _, err := c.Block(t0); err != nil {
			t.Fatal(err)
		}
		got, err := c.Unblock(rkn, t0)
		want := StatusDraft
		if origin == StatusUnclaimed {
			want = StatusUnclaimed
		}
		if err != nil || got.To != want {
			t.Fatalf("unblock from %s: %+v, %v", origin, got, err)
		}
	}
}

func TestAtomicProfileAndPrices(t *testing.T) {
	for _, status := range []Status{StatusActive, StatusSuspended, StatusModeration, StatusDraft, StatusPendingRights, StatusRejected, StatusBlocked, StatusDisconnected, StatusUnclaimed} {
		t.Run(string(status), func(t *testing.T) {
			c := priced(status)
			before := *c
			description := "new description"
			prices := []Price{{FormatID: "f_2_48", Amount: 400000, IsEnabled: true}}
			change, err := c.UpdateProfileWithPrices(ProfileUpdate{Description: &description, Prices: &prices}, formats, rkn, t0.Add(time.Minute), 0)
			if status == StatusBlocked || status == StatusDisconnected || status == StatusUnclaimed {
				if !errors.Is(err, ErrNotEditable) || !reflect.DeepEqual(*c, before) {
					t.Fatalf("non-editable mutated: %v", err)
				}
				return
			}
			if err != nil || c.Description != description || len(c.Prices) != 1 || c.Prices[0].FormatID != "f_2_48" || change.From != status || change.To != c.Status {
				t.Fatalf("save: %+v %v", change, err)
			}
		})
	}
}

func TestAtomicPricesCannotBypassOriginalOrFinalActive(t *testing.T) {
	for _, status := range []Status{StatusActive, StatusSuspended} {
		c := priced(status)
		before := *c
		empty := []Price{}
		number := "new-rkn"
		p := ProfileUpdate{Prices: &empty}
		if status == StatusActive {
			c.SubscribersCount, c.RknStatus = rkn+1, RknConfirmed
			before = *c
			p.RknNumber = &number // would suspend before a sequential price call
		}
		_, err := c.UpdateProfileWithPrices(p, formats, rkn, t0.Add(time.Hour), 0)
		if !errors.Is(err, ErrActiveRequiresPrice) || !reflect.DeepEqual(*c, before) {
			t.Fatalf("%s bypass or mutation: %v", status, err)
		}
	}
}

func TestAtomicInvalidPricesAndOmission(t *testing.T) {
	c := priced(StatusModeration)
	before := *c
	description := "new"
	bad := []Price{{FormatID: "f_1_24", Amount: 1, IsEnabled: true}}
	if _, err := c.UpdateProfileWithPrices(ProfileUpdate{Description: &description, Prices: &bad}, formats, rkn, t0, 0); !errors.Is(err, ErrPriceOutOfRange) || !reflect.DeepEqual(*c, before) {
		t.Fatalf("invalid prices mutated profile: %v", err)
	}
	if _, err := c.UpdateProfile(ProfileUpdate{Description: &description}, rkn, t0); err != nil || !reflect.DeepEqual(c.Prices, before.Prices) {
		t.Fatalf("omitted prices: %v", err)
	}
	empty := []Price{}
	if _, err := c.UpdateProfileWithPrices(ProfileUpdate{Prices: &empty}, formats, rkn, t0, 0); err == nil || !reflect.DeepEqual(c.Prices, before.Prices) {
		t.Fatalf("removed last price during moderation: %v", err)
	}
}
