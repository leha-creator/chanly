package domain

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/platform/apperr"
)

type QuietHours struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}
type Preference struct {
	Group   string `json:"group"`
	Event   string `json:"event"`
	Channel string `json:"channel"`
	Enabled bool   `json:"enabled"`
}
type DeliveryOption struct {
	Preference
	Available bool   `json:"available"`
	Mandatory bool   `json:"mandatory"`
	Reason    string `json:"reason,omitempty"`
}
type Settings struct {
	Version                 int64        `json:"version"`
	HideNotificationPreview bool         `json:"hide_notification_preview"`
	QuietHours              QuietHours   `json:"quiet_hours"`
	Delivery                []Preference `json:"delivery"`
}
type SettingsPatch struct {
	Version                 int64
	HideNotificationPreview *bool
	QuietHours              *QuietHours
	Delivery                []Preference
}
type SettingsAccess struct {
	Roles       []Role
	MaxBot      bool
	TelegramBot bool
}
type SettingsRepository interface {
	Settings(context.Context, uuid.UUID) (Settings, error)
	LockSettings(context.Context, uuid.UUID, time.Time) (Settings, error)
	SaveSettings(context.Context, uuid.UUID, Settings, time.Time) error
}
type SettingsAudience interface {
	SettingsAccess(context.Context, uuid.UUID) (SettingsAccess, error)
}

func DefaultSettings() Settings {
	return Settings{QuietHours: QuietHours{Start: "22:00", End: "08:00", Timezone: "Europe/Moscow"}, Delivery: []Preference{}}
}

