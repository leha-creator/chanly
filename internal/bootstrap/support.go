package bootstrap

import (
	"context"
	"encoding/json"
	accountpg "github.com/leha-creator/chanly/internal/account/postgres"
	"github.com/leha-creator/chanly/internal/bootstrap/bridge"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/inbound"
	"github.com/leha-creator/chanly/internal/platform/outbound"
	supportapp "github.com/leha-creator/chanly/internal/support/app"
	"github.com/leha-creator/chanly/internal/support/domain"
	supporthttp "github.com/leha-creator/chanly/internal/support/httpapi"
	supportmedia "github.com/leha-creator/chanly/internal/support/media"
	supportpg "github.com/leha-creator/chanly/internal/support/postgres"
	"net/http"
	"strconv"
)

func (m *modules) wireSupport(accounts *accountpg.MAXBot) {
	cfg := m.cfg.SupportMAX
	limits := domain.DefaultLimits()
	if cfg.ImageBytes > 0 {
		limits.Image = cfg.ImageBytes
	}
	if cfg.VideoBytes > 0 {
		limits.Video = cfg.VideoBytes
	}
	if cfg.AudioBytes > 0 {
		limits.Audio = cfg.AudioBytes
	}
	if cfg.FileBytes > 0 {
		limits.File = cfg.FileBytes
	}
	if cfg.VoiceSeconds > 0 {
		limits.VoiceSeconds = cfg.VoiceSeconds
	}
	log := m.in.log.With("module", "support")
	store := supportpg.New(m.in.pool, log)
	m.support = &supportapp.Service{Repo: store, Tx: m.txRunner, Jobs: m.queue, Clock: m.in.clock, Log: log, Storage: m.in.storage, Provider: bridge.SupportMAX{Client: m.in.supportMAX}, Audit: audit.New(m.in.pool, m.in.clock, log), Enabled: cfg.Enabled, Limits: limits}
	m.support.Notifier = bridge.SupportNotifier{Svc: m.notification}
	binary := cfg.FFmpeg
	if binary == "" {
		binary = "ffmpeg"
	}
	m.support.Media = supportmedia.Processor{Binary: binary}
	m.support.Fetch = outbound.PublicMediaClient(nil)
	m.support.MediaHosts = cfg.MediaHosts
	m.support.Retention = cfg.Retention
	m.supportHTTP = supporthttp.New(m.support, log)
	if cfg.Enabled && cfg.BotUserID > 0 {
		links := bridge.AdminSupportLinks{BotID: strconv.FormatInt(cfg.BotUserID, 10), Accounts: accounts, Support: store}
		m.supportHTTP.LinkedUser = links.LinkedUser
		m.accountHTTP.LinkedSupportConversation = links.LinkedConversation
	}
}

type supportHandlers = supporthttp.Handlers

func (m *modules) supportWebhook() http.Handler {
	if !m.cfg.SupportMAX.Enabled {
		return http.NotFoundHandler()
	}
	cfg := m.cfg.SupportMAX
	rec := inbound.NewRecorder(m.in.pool, m.txRunner, m.queue, m.in.clock, m.in.log)
	return supporthttp.NewWebhook(cfg.WebhookPathSecret, cfg.WebhookSecret, strconv.FormatInt(cfg.BotUserID, 10), rec, m.in.log)
}
func (m *modules) registerSupportInbound() {
	if !m.cfg.SupportMAX.Enabled {
		return
	}
	for _, kind := range []string{"message_created", "message_edited", "message_removed"} {
		m.platform.dispatcher.Handle(supporthttp.Source, kind, func(ctx context.Context, e inbound.Event) error {
			var in domain.Incoming
			if json.Unmarshal(e.Payload, &in) != nil {
				return inbound.ErrIgnore
			}
			return m.support.Ingest(ctx, in)
		})
	}
}
