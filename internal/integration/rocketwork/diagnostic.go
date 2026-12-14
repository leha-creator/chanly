package rocketwork

import (
	"encoding/json"
	"strings"
	"unicode"
)

// Error messages can echo personal data, credentials and entire service rows.
// Only emit words from this closed vocabulary, never arbitrary provider text.
var diagnosticWords = func() map[string]bool {
	words := strings.Fields(`
		category type external_id executor_inn executor_id current_employment_kind amount_gross title description
		document_name document_number document_date period_from period_to act_required tax_retention autosignable
		autocomplete autopayable services quantity unit_price_cents total_price_cents metadata task_variables
		id_ispolnitelya data_akcepta table nomer_zakaza kanal_max_ssylka_na_pub format data_i_srok_razmeshcheniya stoimost_uslug
		invalid required missing blank duplicate taken already exists too long short insufficient funds balance
		not found allowed valid validation_error invalid_request unauthorized forbidden
		не нет на или для до после при без только должен должна должно быть может нельзя невозможно
		заполнен заполнено заполнена заполнены указан указана указано указаны отсутствует отсутствуют
		некорректный некорректная некорректное неверный неверная неверное недопустимый недопустимое
		обязательное поле обязательно обязателен обязательна требуется необходимо
		найден найдена найдено подключен доступен доступна разрешено запрещено уже существует занят
		длина меньше больше менее более слишком символов цифр соответствует совпадает превышает
		заголовок описание описания название названия услуги услуг стоимость произведению цены количество
		сумма суммы итоговая цена валюта баланс недостаточно средств комиссия лимит депозит
		исполнитель исполнителя исполнителем инн самозанятый самозанятого ип статус статусе реквизиты
		заказчик заказчика компания компании категория категории тип заказа сделка сделки сделку
		номер дата даты начала окончания период договора договор акт акта шаблон шаблона документ
		документа документы подписан подписания подписать подпись переменная переменные параметр значение
		создать создание создания ошибка валидации формата формат идентификатор внешний
	`)
	set := make(map[string]bool, len(words))
	for _, word := range words {
		set[word] = true
	}
	return set
}()

// RocketWork Error.errors contains strings or objects with error/title/message.
// Ignore nested service data, even when it contains recognizable words.
func providerDiagnostic(body []byte) string {
	if len(body) == 0 {
		return "empty"
	}
	if len(body) > 64<<10 {
		return "oversized"
	}
	var response map[string]any
	if json.Unmarshal(body, &response) != nil {
		return "unrecognized_format"
	}
	var hints []string
	add := func(value any) {
		text, ok := value.(string)
		if !ok || len(hints) >= 5 {
			return
		}
		words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
		})
		var safe []string
		for _, word := range words {
			if diagnosticWords[word] {
				safe = append(safe, word)
			} else if len(safe) == 0 || safe[len(safe)-1] != "…" {
				safe = append(safe, "…")
			}
			if len(safe) == 20 {
				break
			}
		}
		if len(safe) > 0 && !(len(safe) == 1 && safe[0] == "…") {
			hints = append(hints, strings.Join(safe, " "))
		}
	}
	items, _ := response["errors"].([]any)
	for _, item := range items[:min(5, len(items))] {
		switch v := item.(type) {
		case string:
			add(v)
		case map[string]any:
			for _, key := range []string{"field", "code", "title", "error", "message"} {
				add(v[key])
			}
		}
	}
	add(response["code"])
	add(response["error"])
	add(response["message"])
	if len(hints) == 0 {
		return "unclassified"
	}
	return strings.Join(hints, " | ")
}
