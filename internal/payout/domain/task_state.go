package domain

import "fmt"

func (w Workflow) ValidateTask(t ProviderTask, b ExecutorBinding) error {
	if t.ID <= 0 || (w.TaskID != nil && *w.TaskID != t.ID) || t.ExternalID != w.ExternalID || t.Type != "OneTime" || t.Amount != w.Terms.Amount || t.ExecutorID != w.Terms.ExecutorID || t.ExecutorID != b.ExecutorID || t.EmploymentKind != w.Terms.EmploymentKind || t.ExecutorINN != b.LookupValue || b.LookupKind != "inn" {
		return fmt.Errorf("%w: provider task identity or amount mismatch", ErrInvalidPayout)
	}
	if t.TaxRetention == nil || *t.TaxRetention != w.Terms.TaxRetention || t.ActRequired == nil || *t.ActRequired != w.Terms.ActRequired || !w.Terms.matchesSignature(t) {
		return fmt.Errorf("%w: provider agreement policy mismatch", ErrInvalidPayout)
	}
	return nil
}

func (a AgreementTerms) matchesSignature(t ProviderTask) bool {
	if a.SignatureForm == t.SignatureForm {
		return true
	}
	// Rocket Work reports manual for a custom act with our document number and date.
	return a.SignatureForm == "online" && t.SignatureForm == "manual" &&
		a.Variables != nil && a.ActRequired && a.DocumentNumber != "" && a.DocumentDate != "" &&
		a.DocumentNumber == t.DocumentNumber && a.DocumentDate == t.DocumentDate &&
		a.PeriodFrom == t.PeriodFrom && a.PeriodTo == t.PeriodTo
}

func OperationObserved(action, status string) bool {
	switch action {
	case "create":
		return status != ""
	case "complete":
		return status == "accepting" || status == "completed" || status == "paying" || status == "paid"
	case "sign_act", "resume_sign_act":
		return status == "completed" || status == "paying" || status == "paid"
	case "pay":
		return status == "paying" || status == "paid"
	case "cancel":
		return status == "canceled"
	}
	return false
}

func NextTaskAction(t ProviderTask) string {
	switch t.Status {
	case "inwork", "accepting":
		if t.ActRequired == nil {
			return ""
		}
		if !*t.ActRequired {
			return "complete"
		}
		// Only the executor can move a required act from inwork to accepting.
		if t.Status == "accepting" {
			return "sign_act"
		}
		return ""
	case "completed":
		return "pay"
	}
	return ""
}
