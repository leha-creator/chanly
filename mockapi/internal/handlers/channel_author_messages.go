package handlers

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"maxim/mockapi/internal/api"
	"maxim/mockapi/internal/store"
)

func activeDialog(d *store.Data, ch *store.Channel) int64 {
	if ch.MAXVerifiedAt.After(d.AuthorMAXReset[ch.AuthorID]) {
		return ch.AuthorMAX
	}
	return 0
}

func sharedBinding(bindings map[uuid.UUID]int64, author uuid.UUID, id int64) bool {
	for owner, bound := range bindings {
		if owner != author && bound == id {
			return true
		}
	}
	return false
}

func mockAuthorMethods(tx *store.Tx, ch *store.Channel) []api.ChannelContactMethod {
	var methods []api.ChannelContactMethod
	u := tx.D.Users[ch.AuthorID]
	if u == nil || u.Blocked || ch.OrgID == nil || u.OrgID == nil || *u.OrgID != *ch.OrgID {
		return methods
	}
	org := tx.D.Orgs[*ch.OrgID]
	if org == nil || org.Status != "active" {
		return methods
	}
	if u.Email != "" {
		methods = append(methods, "email")
	}
	bound, dialog := tx.D.MaxBotBindings[u.ID], activeDialog(tx.D, ch)
	if bound == 0 || dialog == 0 || bound == dialog {
		id := max(bound, dialog)
		if id > 0 && !sharedBinding(tx.D.MaxBotBindings, u.ID, id) && !slices.ContainsFunc(tx.D.Channels, func(other *store.Channel) bool {
			return other.AuthorID != u.ID && activeDialog(tx.D, other) == id
		}) {
			methods = append(methods, "max_bot")
		}
	}
	if id := tx.D.TelegramBotBindings[u.ID]; id > 0 && !sharedBinding(tx.D.TelegramBotBindings, u.ID, id) {
		methods = append(methods, "telegram_bot")
	}
	return methods
}

func (h *Handlers) GetAdminChannelContactMethods(ctx context.Context, req api.GetAdminChannelContactMethodsRequestObject) (api.GetAdminChannelContactMethodsResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	if _, err := admin(ctx, tx); err != nil {
		return nil, err
	}
	ch, err := tx.Channel(req.Id)
	if err != nil {
		return nil, err
	}
	items := []api.ChannelContactMethodItem{}
	for _, method := range mockAuthorMethods(tx, ch) {
		items = append(items, api.ChannelContactMethodItem{Method: method})
	}
	return api.GetAdminChannelContactMethods200JSONResponse{Items: items}, nil
}

func (h *Handlers) SendAdminChannelMessage(ctx context.Context, req api.SendAdminChannelMessageRequestObject) (api.SendAdminChannelMessageResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	actor, err := admin(ctx, tx)
	if err != nil {
		return nil, err
	}
	ch, err := tx.Channel(req.Id)
	if err != nil {
		return nil, err
	}
	key := req.Params.IdempotencyKey
	if strings.TrimSpace(key) == "" || utf8.RuneCountInString(key) > 64 {
		return nil, store.Validation("Idempotency-Key", "invalid")
	}
	if req.Body == nil || req.Body.Text == "" || utf8.RuneCountInString(req.Body.Text) > 2000 || strings.ContainsRune(req.Body.Text, 0) {
		return nil, store.Validation("text", "invalid")
	}
	if !req.Body.Method.Valid() {
		return nil, store.Validation("method", "invalid")
	}
	key = actor.ID.String() + ":" + ch.ID.String() + ":" + key
	if old, ok := tx.D.AuthorMessages[key]; ok {
		if old.Body != *req.Body {
			return nil, store.Conflict("conflict", "idempotency key already used", map[string]any{"reason": "idempotency_conflict"})
		}
	} else {
		if !slices.Contains(mockAuthorMethods(tx, ch), req.Body.Method) {
			return nil, store.Conflict("conflict", "contact method unavailable", map[string]any{"reason": "method_unavailable"})
		}
		id := store.NewID()
		tx.D.AuthorMessages[key] = store.AuthorMessage{ID: id, ChannelID: ch.ID, ActorID: actor.ID, CreatedAt: tx.Now, Body: *req.Body, Status: "queued"}
		tx.Audit(actor.ID, ch.OrgID, "channel.author_message.queued", "channel", ch.ID.String(), "", map[string]any{"message_id": id, "method": req.Body.Method})
	}
	return api.SendAdminChannelMessage202JSONResponse{Status: "queued"}, nil
}

func (h *Handlers) ListAdminChannelMessages(ctx context.Context, req api.ListAdminChannelMessagesRequestObject) (api.ListAdminChannelMessagesResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	viewer, err := admin(ctx, tx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Channel(req.Id); err != nil {
		return nil, err
	}
	limit := 20
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
		if limit < 1 || limit > 100 {
			return nil, store.Invalid("limit", "out_of_range", "limit must be between 1 and 100")
		}
	}
	var rows []store.AuthorMessage
	for _, msg := range tx.D.AuthorMessages {
		if msg.ChannelID == req.Id {
			rows = append(rows, msg)
		}
	}
	slices.SortFunc(rows, func(a, b store.AuthorMessage) int {
		if cmp := b.CreatedAt.Compare(a.CreatedAt); cmp != 0 {
			return cmp
		}
		return bytes.Compare(b.ID[:], a.ID[:])
	})
	if req.Params.Cursor != nil {
		cursor, err := uuid.Parse(*req.Params.Cursor)
		index := slices.IndexFunc(rows, func(msg store.AuthorMessage) bool { return msg.ID == cursor })
		if err != nil || index < 0 {
			return nil, store.Invalid("cursor", "invalid_cursor", "invalid message cursor")
		}
		rows = rows[index+1:]
	}
	out := api.ListAdminChannelMessages200JSONResponse{Items: []api.ChannelAuthorMessageHistoryItem{}}
	if len(rows) > limit {
		rows = rows[:limit]
		cursor := rows[limit-1].ID.String()
		out.NextCursor = &cursor
	}
	for _, msg := range rows {
		label := "Администратор"
		if u := tx.D.Users[msg.ActorID]; u != nil && u.Email != "" {
			label = emailFor(viewer, u.Email)
		}
		out.Items = append(out.Items, api.ChannelAuthorMessageHistoryItem{
			Id: msg.ID, CreatedAt: msg.CreatedAt, Method: msg.Body.Method, Text: msg.Body.Text,
			Status: msg.Status, ActorLabel: label,
		})
	}
	return out, nil
}
