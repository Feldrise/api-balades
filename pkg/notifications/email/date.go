package email

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var frenchWeekdays = [...]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"}

var frenchMonths = [...]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}

// Moment is a date told by the emails, in French and Paris time. It may be
// unknown, as the date of a ramble not set yet.
type Moment struct {
	at time.Time
}

// At is the moment of the date, unknown when nil.
func At(date *time.Time) Moment {
	if date == nil {
		return Moment{}
	}
	return Moment{at: InParis(*date)}
}

// Known tells whether the date is set.
func (m Moment) Known() bool { return !m.at.IsZero() }

// String is the moment as a title, such as « Samedi 23 janvier, 14h ».
func (m Moment) String() string {
	if !m.Known() {
		return "Date à confirmer"
	}
	day := m.Day()
	return strings.ToUpper(day[:1]) + day[1:] + ", " + m.hour()
}

// Day is « samedi 23 janvier ».
func (m Moment) Day() string {
	return frenchWeekdays[m.at.Weekday()] + " " + m.DayAndMonth()
}

// WeekdayAndDay is « samedi 23 ».
func (m Moment) WeekdayAndDay() string {
	return frenchWeekdays[m.at.Weekday()] + " " + dayNumber(m.at)
}

// DayAndMonth is « 23 janvier ».
func (m Moment) DayAndMonth() string {
	return dayNumber(m.at) + " " + frenchMonths[m.at.Month()-1]
}

// DayAndHour is « samedi 23 janvier à 14h ».
func (m Moment) DayAndHour() string {
	return m.Day() + " à " + m.hour()
}

// hour is « 14h », or « 14h30 ».
func (m Moment) hour() string {
	if m.at.Minute() == 0 {
		return fmt.Sprintf("%dh", m.at.Hour())
	}
	return fmt.Sprintf("%dh%02d", m.at.Hour(), m.at.Minute())
}

// SubjectOn is the subject telling the fact and the day it is about, such as
// « Balade annulée : samedi 23 janvier ».
func SubjectOn(fact string, moment Moment) string {
	if !moment.Known() {
		return fact
	}
	return fact + " : " + moment.Day()
}

// FormatDay formats the day of a date, in French and Paris time, such as
// « 15 juin 2030 ».
func FormatDay(date time.Time) string {
	local := InParis(date)
	return fmt.Sprintf("%s %s %d", dayNumber(local), frenchMonths[local.Month()-1], local.Year())
}

func dayNumber(date time.Time) string {
	if date.Day() == 1 {
		return "1er"
	}
	return strconv.Itoa(date.Day())
}

// InParis returns the date in Paris time, or in local time when the time zone
// database is missing.
func InParis(date time.Time) time.Time {
	if paris, err := time.LoadLocation("Europe/Paris"); err == nil {
		return date.In(paris)
	}
	return date.Local()
}

// FormatCents formats an amount in cents, without its cents when there are
// none: « 50 € », « 1 200 € », « 18,50 € ».
func FormatCents(amount int64) string {
	euros := groupThousands(strconv.FormatInt(amount/100, 10))
	if amount%100 == 0 {
		return euros + " €"
	}
	return fmt.Sprintf("%s,%02d €", euros, amount%100)
}

func groupThousands(digits string) string {
	var grouped strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteByte(' ')
		}
		grouped.WriteRune(digit)
	}
	return grouped.String()
}
