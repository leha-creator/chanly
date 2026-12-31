package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/logx"
	"github.com/leha-creator/chanly/internal/platform/money"
)

// Реестр выплат через HTTP (этап «API администратора», R-2, R-14).

// ActionExported — выгрузка реестра в CSV (R-14).
const ActionExported = "payout.exported"

// ExportLimit — строк в выгрузке CSV не больше (exportAdminPayouts).
const ExportLimit = 10_000

// NeedsApproval — отметка выплаты на сумму amount требует второго senior (R-2).
func (s *Service) NeedsApproval(amount money.Kopecks) bool {
	return s.Config.SecondApproval > 0 && amount > s.Config.SecondApproval
}

// MarkPaidPayload — описание отметки выплаты в запросе подтверждения.
type MarkPaidPayload struct {
	PayoutID      uuid.UUID `json:"payout_id"`
	BankReference string    `json:"bank_reference"`
	Reason        string    `json:"reason"`
}

// AdminPage — страница реестра с заказом и каналом и общее число строк.
func (s *Service) AdminPage(ctx context.Context, f domain.AdminFilter) ([]PayoutItem, domain.RegistryPage, error) {
	if s.Config.ProviderScope != nil {
		f.Scope = *s.Config.ProviderScope
	}
	page, err := s.Store.AdminRegistry(ctx, f)
	if err != nil {
		return nil, page, err
	}
	items, err := s.briefsWithWorkflows(ctx, page.Rows, page.Workflows)
	if err != nil {
		return nil, page, err
	}
	for i := range items {
		items[i].Registry = &page.Entries[i]
		if !s.Config.ProviderEnabled || s.Config.ProviderScope == nil {
			items[i].Registry.Switchable = false
		}
	}
	return items, page, nil
}

// PlacementPayouts — попытки размещения для карточки администратора, новые сверху; retryable —
// последнюю можно повторить (failed, размещение в accepted).
func (s *Service) PlacementPayouts(ctx context.Context, placementID uuid.UUID) (items []PayoutItem, retryable bool, err error) {
	rows, err := s.Store.PlacementPayouts(ctx, placementID)
	if err != nil {
		return nil, false, err
	}
	if items, err = s.withBriefs(ctx, rows); err != nil {
		return nil, false, err
	}
	if len(rows) > 0 && rows[0].Status == domain.StatusFailed {
		info, err := s.Placements.Info(ctx, placementID)
		if err != nil {
			return nil, false, err
		}
		retryable = info.Status == domain.PlacementStatusAccepted
	}
	return items, retryable, nil
}

func (s *Service) withBriefs(ctx context.Context, rows []domain.Payout) ([]PayoutItem, error) {
	return s.briefsWithWorkflows(ctx, rows, nil)
}

