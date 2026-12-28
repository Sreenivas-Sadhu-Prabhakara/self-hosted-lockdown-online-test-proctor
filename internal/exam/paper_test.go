package exam

import (
	"encoding/json"
	"strings"
	"testing"
)

const goodPaper = `== Physics
marks 4 -1
1. A ball is dropped from rest. Its speed after 2 s, with g = 10 m/s², is
a) 5 m/s
b) 20 m/s *
c) 40 m/s
d) 10 m/s

2. Which are vectors? [multi]
a) velocity *
b) mass
c) force *

== Maths
marks 1 -0.25
3. Value of 22/7 to two places [numeric]
answer: 3.14 ± 0.005
4. Two plus two
a) 3
b) 4 *
`

func TestParseGoodPaper(t *testing.T) {
	s, errs := ParsePaper(goodPaper)
	if errs != nil {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(s) != 2 || len(s[0].Questions) != 2 || len(s[1].Questions) != 2 {
		t.Fatalf("wrong shape: %+v", s)
	}
	q1 := s[0].Questions[0]
	if q1.Kind != Single || len(q1.Options) != 4 || q1.Key[0] != 1 || q1.Marks != 400 || q1.Negative != 100 {
		t.Fatalf("q1 wrong: %+v", q1)
	}
	if q2 := s[0].Questions[1]; q2.Kind != Multi || len(q2.Key) != 2 || q2.Text != "Which are vectors?" {
		t.Fatalf("q2 wrong: %+v", q2)
	}
	q3 := s[1].Questions[0]
	if q3.Kind != Numeric || q3.NumKey != "3.14" || q3.Tolerance != "0.005" || q3.Negative != 25 {
		t.Fatalf("q3 wrong: %+v", q3)
	}
	if KeyText(q3) != "3.14 ± 0.005" || KeyText(q1) != "b" {
		t.Fatalf("key text: %q %q", KeyText(q3), KeyText(q1))
	}
}

// Mislead #3: a paper typed with a slip must be refused, with the line, never
// half-read into a paper that is missing a question or a key.
func TestParseRefusesEverySlip(t *testing.T) {
	cases := map[string]string{
		"no key":              "marks 1\n1. Q\na) x\nb) y\n",
		"two keys on single":  "marks 1\n1. Q\na) x *\nb) y *\n",
		"skipped number":      "marks 1\n1. Q\na) x *\nb) y\n3. Q\na) x *\nb) y\n",
		"repeated number":     "marks 1\n1. Q\na) x *\nb) y\n1. Q\na) x *\nb) y\n",
		"no marks":            "1. Q\na) x *\nb) y\n",
		"numeric no answer":   "marks 1\n1. Q [numeric]\n",
		"numeric with option": "marks 1\n1. Q [numeric]\na) x\nanswer: 3\n",
		"option order":        "marks 1\n1. Q\na) x *\nc) y\n",
		"one option":          "marks 1\n1. Q\na) x *\n",
		"positive penalty":    "marks 4 1\n1. Q\na) x *\nb) y\n",
		"third of a mark":     "marks 1 -0.333\n1. Q\na) x *\nb) y\n",
		"stray line":          "marks 1\nstray text\n1. Q\na) x *\nb) y\n",
		"answer on choice":    "marks 1\n1. Q\na) x *\nb) y\nanswer: 3\n",
		"comma decimal":       "marks 1\n1. Q [numeric]\nanswer: 9,8\n",
		"fraction key":        "marks 1\n1. Q [numeric]\nanswer: 1/3\n",
		"empty":               "  \n",
		"empty section":       "== A\n== B\nmarks 1\n1. Q\na) x *\nb) y\n",
	}
	for name, src := range cases {
		s, errs := ParsePaper(src)
		if len(errs) == 0 || s != nil {
			t.Errorf("%s: accepted, want refused (%+v)", name, s)
		}
	}
	_, errs := ParsePaper("marks 1\n1. Q\na) x\nb) y\n")
	if errs[0].Line != 2 || !strings.Contains(errs[0].Message, "put *") {
		t.Errorf("error should name line 2 and say how to fix: %+v", errs[0])
	}
}

func TestMarks(t *testing.T) {
	for in, want := range map[string]Marks{"4": 400, "-1": -100, "0.25": 25, "+2.5": 250, "-0.5": -50, "0": 0} {
		got, err := ParseMarks(in)
		if err != nil || got != want {
			t.Errorf("ParseMarks(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"0.333", "abc", "1e2", "", "1,5"} {
		if _, err := ParseMarks(bad); err == nil {
			t.Errorf("ParseMarks(%q) accepted", bad)
		}
	}
	if s := Marks(-25 * 4).String(); s != "-1" {
		t.Errorf("four quarter penalties = %s, want -1", s)
	}
	for m, want := range map[Marks]string{350: "3.5", 25: "0.25", -350: "-3.5", 0: "0", 1205: "12.05"} {
		if m.String() != want {
			t.Errorf("%d prints %q, want %q", m, m.String(), want)
		}
	}
	b, _ := json.Marshal(Marks(-25))
	if string(b) != `"-0.25"` {
		t.Errorf("marks JSON = %s, want a decimal string", b)
	}
	var back Marks
	if err := json.Unmarshal(b, &back); err != nil || back != -25 {
		t.Errorf("round trip: %v %v", back, err)
	}
}

// Mislead #5: the key must never reach the candidate's page.
func TestCandidateViewCarriesNoKey(t *testing.T) {
	s, _ := ParsePaper(goodPaper)
	raw, _ := json.Marshal(ForCandidate(s))
	for _, leak := range []string{`"key"`, `"numKey"`, `"tolerance"`, "3.14", "*"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("candidate view contains %s: %s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), "Two plus two") {
		t.Error("candidate view lost the question text")
	}
}

func TestParseKeyCorrection(t *testing.T) {
	s, _ := ParsePaper(goodPaper)
	q1, q2, q3 := s[0].Questions[0], s[0].Questions[1], s[1].Questions[0]
	if q, err := ParseKey(q1, "(c)"); err != nil || q.Key[0] != 2 {
		t.Errorf("single: %v %v", q.Key, err)
	}
	if _, err := ParseKey(q1, "a, c"); err == nil {
		t.Error("two options accepted for a single-answer question")
	}
	if _, err := ParseKey(q1, "e"); err == nil {
		t.Error("option e accepted for a four-option question")
	}
	if q, err := ParseKey(q2, "c,a"); err != nil || KeyText(q) != "a, c" {
		t.Errorf("multi: %v %v", KeyText(q), err)
	}
	if q, err := ParseKey(q3, "3.1416 +/- 0.01"); err != nil || q.NumKey != "3.1416" || q.Tolerance != "0.01" {
		t.Errorf("numeric: %+v %v", q, err)
	}
	if q1.Key[0] != 1 {
		t.Error("ParseKey changed the original question")
	}
	// Review: "," left a [multi] question with no correct option, so every attempt scored the penalty.
	for _, raw := range []string{",", " , ", "()"} {
		if _, err := ParseKey(q2, raw); err == nil {
			t.Errorf("the key %q was accepted", raw)
		}
	}
}
