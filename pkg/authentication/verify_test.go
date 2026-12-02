package authentication_test

import (
	"net/http"
	"slices"
	"testing"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/notifications/email"
	"feldrise.com/balade/pkg/testharness"
)

type userBody struct {
	Email       string   `json:"email"`
	Roles       []string `json:"roles"`
	Permissions []string `json:"permissions"`
}

// signIn goes through the email code sign-in and returns the user and token
// the code verification answers.
func signIn(t *testing.T, h *testharness.Harness, address string) (userBody, string) {
	t.Helper()

	if response := h.Do(http.MethodPost, "/authentication/authenticate", map[string]any{"email": address}, ""); response.Code != http.StatusOK {
		t.Fatalf("authenticate: expected 200, got %d: %s", response.Code, response.Body)
	}
	sent := h.Emails.SentWithTemplate("authentication")
	code := sent[len(sent)-1].Data.(email.AuthenticationData).Code

	response := h.Do(http.MethodPost, "/authentication/verify-authentication", map[string]any{"email": address, "code": code}, "")
	if response.Code != http.StatusOK {
		t.Fatalf("verify: expected 200, got %d: %s", response.Code, response.Body)
	}
	var body struct {
		User  userBody `json:"user"`
		Token string   `json:"token"`
	}
	response.JSON(t, &body)
	return body.User, body.Token
}

func TestTheSignInAnswersTheUserWithHisRolesAndPermissionsAsMeDoes(t *testing.T) {
	h := testharness.New(t)
	vera := h.CreateUser("vera@example.com", "guide")
	var managePayments dbmodel.Permission
	h.DB.Where("name = ?", "manage:payments").First(&managePayments)
	h.DB.Create(&dbmodel.UserPermissionOverride{UserID: vera.ID, PermissionID: managePayments.ID, IsGranted: true})

	signedIn, token := signIn(t, h, "vera@example.com")

	var me userBody
	response := h.Do(http.MethodGet, "/authentication/me", nil, token)
	if response.Code != http.StatusOK {
		t.Fatalf("me: expected 200, got %d: %s", response.Code, response.Body)
	}
	response.JSON(t, &me)

	if !slices.Equal(signedIn.Roles, []string{"guide"}) {
		t.Errorf("expected the guide role on sign-in, got %v", signedIn.Roles)
	}
	for _, permission := range []string{"configure:guide-payments:self", "manage:payments"} {
		if !slices.Contains(signedIn.Permissions, permission) {
			t.Errorf("expected %s on sign-in, got %v", permission, signedIn.Permissions)
		}
	}
	slices.Sort(signedIn.Permissions)
	slices.Sort(me.Permissions)
	if !slices.Equal(signedIn.Permissions, me.Permissions) {
		t.Errorf("expected the permissions of sign-in and me alike, got %v and %v", signedIn.Permissions, me.Permissions)
	}
}
