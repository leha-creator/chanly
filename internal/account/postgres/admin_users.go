package postgres

import (
	"context"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/account/postgres/sqlc"
)

func (r *Organizations) ListAdminUsers(ctx context.Context, f domain.AdminUserFilter) ([]domain.AdminUserItem, int, error) {
	const op = "Account.Organizations.ListAdminUsers"
	q := r.s.q(ctx)
	rows, err := q.AdminListUsers(ctx, sqlc.AdminListUsersParams{
		Query: f.Query, UserID: f.UserID, Status: f.Status, Lim: int32(f.Limit), Off: int32(f.Offset),
	})
	if err != nil {
		return nil, 0, r.s.fail(ctx, op, err)
	}
	total, err := q.AdminCountUsers(ctx, sqlc.AdminCountUsersParams{Query: f.Query, UserID: f.UserID, Status: f.Status})
	if err != nil {
		return nil, 0, r.s.fail(ctx, op, err)
	}
	items := make([]domain.AdminUserItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, domain.AdminUserItem{User: *userFromRow(row.User), OrganizationCount: int(row.OrganizationCount)})
	}
	return items, int(total), nil
}

func (r *Organizations) AdminUserOrganizations(ctx context.Context, id uuid.UUID) ([]domain.AdminOrganizationItem, error) {
	rows, err := r.s.q(ctx).AdminUserOrganizations(ctx, id)
	if err != nil {
		return nil, r.s.fail(ctx, "Account.Organizations.AdminUserOrganizations", err)
	}
	items := make([]domain.AdminOrganizationItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, domain.AdminOrganizationItem{
			ID: row.ID, Name: row.Name, INN: row.Inn, LegalType: domain.LegalType(row.LegalType),
			Status: domain.Status(row.Status), Advertiser: row.IsAdvertiser, Blogger: row.IsBlogger, CreatedAt: row.CreatedAt,
		})
	}
	return items, nil
}
