package app

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

func (s *Service) ListAdminUsers(ctx context.Context, f domain.AdminUserFilter) ([]domain.AdminUserItem, int, error) {
	f.Query = strings.TrimSpace(f.Query)
	if id, err := uuid.Parse(f.Query); err == nil {
		f.UserID = &id
	}
	items, total, err := s.AdminUsers.ListAdminUsers(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	s.log.DebugContext(ctx, "admin users listed", logx.KeyOp, "Account.ListAdminUsers", "count", len(items), "total", total)
	return items, total, nil
}

func (s *Service) AdminUserDetail(ctx context.Context, id uuid.UUID) (*domain.User, []domain.AdminOrganizationItem, error) {
	user, err := s.Users.GetByID(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil, apperr.NotFound("user not found")
	}
	if err != nil {
		return nil, nil, err
	}
	organizations, err := s.AdminUsers.AdminUserOrganizations(ctx, id)
	return user, organizations, err
}
