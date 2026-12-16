package rocketwork_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/leha-creator/chanly/internal/integration/rocketwork"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

func TestPaidTaskGrossEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		value     any
		want      int64
	}{
		{"production shape", "", nil, 50000},
		{"numeric fee", "fee", 500, 50000},
		{"explicit amount wins", "executor_amount_gross", "470.00", 47000},
		{"unpaid", "status", "paying", 0},
		{"no timestamp", "paid_at", nil, 0},
		{"withdrawal", "type", "Withdrawal", 0},
		{"fee missing", "fee", nil, 0},
		{"different fee", "fee", "499.99", 0},
		{"subkopeck fee", "fee", "500.001", 0},
		{"extra unknown", "additional_commission_result", nil, 0},
		{"extra malformed", "additional_commission_result", "bad", 0},
		{"extra charged", "additional_commission_result", "1.00", 0},
		{"executor charge", "additional_commission_from", "executor", 0},
		{"configured charge", "additional_commission_value", "2.50", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := map[string]any{"id": 7, "type": "OneTime", "status": "paid", "paid_at": "2026-12-16T11:39:08Z", "amount_gross": "500.0", "fee": "500.0", "commission": "12.5", "additional_commission_result": "0.0", "additional_commission_from": nil, "additional_commission_value": nil}
			if tc.key != "" {
				task[tc.key] = tc.value
			}
			c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"task": task}) })
			s, err := c.GetTask(context.Background(), 7)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == 0 {
				if s.ExecutorAmountKopecks != nil {
					t.Fatal("unverified executor amount")
				}
			} else if s.ExecutorAmountKopecks == nil || *s.ExecutorAmountKopecks != tc.want || s.CommissionKopecks == nil || *s.CommissionKopecks != 1250 {
				t.Fatal("incorrect gross or commission")
			}
		})
	}
}

func syntheticTerms(form string) rocketwork.TaskTerms {
	t := rocketwork.TaskTerms{ExternalID: "synthetic-task", ExecutorINN: "000000000000", EmploymentKind: "entrepreneur", AmountKopecks: 123456789012345, Title: "Synthetic task", Description: "Synthetic placement service", SignatureForm: form, TaxRetention: false, ActRequired: true}
	if form == "manual" {
		t.DocumentNumber = "synthetic-contract"
		t.DocumentDate = "2026-11-09"
	} else {
		t.DocumentName = "synthetic-template"
		t.PeriodFrom = "2026-11-09"
		t.PeriodTo = "2026-12-09"
	}
	return t
}
func TestCreateTaskUsesDocumentedContractAndExactMoney(t *testing.T) {
	validate := contractValidator(t)
	for _, form := range []string{"online", "manual"} {
		t.Run(form, func(t *testing.T) {
			terms := syntheticTerms(form)
			c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/api/tasks" || r.Header.Get("Idempotency-Key") != "" {
					t.Error("wrong creation request")
				}
				var body map[string]any
				decoder := json.NewDecoder(r.Body)
				decoder.UseNumber()
				if err := decoder.Decode(&body); err != nil {
					t.Fatal(err)
				}
				if err := validate("/components/schemas/TaskCreateParams", body); err != nil {
					t.Error(err)
				}
				if body["amount_gross"] != json.Number("1234567890123.45") || body["autopayable"] != false || body["autosignable"] != false || body["tax_retention"] != false || body["executor_inn"] != terms.ExecutorINN {
					t.Error("money or explicit policy changed")
				}
				if _, ok := body["signature_form"]; ok {
					t.Error("undocumented request property")
				}
				if form == "online" {
					if _, ok := body["document_number"]; ok {
						t.Error("online with manual agreement")
					}
				} else {
					if _, ok := body["document_name"]; ok {
						t.Error("manual with online template")
					}
				}
				executor := syntheticExecutor()
				executor["employment_kind"] = "entrepreneur"
				response := map[string]any{"task": map[string]any{"id": 7, "type": "OneTime", "external_id": terms.ExternalID, "status": "inwork", "amount_gross": "1234567890123.45", "executor": executor, "current_employment_kind": "entrepreneur"}}
				if err := validate("/components/schemas/Task", response); err != nil {
					t.Error(err)
				}
				writeJSON(w, 200, response)
			})
			got, err := c.CreateTask(context.Background(), terms)
			if err != nil || got.AmountKopecks != terms.AmountKopecks {
				t.Fatalf("create: %+v %v", got, err)
			}
		})
	}
}
func TestCreateTaskInvalidPolicyStopsBeforeNetwork(t *testing.T) {
	c := rocketwork.New(nil, nil, rocketwork.Options{}, logx.Discard())
	tm := syntheticTerms("manual")
	tm.DocumentDate = ""
	if _, err := c.CreateTask(context.Background(), tm); !errors.Is(err, rocketwork.ErrFormat) {
		t.Fatal(err)
	}
	tm = syntheticTerms("online")
	tm.Autocomplete = true
	if _, err := c.CreateTask(context.Background(), tm); !errors.Is(err, rocketwork.ErrFormat) {
		t.Fatal(err)
	}
}

func TestCreateTaskDiagnosticRedacted(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 400, map[string]any{"errors": []string{"TABLE.COST invalid for user@example.org"}})
	})
	_, err := c.CreateTask(context.Background(), syntheticTerms("online"))
	var rej *rocketwork.RejectedError
	if !errors.As(err, &rej) || rej.Message != "HTTP 400" || rej.Diagnostic != "HTTP 400 TABLE.COST invalid for [redacted]" {
		t.Fatal("unexpected refusal", err)
	}
}
