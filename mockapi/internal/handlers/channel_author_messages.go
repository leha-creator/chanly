package handlers

import (
	"context"
	"github.com/google/uuid"
	"maxim/mockapi/internal/api"
	"maxim/mockapi/internal/store"
	"slices"
	"strings"
	"unicode/utf8"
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
		if old != *req.Body {
			return nil, store.Conflict("conflict", "idempotency key already used", map[string]any{"reason": "idempotency_conflict"})
		}
	} else {
		if !slices.Contains(mockAuthorMethods(tx, ch), req.Body.Method) {
			return nil, store.Conflict("conflict", "contact method unavailable", map[string]any{"reason": "method_unavailable"})
		}
		tx.D.AuthorMessages[key] = *req.Body
		tx.Audit(actor.ID, ch.OrgID, "channel.author_message.queued", "channel", ch.ID.String(), "", map[string]any{"message_id": store.NewID(), "method": req.Body.Method})
	}
	return api.SendAdminChannelMessage202JSONResponse{Status: "queued"}, nil
}