func (s *Service) briefsWithWorkflows(ctx context.Context, rows []domain.Payout, workflows map[uuid.UUID]domain.Workflow) ([]PayoutItem, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, p := range rows {
		ids = append(ids, p.PlacementID)
	}
	briefs, err := s.Placements.Brief(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("payout admin briefs: %w", err)
	}
	manual := map[uuid.UUID]bool{}
	if store, ok := s.Store.(domain.ReviewStore); ok && len(rows) > 0 {
		payoutIDs := make([]uuid.UUID, 0, len(rows))
		for _, p := range rows {
			if p.Method == domain.MethodRocketwork {
				payoutIDs = append(payoutIDs, p.ID)
			}
		}
		if len(payoutIDs) > 0 {
			selected, e := store.ListManualReviews(ctx, payoutIDs)
			if e != nil {
				return nil, e
			}
			for _, id := range selected {
				manual[id] = true
			}
		}
	}
	out := make([]PayoutItem, 0, len(rows))
	for _, p := range rows {
		var view *WorkflowView
		if workflows == nil {
			view, err = s.workflowView(ctx, p)
			if err != nil {
				return nil, err
			}
		} else if w, ok := workflows[p.ID]; ok {
			view = s.viewOfWorkflow(w, p)
		}
		if view != nil {
			// Executor signing links must not be included in the bulk registry.
			view.Documents.AcceptanceSigningURL = ""
		}
		item := PayoutItem{Payout: p, Brief: briefs[p.PlacementID], Workflow: view}
		if p.Method == domain.MethodRocketwork {
			v := manual[p.ID]
			item.ManualReview = &v
		}
		out = append(out, item)
	}
	if err := s.attachPeriods(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// AdminSummary — сводка adm/payouts: по состояниям и депозит по журналу и данным провайдера.
type AdminSummary struct {
	ByStatus                                []domain.StatusTotal
	DepositLedger                           money.Kopecks
	DepositAPI                              *int64
	DepositCheckedAt                        *time.Time
	DepositAPIShortage                      *int64
	DepositCurrentShortage                  *int64
	PendingAmount                           int64
	ReservedAmount, CurrentNeed, CurrentFee int64
	Payable                                 money.Kopecks
	InProgress                              money.Kopecks
	Shortage                                money.Kopecks
}

// AdminSummary собирает сводку реестра выплат.
func (s *Service) AdminSummary(ctx context.Context) (AdminSummary, error) {
	var out AdminSummary
	var err error
	if out.ByStatus, err = s.Store.AdminTotals(ctx); err != nil {
		return AdminSummary{}, err
	}
	for _, t := range out.ByStatus {
		if t.Status == domain.StatusCreated || t.Status == domain.StatusSent {
			out.InProgress += t.Amount
		}
	}
	if out.DepositLedger, err = s.Ledger.DepositBalance(ctx); err != nil {
		return AdminSummary{}, err
	}
	if out.Payable, err = s.Ledger.PayableBalance(ctx); err != nil {
		return AdminSummary{}, err
	}
	rwPayable, err := s.Store.RocketworkPayable(ctx)
	if err != nil {
		return AdminSummary{}, err
	}
	inFlight, err := s.Store.RocketworkInFlight(ctx)
	if err != nil {
		return AdminSummary{}, err
	}
	out.PendingAmount = int64(inFlight)
	out.ReservedAmount = int64(rwPayable.ReservedTotal())
	out.CurrentNeed = int64(rwPayable.CurrentNeed())
	out.CurrentFee = int64(rwPayable.RemainingFee)
	need := rwPayable.Forecast(inFlight)
	out.Shortage = max(need+rwPayable.ReservedTotal()-out.DepositLedger, 0)
	if s.Config.ProviderEnabled {
		readCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if balance, readErr := s.Provider.GetDepositBalance(readCtx); readErr == nil {
			current := int64(max(rwPayable.CurrentNeed()-balance, 0))
			out.DepositCurrentShortage = &current
			checked := s.Clock.Now()
			amount, shortage := int64(balance), int64(max(need-balance, 0))
			out.DepositAPI, out.DepositCheckedAt, out.DepositAPIShortage = &amount, &checked, &shortage
		}
	}
	return out, nil
}

// ExportRows — строки выгрузки реестра в CSV (до ExportLimit); выгрузка пишется в журнал
// действий (R-14). Формирует файл слой HTTP.
func (s *Service) ExportRows(ctx context.Context, f domain.AdminFilter, adminID uuid.UUID) ([]PayoutItem, error) {
	const op = "Payout.Export"
	f.Limit, f.Offset = ExportLimit, 0
	rows, err := s.Store.AdminList(ctx, f)
	if err != nil {
		return nil, err
	}
	items, err := s.withBriefs(ctx, rows)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"count": len(items), "status": string(f.Status)}
	if f.OrganizationID != uuid.Nil {
		data["organization_id"] = f.OrganizationID.String()
	}
	if !f.From.IsZero() {
		data["from"] = f.From.Format("2006-01-02")
	}
	if !f.To.IsZero() {
		data["to"] = f.To.Format("2006-01-02")
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		return s.Audit.Record(ctx, audit.Entry{Action: ActionExported, ObjectType: "payout", ObjectID: "registry",
			ActorType: audit.ActorAdmin, Data: data})
	})
	if err != nil {
		return nil, err
	}
	s.log.InfoContext(ctx, "payouts exported", logx.KeyOp, op, "count", len(items), "admin_user_id", adminID)
	return items, nil
}

// PlacementPayoutItem — одна попытка с заказом и каналом (ответ повтора и отметки).
func (s *Service) PlacementPayoutItem(ctx context.Context, p domain.Payout) ([]PayoutItem, error) {
	return s.withBriefs(ctx, []domain.Payout{p})
}
