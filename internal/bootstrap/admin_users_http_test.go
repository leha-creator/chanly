package bootstrap

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	account "github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/apigen"
)

func TestAdminUsersHTTP(t *testing.T) {
	a := newTestApp(t)
	a.publishAll()
	mod := a.adminClient("moderator.users@example.ru", account.AdminModerator)
	senior := a.adminClient("senior.users@example.ru", account.AdminSenior)
	member := a.advertiserClient("member.users@example.ru")
	expectStatus(t, member.do(http.MethodGet, "/admin/users", nil), http.StatusForbidden, "member cannot search accounts")

	var found page[apigen.AdminUserListItem]
	senior.do(http.MethodGet, "/admin/users?query=MODERATOR.USERS@example.ru", nil).json(t, &found)
	if len(found.Items) != 1 || found.Items[0].Email != "moderator.users@example.ru" || found.Items[0].OrganizationCount != 0 {
		t.Fatalf("search for account without organization: %+v", found.Items)
	}
	id := found.Items[0].Id.String()
	mod.do(http.MethodGet, "/admin/users?query="+id+"&status=active", nil).json(t, &found)
	if len(found.Items) != 1 || found.Items[0].Id.String() != id || found.Items[0].Email == "moderator.users@example.ru" {
		t.Fatalf("moderator search by UUID: %+v", found.Items)
	}
	mod.do(http.MethodGet, "/admin/users?query="+id+"&status=blocked", nil).json(t, &found)
	if len(found.Items) != 0 {
		t.Fatalf("status filter: %+v", found.Items)
	}
	expectStatus(t, senior.do(http.MethodGet, "/admin/users/"+uuid.NewString(), nil), http.StatusNotFound, "unknown account")

	senior.do(http.MethodGet, "/admin/users?query=member.users@example.ru", nil).json(t, &found)
	if len(found.Items) != 1 || found.Items[0].OrganizationCount != 1 {
		t.Fatalf("search for organization member: %+v", found.Items)
	}
	var detail apigen.AdminUserDetail
	mod.do(http.MethodGet, "/admin/users/"+found.Items[0].Id.String(), nil).json(t, &detail)
	if detail.User.Email == "member.users@example.ru" || len(detail.Organizations) != 1 ||
		detail.Organizations[0].Id.String() != a.orgOf("member.users@example.ru") {
		t.Fatalf("moderator user detail: %+v", detail)
	}
}
