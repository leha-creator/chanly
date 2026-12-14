package rocketwork

import (
	"strings"
	"testing"
)

func TestProviderDiagnostic(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"errors":["Не заполнен заголовок"]}`, "не заполнен заголовок"},
		{`{"errors":[{"error":"Стоимость услуги не соответствует произведению цены на количество услуг","service":{"description":"secret","quantity":42}}]}`, "стоимость услуги не соответствует произведению цены на количество услуг"},
		{`{"errors":[{"title":"document_name","message":"Шаблон Иван Иванов не найден"},{"field":"executor_inn","code":"invalid","message":"ИНН 123456789012"}]}`, "document_name | шаблон … не найден | executor_inn | invalid | инн …"},
		{`{"code":400,"message":"invalid external_id: https://example.com/private?token=abcdef"}`, "invalid external_id …"},
		{`{"errors":[{"error":"Bearer secret","service":{"description":"invalid title"}}],"token":"secret"}`, "unclassified"},
		{`{"errors":["title","title","title","title","title","description"]}`, "title | title | title | title | title"},
		{"<html>private</html>", "unrecognized_format"},
		{strings.Repeat("x", 65537), "oversized"},
		{"", "empty"},
	} {
		if got := providerDiagnostic([]byte(tc.body)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
