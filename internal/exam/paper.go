package exam

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Kind is the type of an objective question.
type Kind string

const (
	// Single has exactly one correct option.
	Single Kind = "single"
	// Multi has one or more correct options and scores only on the exact set.
	Multi Kind = "multi"
	// Numeric takes a typed decimal answer, correct within a tolerance.
	Numeric Kind = "numeric"
)

// Question is one objective question, with its key. It is never sent to a
// candidate: CandidateQuestion is the shape that is.
type Question struct {
	Number    int      `json:"number"`
	Kind      Kind     `json:"kind"`
	Text      string   `json:"text"`
	Options   []string `json:"options,omitempty"`
	Key       []int    `json:"key,omitempty"`       // option indices, 0 = (a), for single and multi
	NumKey    string   `json:"numKey,omitempty"`    // exact decimal, for numeric
	Tolerance string   `json:"tolerance,omitempty"` // exact decimal, for numeric; "0" when exact
	Marks     Marks    `json:"marks"`               // awarded when correct
	Negative  Marks    `json:"negative"`            // deducted when wrong, stored as a positive amount
	Line      int      `json:"line"`                // where it starts in the source, for error messages
}

// Section is a named group of questions, scored and reported separately.
type Section struct {
	Name      string     `json:"name"`
	Questions []Question `json:"questions"`
}

// LineError is one problem in a paper's source, tied to the line it is on.
type LineError struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func (e LineError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Message) }

// MaxOptions is the most options a question may have: (a) to (h).
const MaxOptions = 8

var (
	sectionLine  = regexp.MustCompile(`^==\s*(.+?)\s*$`)
	marksLine    = regexp.MustCompile(`(?i)^marks\s+(\S+)(?:\s+(\S+))?\s*$`)
	questionLine = regexp.MustCompile(`^(\d{1,3})[.)]\s+(.+)$`)
	optionLine   = regexp.MustCompile(`^([a-hA-H])[).]\s+(.+)$`)
	answerLine   = regexp.MustCompile(`(?i)^answer\s*:\s*(.+)$`)
	kindTag      = regexp.MustCompile(`(?i)\s*\[(multi|numeric)\]\s*$`)
	toleranceSep = regexp.MustCompile(`\s*(?:±|\+/-|\+-|(?i:tol))\s*`)
)

