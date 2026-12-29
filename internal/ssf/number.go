// Package ssf is the booking and usage ledger of one DTI Shared Service
// Facility: the members who use it, the machines in it, the slots they book,
// the sessions they run, the fees they owe and pay, and the periodic roll-up
// of utilization, beneficiaries and fee collection.
//
// Money is an int64 count of centavos. Output quantities are an int64 count of
// thousandths of the unit. No float ever touches either.
package ssf

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	plainDigits   = regexp.MustCompile(`^[0-9]+$`)
	intlGrouping  = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)
	indiaGrouping = regexp.MustCompile(`^[0-9]{1,2}(,[0-9]{2})*,[0-9]{3}$`)
)

// parseFixed reads a non-negative decimal typed by a person into an integer
// count of 10^-places units. A comma is accepted only as a well-formed
// thousands separator (100,000 or 1,00,000); a decimal comma or a misplaced
// group is refused, because "80,50" read as 8,050 is a wrong fee.
func parseFixed(raw string, places int, what string) (int64, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "₱")
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "PHP"), "P"))
	if s == "" {
		return 0, fmt.Errorf("no %s was typed", what)
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%q: a %s cannot be negative; record a correction instead", raw, what)
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if strings.Contains(frac, ".") {
		return 0, fmt.Errorf("%q has more than one decimal point", raw)
	}
	if strings.Contains(whole, ",") {
		if !intlGrouping.MatchString(whole) && !indiaGrouping.MatchString(whole) {
			return 0, fmt.Errorf("%q: a comma is accepted only as a thousands separator (1,250 or 1,25,000); write a decimal with a point, e.g. 80.50", raw)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	if whole == "" && hasPoint {
		whole = "0"
	}
	if !plainDigits.MatchString(whole) {
		return 0, fmt.Errorf("%q is not a number", raw)
	}
	if hasPoint {
		if !plainDigits.MatchString(frac) {
			return 0, fmt.Errorf("%q is not a number", raw)
		}
		if len(frac) > places {
			return 0, fmt.Errorf("%q has %d digits after the point; a %s takes at most %d", raw, len(frac), what, places)
		}
	}
	if len(strings.TrimLeft(whole, "0")) > 12 {
		return 0, fmt.Errorf("%q is too large to be a %s", raw, what)
	}
	for len(frac) < places {
		frac += "0"
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", raw)
	}
	var f int64
	if places > 0 {
		f, _ = strconv.ParseInt(frac, 10, 64)
	}
	scale := int64(1)
	for i := 0; i < places; i++ {
		scale *= 10
	}
	return w*scale + f, nil
}

// ParsePesos reads an amount in pesos ("1,250.50", "₱80", "80.5") into centavos.
func ParsePesos(raw string) (int64, error) { return parseFixed(raw, 2, "peso amount") }

// ParseQty reads an output quantity ("12", "3.5", "1,200") into thousandths.
func ParseQty(raw string) (int64, error) { return parseFixed(raw, 3, "quantity") }

// Pesos prints centavos as ₱1,250.50 (international grouping, as used in the
// Philippines).
func Pesos(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s₱%s.%02d", sign, group(strconv.FormatInt(c/100, 10)), c%100)
}

// Qty prints thousandths with as few decimals as it needs: 12, 3.5, 0.125.
func Qty(t int64) string {
	whole := group(strconv.FormatInt(t/1000, 10))
	frac := strings.TrimRight(fmt.Sprintf("%03d", t%1000), "0")
	if frac == "" {
		return whole
	}
	return whole + "." + frac
}

func group(digits string) string {
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

// FeeAtRate is the fee for minutes of use at a rate per hour, in centavos,
// rounded to the nearest centavo with halves rounded up. It also says whether
// rounding changed the amount, so a fee that rounds to nothing is never shown
// as "no fee" without the reason.
func FeeAtRate(ratePerHour int64, minutes int) (fee int64, rounded bool) {
	exact := ratePerHour * int64(minutes) // in centavo-minutes; divide by 60
	fee = (exact + 30) / 60
	return fee, exact%60 != 0
}

// Hours prints minutes as hours and minutes: 1h 30m, 45m, 0m.
func Hours(m int) string {
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	if m%60 == 0 {
		return fmt.Sprintf("%dh", m/60)
	}
	return fmt.Sprintf("%dh %02dm", m/60, m%60)
}

// Percent prints a share in tenths of a per cent from integer parts, rounded
// half up: 1 of 3 is "33.3%". A zero whole is "n/a", never 0%.
func Percent(part, whole int64) string {
	if whole <= 0 {
		return "n/a"
	}
	tenths := (part*1000*2 + whole) / (whole * 2)
	return fmt.Sprintf("%d.%d%%", tenths/10, tenths%10)
}
