// Package exam holds the rules of the test engine with no web, file or clock
// code in it: how a paper is written down, how an answer is scored, and how a
// candidate's event log is read into an integrity report. Everything here is a
// pure function of its inputs, so every rule can be tested on a fixture.
package exam

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Marks is an amount of marks in hundredths: 4 marks is 400, a quarter-mark
// penalty is 25. Integer hundredths make "−0.25 four times is −1" exact, where
// a binary float would drift.
type Marks int64

var marksPattern = regexp.MustCompile(`^([+-]?)(\d{1,4})(?:\.(\d{1,2}))?$`)

// ParseMarks reads "4", "-1", "0.25" or "+2.5". More than two decimal places
// is refused rather than rounded: a teacher who typed 0.333 meant a third, and
// no hundredths value is a third.
func ParseMarks(raw string) (Marks, error) {
	s := strings.TrimSpace(raw)
	m := marksPattern.FindStringSubmatch(s)
	if m == nil {
		if strings.Count(s, ".") == 1 && len(s[strings.Index(s, ".")+1:]) > 2 {
			return 0, fmt.Errorf("%q has more than two decimal places: marks are kept in hundredths, so write 0.33 or 0.25, not 0.333", raw)
		}
		return 0, fmt.Errorf("%q is not a number of marks like 4, -1 or 0.25", raw)
	}
	whole, _ := strconv.ParseInt(m[2], 10, 64)
	frac := int64(0)
	if m[3] != "" {
		frac, _ = strconv.ParseInt(m[3], 10, 64)
		if len(m[3]) == 1 {
			frac *= 10
		}
	}
	v := Marks(whole*100 + frac)
	if m[1] == "-" {
		v = -v
	}
	return v, nil
}

// String prints marks with no trailing zeros: 400 → "4", 25 → "0.25", -350 → "-3.5".
func (m Marks) String() string {
	sign := ""
	v := int64(m)
	if v < 0 {
		sign, v = "-", -v
	}
	whole, frac := v/100, v%100
	switch {
	case frac == 0:
		return fmt.Sprintf("%s%d", sign, whole)
	case frac%10 == 0:
		return fmt.Sprintf("%s%d.%d", sign, whole, frac/10)
	default:
		return fmt.Sprintf("%s%d.%02d", sign, whole, frac)
	}
}

// MarshalJSON writes marks as the decimal string a person reads, never as a
// float, so the interface cannot introduce rounding of its own.
func (m Marks) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(m.String())), nil }

// UnmarshalJSON reads what MarshalJSON wrote.
func (m *Marks) UnmarshalJSON(b []byte) error {
	s, err := strconv.Unquote(string(b))
	if err != nil {
		return fmt.Errorf("marks must be a quoted decimal string: %w", err)
	}
	v, err := ParseMarks(s)
	if err != nil {
		return err
	}
	*m = v
	return nil
}

// decimalPattern is the only shape a numeric answer or key may take. big.Rat
// would also accept "1/3" and "1e5"; a candidate who types those has not typed
// a decimal answer, and silently accepting them would score something the
// teacher never asked for.
var decimalPattern = regexp.MustCompile(`^-?\d{1,12}(\.\d{1,9})?$`)

// ParseDecimal reads a plain decimal exactly. A comma is refused with a
// message, because in much of the world "9,8" is 9.8 and in the rest it is 98.
func ParseDecimal(raw string) (*big.Rat, error) {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, ",") {
		return nil, fmt.Errorf("%q contains a comma: use a point for decimals, like 9.8, and no thousands separators", raw)
	}
	if !decimalPattern.MatchString(s) {
		return nil, fmt.Errorf("%q is not a plain decimal number like 9.81 or -3", raw)
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("%q is not a number", raw)
	}
	return r, nil
}