// ParsePaper reads a paper written in the plain format the console explains:
//
//	== Physics
//	marks 4 -1
//	1. Question text, which may run on to the next lines
//	a) first option
//	b) the correct option *
//	2. A question with several right answers [multi]
//	...
//	3. A typed-number question [numeric]
//	answer: 9.81 ± 0.05
//
// It returns every problem it finds, each with its line number, and never a
// half-read paper: a paper with any error has no sections. Silently skipping a
// line it did not understand would drop a question or a key without a word.
func ParsePaper(source string) ([]Section, []LineError) {
	var (
		sections []Section
		errs     []LineError
		cur      *Question
		marks    Marks
		negative Marks
		marksSet bool
		expected = 1
	)
	addErr := func(line int, format string, args ...any) {
		errs = append(errs, LineError{Line: line, Message: fmt.Sprintf(format, args...)})
	}
	finish := func() {
		if cur == nil {
			return
		}
		for _, e := range validateQuestion(*cur) {
			addErr(cur.Line, "question %d: %s", cur.Number, e)
		}
		s := &sections[len(sections)-1]
		s.Questions = append(s.Questions, *cur)
		cur = nil
	}

	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	for i, raw := range lines {
		n := i + 1
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := sectionLine.FindStringSubmatch(line); m != nil {
			finish()
			sections = append(sections, Section{Name: m[1]})
			continue
		}
		if m := marksLine.FindStringSubmatch(line); m != nil {
			finish()
			pos, err := ParseMarks(m[1])
			if err != nil {
				addErr(n, "%v", err)
				continue
			}
			if pos <= 0 {
				addErr(n, "marks for a correct answer must be more than nought")
				continue
			}
			neg := Marks(0)
			if m[2] != "" {
				neg, err = ParseMarks(m[2])
				if err != nil {
					addErr(n, "%v", err)
					continue
				}
				if neg > 0 {
					addErr(n, "the penalty %q must be written as a negative number or 0, like -1", m[2])
					continue
				}
			}
			marks, negative, marksSet = pos, -neg, true
			continue
		}
		if m := questionLine.FindStringSubmatch(line); m != nil {
			finish()
			typed, _ := strconv.Atoi(m[1])
			if typed != expected {
				addErr(n, "question numbered %d where %d was expected: a question is missing, repeated or misnumbered (number questions 1, 2, 3 … straight through the paper)", typed, expected)
			}
			if len(sections) == 0 {
				sections = append(sections, Section{Name: "Questions"})
			}
			if !marksSet {
				addErr(n, "no marks set before this question: add a line like \"marks 4 -1\" above it")
			}
			text := m[2]
			kind := Single
			if t := kindTag.FindStringSubmatch(text); t != nil {
				kind = Kind(strings.ToLower(t[1]))
				text = strings.TrimSpace(kindTag.ReplaceAllString(text, ""))
			}
			cur = &Question{Number: expected, Kind: kind, Text: text, Marks: marks, Negative: negative, Line: n}
			expected++
			continue
		}
		if cur == nil {
			addErr(n, "this line is not inside a question: start a question with a number, like \"1. What is …\"")
			continue
		}
		if m := optionLine.FindStringSubmatch(line); m != nil {
			if cur.Kind == Numeric {
				addErr(n, "question %d is [numeric] and takes a typed answer, so it cannot have option (%s)", cur.Number, strings.ToLower(m[1]))
				continue
			}
			letter := strings.ToLower(m[1])
			want := string(rune('a' + len(cur.Options)))
			if letter != want {
				addErr(n, "option (%s) where (%s) was expected: options run a, b, c … in order", letter, want)
			}
			text := strings.TrimSpace(m[2])
			if strings.HasSuffix(text, "*") {
				text = strings.TrimSpace(strings.TrimSuffix(text, "*"))
				cur.Key = append(cur.Key, len(cur.Options))
			}
			cur.Options = append(cur.Options, text)
			continue
		}
		if m := answerLine.FindStringSubmatch(line); m != nil {
			if cur.Kind != Numeric {
				addErr(n, "an \"answer:\" line belongs to a [numeric] question; mark the right option of a choice question with * instead")
				continue
			}
			if cur.NumKey != "" {
				addErr(n, "question %d already has an answer line", cur.Number)
				continue
			}
			key, tol, err := parseNumericKey(m[1])
			if err != nil {
				addErr(n, "%v", err)
				continue
			}
			cur.NumKey, cur.Tolerance = key, tol
			continue
		}
		// Anything else continues the last thing written.
		if len(cur.Options) > 0 {
			cur.Options[len(cur.Options)-1] += " " + line
		} else {
			cur.Text += "\n" + line
		}
	}
	finish()

	count := 0
	for _, s := range sections {
		if len(s.Questions) == 0 {
			addErr(0, "section %q has no questions", s.Name)
		}
		count += len(s.Questions)
	}
	if count == 0 && len(errs) == 0 {
		addErr(0, "the paper has no questions")
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return sections, nil
}

func validateQuestion(q Question) []string {
	var out []string
	switch q.Kind {
	case Single, Multi:
		if len(q.Options) < 2 {
			out = append(out, fmt.Sprintf("has %d option(s); a choice question needs at least two", len(q.Options)))
		}
		if len(q.Options) > MaxOptions {
			out = append(out, fmt.Sprintf("has %d options; the most is %d", len(q.Options), MaxOptions))
		}
		switch {
		case len(q.Key) == 0:
			out = append(out, "no option is marked correct: put * at the end of the right option")
		case q.Kind == Single && len(q.Key) > 1:
			out = append(out, fmt.Sprintf("%d options are marked correct: mark one, or tag the question [multi] if several are right", len(q.Key)))
		}
	case Numeric:
		if len(q.Options) > 0 {
			out = append(out, "a [numeric] question takes a typed answer and cannot have options")
		}
		if q.NumKey == "" {
			out = append(out, "has no \"answer:\" line")
		}
	}
	if strings.TrimSpace(q.Text) == "" {
		out = append(out, "has no question text")
	}
	return out
}

// parseNumericKey reads "9.81", "9.81 ± 0.05", "9.81 +/- 0.05" or "9.81 tol 0.05".
func parseNumericKey(raw string) (key, tolerance string, err error) {
	parts := toleranceSep.Split(strings.TrimSpace(raw), 2)
	k, err := ParseDecimal(parts[0])
	if err != nil {
		return "", "", err
	}
	tolerance = "0"
	if len(parts) == 2 {
		t, err := ParseDecimal(parts[1])
		if err != nil {
			return "", "", fmt.Errorf("tolerance: %w", err)
		}
		if t.Sign() < 0 {
			return "", "", fmt.Errorf("the tolerance %q cannot be negative", parts[1])
		}
		tolerance = t.FloatString(9)
	}
	return trimDecimal(k.FloatString(9)), trimDecimal(tolerance), nil
}

func trimDecimal(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		return "0"
	}
	return s
}

