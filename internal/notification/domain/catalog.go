package domain

import (
	"fmt"
	"slices"
)

// Template — шаблон уведомления: код, кому предназначен и чей модуль его вызывает (R-5).
type Template struct {
	Code  string
	Roles []Role
	// AwaitsModule — модуль-вызывающий ещё не в master (R-11): код и текст есть, вызовов нет.
	AwaitsModule string
}

// Allows — шаблон предназначен этой стороне.
func (t Template) Allows(r Role) bool { return slices.Contains(t.Roles, r) }

var (
	advertiser      = []Role{RoleAdvertiser}
	blogger         = []Role{RoleBlogger}
	both            = []Role{RoleAdvertiser, RoleBlogger}
	bothAdmin       = []Role{RoleAdvertiser, RoleBlogger, RoleAdmin}
	admin           = []Role{RoleAdmin}
	advertiserAdmin = []Role{RoleAdvertiser, RoleAdmin}
)

// catalog — все шаблоны уведомлений (07 §6). Тексты — templates/notification/{код}.tmpl.
var catalog = []Template{
	{Code: "support.message_received", Roles: admin},
	{Code: "channel.submitted", Roles: admin},
	{Code: "order.post_submitted", Roles: admin},
	{Code: "balance.deposited", Roles: advertiser},
	{Code: "closing_acts.ready", Roles: advertiser},
	{Code: "order.post_approved", Roles: advertiser},
	{Code: "order.post_rejected", Roles: advertiser},
	{Code: "order.erir_rejected", Roles: advertiser},
	{Code: "placement.request", Roles: blogger},
	{Code: "placement.accept_reminder", Roles: blogger},
	{Code: "placement.accepted", Roles: advertiser},
	{Code: "placement.scheduled", Roles: advertiserAdmin},
	{Code: "placement.rescheduled", Roles: advertiserAdmin},
	{Code: "placement.declined", Roles: advertiser},
	{Code: "placement.expired", Roles: both},
	{Code: "placement.cancelled", Roles: bothAdmin},
	{Code: "placement.returned", Roles: blogger},
	{Code: "placement.published", Roles: bothAdmin},
	{Code: "placement.failed", Roles: bothAdmin},
	{Code: "placement.removed", Roles: both},
	{Code: "placement.removal_overdue", Roles: blogger},
	{Code: "placement.disputed", Roles: bothAdmin},
	{Code: "placement.dispute_resolved", Roles: bothAdmin},
	{Code: "placement.dispute_message", Roles: bothAdmin},
	{Code: "payout.act_required", Roles: blogger},
	{Code: "payout.sent", Roles: blogger},
	{Code: "payout.succeeded", Roles: blogger},
	{Code: "payout.failed", Roles: blogger},
	{Code: "rocketwork.active", Roles: blogger},
	{Code: "rocketwork.blocked", Roles: blogger},
	{Code: "channel.approved", Roles: blogger},
	{Code: "channel.rejected", Roles: blogger},
	{Code: "channel.suspended", Roles: blogger},
	{Code: "channel.disconnected", Roles: blogger},
	{Code: "channel.restored", Roles: blogger},
	{Code: "channel.blocked", Roles: blogger},
}

// Lookup — шаблон по коду.
func Lookup(code string) (Template, error) {
	for _, t := range catalog {
		if t.Code == code {
			return t, nil
		}
	}
	return Template{}, fmt.Errorf("%w: %q", ErrUnknownTemplate, code)
}

// Catalog — копия каталога (тексты, тесты, mockapi).
func Catalog() []Template { return slices.Clone(catalog) }
