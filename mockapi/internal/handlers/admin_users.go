package handlers

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"maxim/mockapi/internal/api"
	"maxim/mockapi/internal/store"
)

func userOrganizations(tx *store.Tx, viewer *store.User, id uuid.UUID) []api.AdminOrganizationListItem {
	items := []api.AdminOrganizationListItem{}
	for _, org := range tx.D.Orgs {
		if slices.ContainsFunc(tx.OrgUsers(org.ID), func(u *store.User) bool { return u.ID == id }) {
			items = append(items, orgItem(viewer, org))
		}
	}
	slices.SortFunc(items, func(a, b api.AdminOrganizationListItem) int {
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(b.Id.String(), a.Id.String())
	})
	return items
}

func (h *Handlers) ListAdminUsers(ctx context.Context, req api.ListAdminUsersRequestObject) (api.ListAdminUsersResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	viewer, err := admin(ctx, tx)
	if err != nil {
		return nil, err
	}
	var query string
	if req.Params.Query != nil {
		query = strings.ToLower(strings.TrimSpace(*req.Params.Query))
	}
	id, parseErr := uuid.Parse(query)
	users := []*store.User{}
	for _, user := range tx.D.Users {
		if query != "" && query != strings.ToLower(user.Email) && (parseErr != nil || user.ID != id) {
			continue
		}
		if status := req.Params.Status; status != nil && (*status == "blocked") != user.Blocked {
			continue
		}
		users = append(users, user)
	}
	slices.SortFunc(users, func(a, b *store.User) int {
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(b.ID.String(), a.ID.String())
	})
	users, next, total := page(users, req.Params.Limit, req.Params.Cursor)
	items := make([]api.AdminUserListItem, 0, len(users))
	for _, user := range users {
		item := recast[api.AdminUserListItem](adminUser(viewer, user))
		item.OrganizationCount = len(userOrganizations(tx, viewer, user.ID))
		items = append(items, item)
	}
	return api.ListAdminUsers200JSONResponse{Items: items, NextCursor: next, Total: total}, nil
}

func (h *Handlers) GetAdminUser(ctx context.Context, req api.GetAdminUserRequestObject) (api.GetAdminUserResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	viewer, err := admin(ctx, tx)
	if err != nil {
		return nil, err
	}
	user, err := targetUser(tx, req.Id)
	if err != nil {
		return nil, err
	}
	out := api.GetAdminUser200JSONResponse{
		User: adminUser(viewer, user), Organizations: userOrganizations(tx, viewer, user.ID),
	}
	for id, conversation := range tx.D.Support.Conversations {
		if linked := supportLinkedUser(tx, conversation); linked != nil && *linked == user.ID {
			out.SupportConversationId = &id
			break
		}
	}
	return out, nil
}
