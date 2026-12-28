package exam

import (
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Answer is a candidate's latest answer to one question. An empty answer
// (no choices, no value) means the candidate cleared it: unattempted.
type Answer struct {
	Number  int       `json:"number"`
	Choices []int     `json:"choices,omitempty"`
	Value   string    `json:"value,omitempty"`
	At      time.Time `json:"at"`      // when the server received it
	Changes int       `json:"changes"` // how many times it was saved
}

// Empty reports whether the answer is a cleared one.
func (a Answer) Empty() bool { return len(a.Choices) == 0 && strings.TrimSpace(a.Value) == "" }

// CheckAnswer refuses an answer that does not fit its question, so that what is
// stored is always something the scorer can read. A refusal goes back to the
// candidate as "not saved", never as a silent drop.
func CheckAnswer(q Question, choices []int, value string) ([]int, string, error) {
	switch q.Kind {
	case Numeric:
		if len(choices) > 0 {
			return nil, "", fmt.Errorf("question %d takes a typed number, not a choice", q.Number)
		}
		v := strings.TrimSpace(value)
		if v == "" {
			return nil, "", nil
		}
		if _, err := ParseDecimal(v); err != nil {
			return nil, "", err
		}
		return nil, v, nil
	default:
		if strings.TrimSpace(value) != "" {
			return nil, "", fmt.Errorf("question %d is answered by choosing an option", q.Number)
		}
		seen := map[int]bool{}
		var out []int
		for _, c := range choices {
			if c < 0 || c >= len(q.Options) {
				return nil, "", fmt.Errorf("question %d has no option %d", q.Number, c+1)
			}
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
		if q.Kind == Single && len(out) > 1 {
			return nil, "", fmt.Errorf("question %d takes one option only", q.Number)
		}
		sortInts(out)
		return out, "", nil
	}
}

// Outcome of one question.
const (
	Correct     = "correct"
	Wrong       = "wrong"
	Unattempted = "unattempted"
	Unreadable  = "unreadable" // a stored answer the scorer cannot read; scored nought and shown, never hidden
)

// QuestionResult is how one question was scored.
type QuestionResult struct {
	Number  int    `json:"number"`
	Section string `json:"section"`
	Outcome string `json:"outcome"`
	Awarded Marks  `json:"awarded"`
	Given   string `json:"given"`
	Key     string `json:"key"`
}

// SectionResult totals one section.
type SectionResult struct {
	Name        string `json:"name"`
	Awarded     Marks  `json:"awarded"`
	Max         Marks  `json:"max"`
	Correct     int    `json:"correct"`
	Wrong       int    `json:"wrong"`
	Unattempted int    `json:"unattempted"`
	Unreadable  int    `json:"unreadable"`
}

// Result is a candidate's objective score.
type Result struct {
	Sections  []SectionResult  `json:"sections"`
	Awarded   Marks            `json:"awarded"`
	Max       Marks            `json:"max"`
	Questions []QuestionResult `json:"questions"`
}

// Score marks a set of answers against a paper's current key. The rules, all
// stated in the console and the README:
//   - correct: the question's full marks;
//   - wrong: minus its penalty (nought if it has none);
//   - unattempted: nought — never a penalty;
//   - a multi-answer question is correct only on the exact set of correct
//     options; any other non-empty choice is wrong. There is no part marking;
//   - a numeric answer is correct when it is within the tolerance of the key,
//     inclusive, compared exactly as decimals.
//
// The total may be negative, and is reported as it is.
func Score(sections []Section, answers []Answer) Result {
	byNumber := map[int]Answer{}
	for _, a := range answers {
		byNumber[a.Number] = a
	}
	var out Result
	for _, s := range sections {
		sr := SectionResult{Name: s.Name}
		for _, q := range s.Questions {
			a, ok := byNumber[q.Number]
			qr := QuestionResult{Number: q.Number, Section: s.Name, Key: KeyText(q)}
			switch {
			case !ok || a.Empty():
				qr.Outcome = Unattempted
			default:
				qr.Given = givenText(q, a)
				right, err := isCorrect(q, a)
				switch {
				case err != nil:
					qr.Outcome = Unreadable
				case right:
					qr.Outcome, qr.Awarded = Correct, q.Marks
				default:
					qr.Outcome, qr.Awarded = Wrong, -q.Negative
				}
			}
			switch qr.Outcome {
			case Correct:
				sr.Correct++
			case Wrong:
				sr.Wrong++
			case Unattempted:
				sr.Unattempted++
			case Unreadable:
				sr.Unreadable++
			}
			sr.Awarded += qr.Awarded
			sr.Max += q.Marks
			out.Questions = append(out.Questions, qr)
		}
		out.Awarded += sr.Awarded
		out.Max += sr.Max
		out.Sections = append(out.Sections, sr)
	}
	return out
}

func isCorrect(q Question, a Answer) (bool, error) {
	if q.Kind == Numeric {
		got, err := ParseDecimal(a.Value)
		if err != nil {
			return false, err
		}
		key, err := ParseDecimal(q.NumKey)
		if err != nil {
			return false, err
		}
		tol := new(big.Rat)
		if q.Tolerance != "" {
			if tol, err = ParseDecimal(q.Tolerance); err != nil {
				return false, err
			}
		}
		diff := new(big.Rat).Sub(got, key)
		diff.Abs(diff)
		return diff.Cmp(tol) <= 0, nil
	}
	for _, c := range a.Choices {
		if c < 0 || c >= len(q.Options) {
			return false, fmt.Errorf("option %d out of range", c)
		}
	}
	if len(a.Choices) != len(q.Key) {
		return false, nil
	}
	want := map[int]bool{}
	for _, k := range q.Key {
		want[k] = true
	}
	for _, c := range a.Choices {
		if !want[c] {
			return false, nil
		}
	}
	return true, nil
}

func givenText(q Question, a Answer) string {
	if q.Kind == Numeric {
		return strings.TrimSpace(a.Value)
	}
	var parts []string
	for _, c := range a.Choices {
		parts = append(parts, string(rune('a'+c)))
	}
	return strings.Join(parts, ", ")
}
