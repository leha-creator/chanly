package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/ids"
	"github.com/leha-creator/chanly/internal/platform/job"
)

func phoneHash(org uuid.UUID, phone string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(org.String()+":"+phone)))
}

// Keep the same checkpoint sequence even when the lookup makes SMS unnecessary.
func (s *Service) confirmExisting(ctx context.Context, store domain.OnboardingStore, o domain.Onboarding, c domain.Contractor, pc domain.ProviderContractor) error {
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		o.Result, o.UpdatedAt = "verified_by_lookup", s.Clock.Now()
		for _, next := range []domain.OperationState{domain.OperationInFlight, domain.OperationConfirmed} {
			ok, err := store.TransitionOnboarding(ctx, o, next)
			if err != nil {
				return err
			}
			if !ok {
				return domain.ErrConcurrentUpdate
			}
			o.State = next
		}
		return nil
	})
	if err != nil {
		return err
	}
	_, err = s.applyContractor(ctx, c.ID, pc)
	return err
}

// Prefer a verified number over the original invitation. A successful poll
// also repairs accounts that were reconnected outside the cabinet.
func (s *Service) phoneAction(ctx context.Context, c domain.Contractor, phone string) (string, domain.Onboarding, error) {
	var invite domain.Onboarding
	store, ok := s.Store.(domain.ReconnectStore)
	if !ok || s.Config.ProviderScope == nil || !s.Config.ProviderEnabled || c.Status == domain.ContractorBlocked || phone == "" {
		return "", invite, nil
	}
	scope := *s.Config.ProviderScope
	org := c.OrganizationID
	b, err := store.ExecutorBinding(ctx, scope, org)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", invite, err
	}
	if b.PhoneHash == phoneHash(org, phone) {
		return "", invite, nil
	}
	invite, err = store.Onboarding(ctx, scope, org, "invite")
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", invite, err
	}
	if invite.Input.Reconnect && invite.Input.Phone == phone {
		switch invite.State {
		case domain.OperationInFlight, domain.OperationPrepared:
			if s.Clock.Now().Sub(invite.UpdatedAt) > 15*time.Minute {
				return "contact_support", invite, nil
			}
			return "reconnecting", invite, nil
		case domain.OperationRejected, domain.OperationUncertain:
			return "contact_support", invite, nil
		default:
			if invite.Result == "invitation_sent" || invite.Result == "invitation_exists" {
				return "accept_invitation", invite, nil
			}
			return "contact_support", invite, nil
		}
	}
	changed := b.PhoneHash != "" || (invite.Input.Phone != "" && invite.Input.Phone != phone)
	if !changed && b.ExecutorID != 0 && b.PhoneHash == "" && c.LastError != "" {
		changed = true
	}
	if !changed {
		return "", invite, nil
	}
	if invite.State == domain.OperationInFlight || invite.State == domain.OperationUncertain {
		return "contact_support", invite, nil
	}
	return "reconnect", invite, nil
}

// ReconnectFromCabinet never accepts a destination from the client. The
// submitted number only guards against a stale confirmation in another tab.
func (s *Service) ReconnectFromCabinet(ctx context.Context, org, user uuid.UUID, expected string) (ContractorView, error) {
	const action = "rocketwork.reconnect"
	store, ok := s.Store.(domain.ReconnectStore)
	if !ok || s.Config.ProviderScope == nil || !s.Config.ProviderEnabled {
		return ContractorView{}, domain.ErrProviderDisabled
	}
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		c, err := s.Store.ContractorByOrg(ctx, org, true)
		if err != nil {
			return err
		}
		p, err := s.Organizations.ForPayout(ctx, org)
		if err != nil {
			return err
		}
		if !domain.ContractorRequired(p.LegalType) {
			return domain.ErrContractorNotRequired
		}
		if expected == "" || p.Phone != expected {
			return apperr.Conflict("phone changed").WithDetail("reason", "phone_changed")
		}
		next, old, err := s.phoneAction(ctx, c, p.Phone)
		if err != nil {
			return err
		}
		if next == "reconnecting" {
			return nil
		}
		if next != "reconnect" {
			return domain.ErrInvalidPayoutState
		}
		if err = s.cabinetLimit(ctx, "Payout.Reconnect", action, user); err != nil {
			return err
		}
		now := s.Clock.Now()
		if old.CorrelationID != uuid.Nil {
			if old.Input.INN != p.INN {
				return domain.ErrInvalidPayoutState
			}
			if old.Input.Reconnect && now.Sub(old.CreatedAt) < time.Minute {
				return apperr.RateLimited("user", time.Minute)
			}
			if err = store.ArchiveInvite(ctx, old.CorrelationID, now); err != nil {
				return err
			}
		}
		o, err := store.PrepareOnboarding(ctx, domain.Onboarding{
			Scope: *s.Config.ProviderScope, OrganizationID: org, Action: "invite", CorrelationID: ids.New(), CreatedAt: now,
			Input: domain.OnboardingInput{Phone: p.Phone, INN: p.INN, Reconnect: true},
		})
		if err != nil {
			return err
		}
		if err = s.Jobs.Enqueue(ctx, job.Job{Kind: KindOnboardExecutor, DedupeKey: KindOnboardExecutor + ":" + o.CorrelationID.String(),
			Payload: OnboardingPayload{OrganizationID: org, Action: "invite", CorrelationID: o.CorrelationID}, MaxAttempts: EnsureAttempts}); err != nil {
			return err
		}
		return s.cabinetAudit(ctx, action, org)
	})
	if err != nil {
		return ContractorView{}, err
	}
	return s.Status(ctx, org)
}
