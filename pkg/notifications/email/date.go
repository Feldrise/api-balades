package email

import (
	"fmt"
	"strings"
	"time"
)

var frenchWeekdays = [...]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"}

var frenchMonths = [...]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}

// FormatDate formats a date for the emails, in French and Paris time, such as
// « samedi 15 juin 2030 à 11h00 ».
func FormatDate(date *time.Time) string {
	if date == nil {
		return "Date à confirmer"
	}

	local := date.Local()
	if paris, err := time.LoadLocation("Europe/Paris"); err == nil {
		local = date.In(paris)
	}

	return fmt.Sprintf("%s %d %s %d à %dh%02d",
		frenchWeekdays[local.Weekday()], local.Day(), frenchMonths[local.Month()-1], local.Year(), local.Hour(), local.Minute())
}

// FormatDay formats the day of a date for the emails, in French and Paris
// time, such as « 15 juin 2030 ».
func FormatDay(date time.Time) string {
	local := InParis(date)
	return fmt.Sprintf("%d %s %d", local.Day(), frenchMonths[local.Month()-1], local.Year())
}

// InParis returns the date in Paris time, or in local time when the time zone
// database is missing.
func InParis(date time.Time) time.Time {
	if paris, err := time.LoadLocation("Europe/Paris"); err == nil {
		return date.In(paris)
	}
	return date.Local()
}

// FormatCents formats an amount in cents, such as « 18,50 € ».
func FormatCents(amount int64) string {
	return strings.Replace(fmt.Sprintf("%.2f €", float64(amount)/100), ".", ",", 1)
}
