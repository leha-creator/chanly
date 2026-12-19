// Package actref defines the publication cell shared by payout snapshots and RocketWork.
package actref

import (
	"net/url"
	"strings"

	"github.com/google/uuid"
)

const prefix = "Закрытый канал MAX «"
const separator = "», размещение "

func Private(title string, placement uuid.UUID) string {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" || placement == uuid.Nil {
		return ""
	}
	return prefix + title + separator + placement.String()
}

func Valid(value string) bool {
	if strings.HasPrefix(value, prefix) {
		i := strings.LastIndex(value, separator)
		if i <= len(prefix) {
			return false
		}
		id, err := uuid.Parse(value[i+len(separator):])
		return err == nil && Private(value[len(prefix):i], id) == value
	}
	return ValidURL(value)
}

func ValidURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}
