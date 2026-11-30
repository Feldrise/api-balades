package guide

import (
	"strings"

	"feldrise.com/balade/database/dbmodel"
)

// canConfigurePayments tells whether user may rewrite the Stripe credentials
// of guide: staff allowed to configure guide payments or to manage payments,
// or the guide herself when allowed to configure her own payments.
func canConfigurePayments(user *dbmodel.User, guide *dbmodel.Guide) bool {
	if user.HasPermission("configure:guide-payments") || user.HasPermission("manage:payments") {
		return true
	}

	return user.HasPermission("configure:guide-payments:self") && guide.UserID != nil && *guide.UserID == user.ID
}

// canUpdateProfile tells whether user may update the profile of guide: staff
// allowed to update users, or the guide herself when allowed to update
// herself.
func canUpdateProfile(user *dbmodel.User, guide *dbmodel.Guide) bool {
	if user.HasPermission("update:user") {
		return true
	}

	return user.HasPermission("update:user:self") && guide.UserID != nil && *guide.UserID == user.ID
}

// profileFields are the guide fields the profile updates may change. The
// payment configuration goes through the payment-config routes and the user
// account through link-user, both guarded by a permission.
var profileFields = map[string]bool{
	"firstname":             true,
	"lastname":              true,
	"email":                 true,
	"phone":                 true,
	"bio":                   true,
	"experience":            true,
	"specialties":           true,
	"languages":             true,
	"certificationlevel":    true,
	"isactive":              true,
	"emergencycontactname":  true,
	"emergencycontactphone": true,
}

// profileChanges keeps the changes to profile fields only. Keys are compared
// the way helper.ApplyChanges matches them to the struct fields: ignoring
// case and underscores.
func profileChanges(changes map[string]interface{}) map[string]interface{} {
	kept := make(map[string]interface{}, len(changes))
	for key, value := range changes {
		if profileFields[strings.ToLower(strings.ReplaceAll(key, "_", ""))] {
			kept[key] = value
		}
	}
	return kept
}
