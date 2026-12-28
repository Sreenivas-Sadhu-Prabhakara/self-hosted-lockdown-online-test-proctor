package exam

import "testing"

func paper(t *testing.T) []Section {
	t.Helper()
	s, errs := ParsePaper(goodPaper)
	if errs != nil {
		t.Fatal(errs)
	}
	return s
}

// Mislead #3: unattempted questions cost nothing; wrong ones cost exactly the
// penalty, in exact hundredths.
func TestScoreHandWorked(t *testing.T) {
	s := paper(t)
	// Q1 right (+4), Q2 partly right (wrong: -1), Q3 3.145 is inside 3.14 ± 0.005 (+1), Q4 left blank (0).
	r := Score(s, []Answer{
		{Number: 1, Choices: []int{1}},
		{Number: 2, Choices: []int{0}},
		{Number: 3, Value: "3.145"},
		{Number: 4},
	})
	if r.Awarded != 400 { // 4 - 1 + 1 + 0
		t.Fatalf("total %s, want 4", r.Awarded)
	}
	if r.Max != 1000 { // 4 + 4 + 1 + 1
		t.Fatalf("max %s, want 10", r.Max)
	}
	ph, ma := r.Sections[0], r.Sections[1]
	if ph.Awarded != 300 || ph.Correct != 1 || ph.Wrong != 1 || ma.Awarded != 100 || ma.Unattempted != 1 {
		t.Fatalf("sections wrong: %+v", r.Sections)
	}
}

func TestScoreNegativeTotalAndQuarterMarks(t *testing.T) {
	s, _ := ParsePaper("marks 1 -0.25\n1. a\na) x *\nb) y\n2. b\na) x *\nb) y\n3. c\na) x *\nb) y\n4. d\na) x *\nb) y\n")
	wrong := []Answer{{Number: 1, Choices: []int{1}}, {Number: 2, Choices: []int{1}}, {Number: 3, Choices: []int{1}}, {Number: 4, Choices: []int{1}}}
	if r := Score(s, wrong); r.Awarded != -100 {
		t.Fatalf("four quarter penalties = %s, want exactly -1", r.Awarded)
	}
	if r := Score(s, nil); r.Awarded != 0 || r.Sections[0].Unattempted != 4 {
		t.Fatalf("no answers should score 0 with 4 unattempted: %+v", r)
	}
}

func TestMultiIsExactSet(t *testing.T) {
	s := paper(t)
	for name, c := range map[string]struct {
		choices []int
		want    string
	}{
		"exact":       {[]int{0, 2}, Correct},
		"subset":      {[]int{2}, Wrong},
		"superset":    {[]int{0, 1, 2}, Wrong},
		"cleared":     {nil, Unattempted},
		"wrong only":  {[]int{1}, Wrong},
		"other order": {[]int{2, 0}, Correct},
	} {
		r := Score(s, []Answer{{Number: 2, Choices: c.choices}})
		if got := r.Questions[1].Outcome; got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestNumericToleranceIsInclusiveAndExact(t *testing.T) {
	s, _ := ParsePaper("marks 2\n1. g [numeric]\nanswer: 9.81 ± 0.05\n2. exact [numeric]\nanswer: 0.3\n")
	for v, want := range map[string]string{"9.76": Correct, "9.86": Correct, "9.75": Wrong, "9.861": Wrong, "9.81": Correct, "-9.81": Wrong} {
		if got := Score(s, []Answer{{Number: 1, Value: v}}).Questions[0].Outcome; got != want {
			t.Errorf("%s: %s, want %s", v, got, want)
		}
	}
	// 0.1 + 0.2 is not 0.3 in binary floating point; here 0.30 must equal 0.3 exactly.
	if got := Score(s, []Answer{{Number: 2, Value: "0.30"}}).Questions[1].Outcome; got != Correct {
		t.Errorf("0.30 vs key 0.3: %s", got)
	}
}

// Trap 11: a stored answer the scorer cannot read is shown as unreadable, not
// quietly scored as wrong or as blank.
func TestUnreadableAnswerIsVisible(t *testing.T) {
	s := paper(t)
	r := Score(s, []Answer{{Number: 3, Value: "abc"}, {Number: 1, Choices: []int{9}}})
	if r.Questions[2].Outcome != Unreadable || r.Questions[0].Outcome != Unreadable || r.Sections[1].Unreadable != 1 {
		t.Fatalf("unreadable answers hidden: %+v", r.Questions)
	}
}

func TestCheckAnswer(t *testing.T) {
	s := paper(t)
	q1, q2, q3 := s[0].Questions[0], s[0].Questions[1], s[1].Questions[0]
	if _, _, err := CheckAnswer(q1, []int{0, 1}, ""); err == nil {
		t.Error("two choices accepted for single")
	}
	if _, _, err := CheckAnswer(q1, []int{4}, ""); err == nil {
		t.Error("option out of range accepted")
	}
	if c, _, err := CheckAnswer(q2, []int{2, 0, 2}, ""); err != nil || len(c) != 2 || c[0] != 0 {
		t.Errorf("multi not normalised: %v %v", c, err)
	}
	if _, _, err := CheckAnswer(q3, nil, "3,14"); err == nil {
		t.Error("comma decimal accepted")
	}
	if _, v, err := CheckAnswer(q3, nil, " 3.14 "); err != nil || v != "3.14" {
		t.Errorf("numeric: %q %v", v, err)
	}
	if c, v, err := CheckAnswer(q3, nil, ""); err != nil || c != nil || v != "" {
		t.Error("clearing a numeric answer should be allowed")
	}
}