// GroupFor covers the actual notification catalogue, not hypothetical future events.
func GroupFor(role Role, event string) string {
	group := "placements"
	switch {
	case role == RoleAdmin && event == "support.message_received":
		group = "support"
	case strings.Contains(event, "disput"):
		group = "disputes"
	case strings.HasPrefix(event, "channel."):
		group = "channels"
	case strings.HasPrefix(event, "payout.") || strings.HasPrefix(event, "rocketwork."):
		group = "payouts"
	case strings.HasPrefix(event, "balance.") || strings.HasPrefix(event, "closing_acts."):
		group = "finance"
	case strings.HasPrefix(event, "order."):
		group = "moderation"
	case role == RoleBlogger && (event == "placement.request" || event == "placement.accept_reminder"):
		group = "requests"
	case role == RoleAdmin && event == "placement.failed":
		group = "publication_errors"
	}
	return string(role) + "." + group
}
func Mandatory(event, channel string) bool {
	if event == "payout.act_required" && channel == "max_bot" {
		return true
	}
	// Urgent obligations must reach the verified email. Browser and sound remain optional.
	return channel == "email" && slices.Contains([]string{"placement.disputed", "placement.dispute_message", "placement.dispute_resolved", "placement.failed", "payout.failed", "channel.blocked", "channel.disconnected"}, event)
}
func (s Settings) Enabled(group, event, channel string) bool {
	if Mandatory(event, channel) {
		return true
	}
	// Event-specific overrides take precedence over the group switch.
	enabled := channel != "browser" && channel != "sound"
	for _, p := range s.Delivery {
		if p.Group == group && p.Channel == channel && p.Event == "*" {
			enabled = p.Enabled
		}
	}
	for _, p := range s.Delivery {
		if p.Group == group && p.Channel == channel && p.Event == event {
			enabled = p.Enabled
		}
	}
	return enabled
}
func (s Settings) Catalog(a SettingsAccess) []DeliveryOption {
	out := []DeliveryOption{}
	for _, role := range a.Roles {
		groups := map[string]bool{}
		for _, t := range Catalog() {
			if !t.Allows(role) {
				continue
			}
			group := GroupFor(role, t.Code)
			for _, ch := range []string{"email", "max_bot", "telegram_bot", "browser", "sound"} {
				if t.Code == "payout.act_required" && ch != "max_bot" && ch != "browser" && ch != "sound" {
					continue
				}
				available := true
				reason := ""
				if ch == "email" && role == RoleAdmin {
					available = false
					reason = "admin_alerts_separate"
				}
				if ch == "max_bot" && !a.MaxBot {
					available = false
					reason = "max_bot_unavailable"
				}
				if ch == "telegram_bot" && !a.TelegramBot {
					available = false
					reason = "telegram_bot_unavailable"
				}
				mandatory := available && Mandatory(t.Code, ch)
				if mandatory {
					reason = "required_obligation"
				}
				out = append(out, DeliveryOption{Preference: Preference{group, t.Code, ch, available && s.Enabled(group, t.Code, ch)}, Available: available, Mandatory: mandatory, Reason: reason})
				key := group + ":" + ch
				if !groups[key] {
					groups[key] = true
					out = append(out, DeliveryOption{Preference: Preference{group, "*", ch, available && s.Enabled(group, "*", ch)}, Available: available, Reason: func() string {
						if available {
							return ""
						}
						return reason
					}()})
				}
			}
		}
	}
	return out
}
func (s Settings) Apply(p SettingsPatch, a SettingsAccess) (Settings, error) {
	if s.Version != p.Version {
		return s, apperr.Conflict("settings changed").WithDetail("reason", "version_conflict").WithDetail("current_version", s.Version)
	}
	if p.QuietHours != nil {
		q := *p.QuietHours
		if _, err := time.Parse("15:04", q.Start); err != nil {
			return s, apperr.Validation("quiet_hours.start", "invalid")
		}
		if _, err := time.Parse("15:04", q.End); err != nil {
			return s, apperr.Validation("quiet_hours.end", "invalid")
		}
		if q.Timezone != "Europe/Moscow" || q.Start == q.End {
			return s, apperr.Validation("quiet_hours", "invalid_interval")
		}
	}
	options := s.Catalog(a)
	seen := map[string]bool{}
	for _, v := range p.Delivery {
		key := v.Group + ":" + v.Event + ":" + v.Channel
		if seen[key] {
			return s, apperr.Validation("delivery", "duplicate")
		}
		seen[key] = true
		i := slices.IndexFunc(options, func(o DeliveryOption) bool { return o.Group == v.Group && o.Event == v.Event && o.Channel == v.Channel })
		if i < 0 || !options[i].Available {
			return s, apperr.Forbidden("delivery_unavailable")
		}
		if !v.Enabled && options[i].Mandatory {
			return s, apperr.Validation("delivery", "mandatory")
		}
	}
	s.Delivery = slices.Clone(s.Delivery)
	for _, v := range p.Delivery {
		i := slices.IndexFunc(s.Delivery, func(o Preference) bool { return o.Group == v.Group && o.Event == v.Event && o.Channel == v.Channel })
		if i < 0 {
			s.Delivery = append(s.Delivery, v)
		} else {
			s.Delivery[i] = v
		}
	}
	if p.HideNotificationPreview != nil {
		s.HideNotificationPreview = *p.HideNotificationPreview
	}
	if p.QuietHours != nil {
		s.QuietHours = *p.QuietHours
	}
	s.Version++
	return s, nil
}

// QuietDelay uses fixed UTC+3, including the interval across midnight; equal endpoints are invalid.
func (q QuietHours) QuietDelay(now time.Time) time.Duration {
	if !q.Enabled {
		return 0
	}
	loc := time.FixedZone("MSK", 3*60*60)
	local := now.In(loc)
	var sh, sm, eh, em int
	if _, err := fmt.Sscanf(q.Start, "%d:%d", &sh, &sm); err != nil {
		return 0
	}
	if _, err := fmt.Sscanf(q.End, "%d:%d", &eh, &em); err != nil {
		return 0
	}
	start, end, minute := sh*60+sm, eh*60+em, local.Hour()*60+local.Minute()
	active := start < end && minute >= start && minute < end || start > end && (minute >= start || minute < end)
	if !active {
		return 0
	}
	until := time.Date(local.Year(), local.Month(), local.Day(), eh, em, 0, 0, loc)
	if !until.After(local) {
		until = until.AddDate(0, 0, 1)
	}
	return until.Sub(now)
}
