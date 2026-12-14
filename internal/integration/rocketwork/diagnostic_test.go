package rocketwork

import (
	"strings"
	"testing"
)

func TestProviderDiagnostic(t *testing.T) {
	c := &Client{opts: Options{Token: "rw-secret", WebhookSecret: []byte("hook-key")}}
	for _, tc := range []struct{ body, want string }{
		{`{"errors":["Неизвестная переменная {{TABLE.FOO_BAR}} в документе «Акт СМЗ»."]}`, "Неизвестная переменная {{TABLE.FOO_BAR}} в документе «Акт СМЗ»."},
		{`{"errors":[{"error":"Ошибка услуги","service":{"description":"secret","quantity":42}}]}`, "Ошибка услуги"},
		{`{"errors":[{"title":"document_name","message":"Шаблон для Иван Иванов не найден"},{"field":"executor_inn","code":"invalid","message":"ИНН 123456789012"}]}`, "document_name | Шаблон для [redacted] не найден | executor_inn | invalid | ИНН [redacted]"},
		{`{"code":400,"message":"invalid external_id: https://example.com/private?token=abcdef"}`, "invalid external_id: [redacted]"},
		{`{"errors":[{"error":"Bearer secret","service":{"description":"invalid title"}}],"token":"secret"}`, "[redacted]"},
		{`{"error":{"message":"rw-secret hook-key user@example.com +7 (999) 000-00-00"}}`, "[redacted] [redacted] [redacted] [redacted]"},
		{`{"errors":["1","2","3","4","5","Шестая переменная TABLE.NOMER_ZAKAZA"]}`, "1 | 2 | 3 | 4 | 5 | Шестая переменная TABLE.NOMER_ZAKAZA"},
		{"<html>private</html>", "unrecognized_format"},
		{strings.Repeat("x", 65537), "oversized"},
		{"", "empty"},
	} {
		if got := c.providerDiagnostic([]byte(tc.body)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
