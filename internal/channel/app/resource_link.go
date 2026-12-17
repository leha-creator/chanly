package app

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/channel/domain"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/audit"
)

func (s *Service) SetBloggerResourceLink(ctx context.Context, org, id uuid.UUID, link string) error {
	return s.setResourceLink(ctx, &org, id, link)
}

func (s *Service) SetAdminResourceLink(ctx context.Context, id uuid.UUID, link string) error {
	return s.setResourceLink(audit.WithActor(ctx, adminActor(ctx)), nil, id, link)
}

func (s *Service) setResourceLink(ctx context.Context, org *uuid.UUID, id uuid.UUID, link string) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		var c *domain.Channel
		var err error
		actor := audit.ActorAdmin
		if org != nil {
			actor = audit.ActorBlogger
			c, err = s.Channels.GetForOrganizationForUpdate(ctx, *org, id)
		} else {
			c, err = s.Admin.GetForAdminForUpdate(ctx, id)
		}
		if errors.Is(err, domain.ErrNotFound) {
			return apperr.NotFound("channel not found")
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(c.Link) != "" {
			return apperr.Conflict("MAX already provides a channel link")
		}
		if org != nil {
			if err := c.CheckCatalogEditable(); err != nil {
				return notEditable(c)
			}
			if c.ManualLink != "" && c.Status != domain.StatusDraft && c.Status != domain.StatusRejected && c.Status != domain.StatusPendingRights {
				return notEditable(c)
			}
		}
		previous := c.ManualLink
		if err := c.SetManualLink(link); err != nil {
			return ruleError(err)
		}
		if previous == c.ManualLink {
			return nil
		}
		c.UpdatedAt = s.Clock.Now()
		if err := s.Channels.Save(ctx, c); err != nil {
			return err
		}
		// Failed registrations are retried explicitly by the moderator.
		if c.OrdPlatformReadyAt != nil && c.Approved() && c.OrganizationID != nil {
			if err := s.channelApproved(ctx, "Channel.ResourceLink", c); err != nil {
				return err
			}
		}
		return s.Audit.Record(ctx, audit.Entry{
			Action: "channel.resource_link_updated", ObjectType: "channel", ObjectID: id.String(),
			ActorType: actor, OrganizationID: c.OrganizationID,
			Data: map[string]any{"replaced": previous != ""},
		})
	})
}
