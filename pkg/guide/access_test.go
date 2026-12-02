package guide_test

import (
	"fmt"
	"net/http"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

type accessCase struct {
	name  string
	token string
	code  int
}

func TestOnlyAnAdminAllowedToCreateUsersCreatesAGuide(t *testing.T) {
	h := testharness.New(t)
	h.CreateGuide(h.CreateUser("vera@example.com", "guide"))

	for i, c := range []accessCase{
		{"anonymous visitor", "", http.StatusUnauthorized},
		{"user who booked once", h.Login("bob@example.com"), http.StatusForbidden},
		{"guide", h.Login("vera@example.com"), http.StatusForbidden},
		{"admin", h.Token(h.CreateUser("admin@example.com", "admin")), http.StatusCreated},
		{"staff allowed to create users", h.Token(h.CreateUserWithPermissions("staff@example.com", "create:user")), http.StatusCreated},
	} {
		response := h.Do(http.MethodPost, "/guides", map[string]any{
			"first_name": "Nouveau",
			"last_name":  "Guide",
			"email":      fmt.Sprintf("new-guide-%d@example.com", i),
		}, c.token)
		if response.Code != c.code {
			t.Errorf("%s: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}
	}
}

func TestOnlyTheGuideHerselfOrAnAdminUpdatesTheGuideProfile(t *testing.T) {
	h := testharness.New(t)
	vera := h.CreateGuide(h.CreateUser("vera@example.com", "guide"))
	h.CreateGuide(h.CreateUser("val@example.com", "guide"))

	for i, c := range []accessCase{
		{"anonymous visitor", "", http.StatusUnauthorized},
		{"user who booked once", h.Login("bob@example.com"), http.StatusForbidden},
		{"another guide", h.Login("val@example.com"), http.StatusForbidden},
		{"the guide herself", h.Login("vera@example.com"), http.StatusOK},
		{"admin", h.Token(h.CreateUser("admin@example.com", "admin")), http.StatusOK},
		{"staff allowed to update users", h.Token(h.CreateUserWithPermissions("staff@example.com", "update:user")), http.StatusOK},
	} {
		bio := fmt.Sprintf("Bio %d", i)
		response := h.Do(http.MethodPut, fmt.Sprintf("/guides/%d", vera.ID), map[string]any{"bio": bio}, c.token)
		if response.Code != c.code {
			t.Errorf("%s: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}

		var got struct {
			Bio *string `json:"bio"`
		}
		h.Do(http.MethodGet, fmt.Sprintf("/guides/%d", vera.ID), nil, "").JSON(t, &got)
		changed := got.Bio != nil && *got.Bio == bio
		if want := c.code == http.StatusOK; changed != want {
			t.Errorf("%s: expected the bio changed=%v, got %v", c.name, want, changed)
		}
	}
}

func TestOnlyAnAdminAllowedToDeleteUsersDeletesAGuide(t *testing.T) {
	h := testharness.New(t)
	h.CreateGuide(h.CreateUser("val@example.com", "guide"))

	for i, c := range []accessCase{
		{"anonymous visitor", "", http.StatusUnauthorized},
		{"user who booked once", h.Login("bob@example.com"), http.StatusForbidden},
		{"a guide", h.Login("val@example.com"), http.StatusForbidden},
		{"admin", h.Token(h.CreateUser("admin@example.com", "admin")), http.StatusNoContent},
		{"staff allowed to delete users", h.Token(h.CreateUserWithPermissions("staff@example.com", "delete:user")), http.StatusNoContent},
	} {
		guide := h.CreateGuide(h.CreateUser(fmt.Sprintf("deleted-%d@example.com", i)))
		response := h.Do(http.MethodDelete, fmt.Sprintf("/guides/%d", guide.ID), nil, c.token)
		if response.Code != c.code {
			t.Errorf("%s: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}

		read := h.Do(http.MethodGet, fmt.Sprintf("/guides/%d", guide.ID), nil, "")
		if deleted := read.Code == http.StatusNotFound; deleted != (c.code == http.StatusNoContent) {
			t.Errorf("%s: expected the guide deleted=%v, got %d", c.name, c.code == http.StatusNoContent, read.Code)
		}
	}
}