// ParseKey reads a corrected key for question q in the form the console asks
// for: "b" for a single-answer question, "a, c" for a multi-answer one, and
// "9.81 ± 0.05" for a numeric one. It returns q with the new key in place.
func ParseKey(q Question, raw string) (Question, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return q, fmt.Errorf("the new key is empty")
	}
	if q.Kind == Numeric {
		k, t, err := parseNumericKey(raw)
		if err != nil {
			return q, err
		}
		q.NumKey, q.Tolerance = k, t
		return q, nil
	}
	seen := map[int]bool{}
	var key []int
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' }) {
		p := strings.ToLower(strings.Trim(part, "()"))
		if len(p) != 1 || p[0] < 'a' || int(p[0]-'a') >= len(q.Options) {
			return q, fmt.Errorf("%q is not one of this question's options (a to %c)", part, 'a'+len(q.Options)-1)
		}
		i := int(p[0] - 'a')
		if !seen[i] {
			seen[i] = true
			key = append(key, i)
		}
	}
	if len(key) == 0 {
		return q, fmt.Errorf("give at least one option letter, like b or a, c")
	}
	if q.Kind == Single && len(key) != 1 {
		return q, fmt.Errorf("question %d takes exactly one correct option, and %d were given", q.Number, len(key))
	}
	sortInts(key)
	q.Key = key
	return q, nil
}

// KeyText prints a question's key the way ParseKey reads it.
func KeyText(q Question) string {
	if q.Kind == Numeric {
		if q.Tolerance == "" || q.Tolerance == "0" {
			return q.NumKey
		}
		return q.NumKey + " ± " + q.Tolerance
	}
	var parts []string
	for _, i := range q.Key {
		parts = append(parts, string(rune('a'+i)))
	}
	return strings.Join(parts, ", ")
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// CandidateQuestion is everything a candidate is shown about a question, and
// nothing else. It has no key field at all, so no change to Question can leak
// the key into the candidate's page by accident.
type CandidateQuestion struct {
	Number   int      `json:"number"`
	Section  string   `json:"section"`
	Kind     Kind     `json:"kind"`
	Text     string   `json:"text"`
	Options  []string `json:"options,omitempty"`
	Marks    Marks    `json:"marks"`
	Negative Marks    `json:"negative"`
}

// ForCandidate strips the keys from a paper.
func ForCandidate(sections []Section) []CandidateQuestion {
	var out []CandidateQuestion
	for _, s := range sections {
		for _, q := range s.Questions {
			out = append(out, CandidateQuestion{
				Number: q.Number, Section: s.Name, Kind: q.Kind, Text: q.Text,
				Options: append([]string(nil), q.Options...), Marks: q.Marks, Negative: q.Negative,
			})
		}
	}
	return out
}

// FindQuestion returns a pointer to question number n, or nil.
func FindQuestion(sections []Section, n int) *Question {
	for si := range sections {
		for qi := range sections[si].Questions {
			if sections[si].Questions[qi].Number == n {
				return &sections[si].Questions[qi]
			}
		}
	}
	return nil
}
