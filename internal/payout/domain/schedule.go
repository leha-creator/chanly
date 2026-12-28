package domain

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/platform/money"
)

const (
	ScheduleInherit    = "inherit"
	ScheduleIndividual = "individual"
	ScheduleMonthly    = "monthly"
)

// ScheduleScope with both IDs unset addresses the registry default.
type ScheduleScope struct {
	OrganizationID uuid.UUID
	PlacementID    uuid.UUID
}

type Schedule struct {
	Calendar                                     string
	Transition                                   *time.Time
	PreviousCalendar                             *string
	Bank                                         bool
	OrganizationName                             string
	Overrides                                    int
	Mode                                         string
	Revision                                     int64
	Monthly, InheritedMonthly, Available, Locked bool
	OrganizationID, PeriodID                     uuid.UUID
	Amount                                       money.Kopecks
}

type ScheduleStore interface {
	Schedule(context.Context, ScheduleScope) (Schedule, error)
	ScheduleForAcceptance(context.Context, uuid.UUID, uuid.UUID, time.Time) (bool, error)
	LockSchedule(context.Context, ScheduleScope, int64) error
	WriteSchedule(context.Context, ScheduleScope, string, string, *string, *time.Time) error
	DetachPeriodItem(context.Context, uuid.UUID, uuid.UUID) error
}

func ScheduleMode(monthly bool) string {
	if monthly {
		return ScheduleMonthly
	}
	return ScheduleIndividual
}

func (scope ScheduleScope) Allows(mode string) bool {
	if scope.OrganizationID != uuid.Nil && scope.PlacementID != uuid.Nil {
		return false
	}
	switch mode {
	case ScheduleInherit:
		return scope.OrganizationID != uuid.Nil || scope.PlacementID != uuid.Nil
	case ScheduleIndividual:
		return true
	case ScheduleMonthly:
		return scope.PlacementID == uuid.Nil
	default:
		return false
	}
}
