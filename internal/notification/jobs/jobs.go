// Package jobs — обработчики заданий модуля уведомлений.
package jobs

import (
	"context"
	"time"

	"github.com/leha-creator/chanly/internal/notification/app"
	"github.com/leha-creator/chanly/internal/platform/job"
)

// Register регистрирует обычную и административную доставку (07 §2). Исчерпание попыток помечает уведомление
// failed и оповещения не поднимает: сбой доставки не требует человека (07 §6, R-7).
func Register(w *job.Worker, svc *app.Service) {
	w.RegisterPeriodic("notify_bound_max_acts", job.Every(2*time.Minute), func(ctx context.Context, _ job.Running) error {
		return svc.NotifyBoundMAXActs(ctx)
	}, job.HandlerOptions{})
	send := func(ctx context.Context, r job.Running) error {
		id, err := app.DecodeSendPayload(r.Payload)
		if err != nil {
			return err
		}
		return svc.Send(ctx, id)
	}
	opts := job.HandlerOptions{
		NoFailureAlert: true,
		OnExhausted: func(ctx context.Context, r job.Running, err error) {
			if id, derr := app.DecodeSendPayload(r.Payload); derr == nil {
				svc.Exhausted(ctx, id, err)
			}
		},
	}
	w.Register(app.KindSendNotification, send, opts)
	w.Register(app.KindSendAdminNotification, send, opts)
}
