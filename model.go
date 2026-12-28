package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sreenivas-sadhu-prabhakara/self-hosted-lockdown-online-test-proctor/internal/exam"
)

// AnswerGrace is how long after the deadline an answer is still accepted. It
// covers the network: an answer clicked in the last second can arrive a moment
// late. It is a fixed few seconds, not a setting, so it cannot become extra
// time.
const AnswerGrace = 10 * time.Second

// MaxSnapshotBytes caps one webcam image. The page sends small JPEGs.
const MaxSnapshotBytes = 300 << 10

// Data is everything the tool keeps, in one file.
type Data struct {
	Version    int      `json:"version"`
	ProctorKey string   `json:"proctorKey"`
	Papers     []*Paper `json:"papers"`
}

// Paper is one test: its questions and keys, its timing, its proctoring
// settings and its candidates. It locks when the first candidate starts.
type Paper struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	Minutes       int            `json:"minutes"`
	Source        string         `json:"source"`
	Sections      []exam.Section `json:"sections"`
	Rules         exam.Rules     `json:"rules"`
	CameraSeconds int            `json:"cameraSeconds"` // 0 = no webcam snapshots
	Fullscreen    bool           `json:"fullscreen"`
	Open          bool           `json:"open"` // accepting new starts
	CreatedAt     time.Time      `json:"createdAt"`
	LockedAt      time.Time      `json:"lockedAt,omitempty"`
	Corrections   []Correction   `json:"corrections"`
	Candidates    []*Candidate   `json:"candidates"`
}

// Locked reports whether a candidate has started, after which the questions,
// timing and rules cannot change.
func (p *Paper) Locked() bool { return !p.LockedAt.IsZero() }

// Correction is one answer-key change made after the paper locked. The list is
// append-only: a correction is never edited or removed, and a later one for
// the same question simply follows it.
type Correction struct {
	At      time.Time     `json:"at"`
	Number  int           `json:"number"`
	Old     string        `json:"old"`
	New     string        `json:"new"`
	Reason  string        `json:"reason"`
	Changed []ScoreChange `json:"changed"`
}

// ScoreChange is one candidate whose total a key correction moves.
type ScoreChange struct {
	Roll string     `json:"roll"`
	Name string     `json:"name"`
	Old  exam.Marks `json:"old"`
	New  exam.Marks `json:"new"`
}

// Candidate is one person entered for one paper.
type Candidate struct {
	ID      string    `json:"id"`
	Roll    string    `json:"roll"`
	Name    string    `json:"name"`
	Code    string    `json:"code"`
	AddedAt time.Time `json:"addedAt"`
	Session *Session  `json:"session,omitempty"`
	Reviews []Review  `json:"reviews"`
}

// Session is a candidate's sitting. The start and deadline are the server's
// clock and nobody else's.
type Session struct {
	Token       string        `json:"token"`
	Browser     string        `json:"browser"`
	StartedAt   time.Time     `json:"startedAt"`
	Deadline    time.Time     `json:"deadline"`
	SubmittedAt time.Time     `json:"submittedAt,omitempty"`
	LastContact time.Time     `json:"lastContact"`
	Answers     []exam.Answer `json:"answers"`
	Events      []exam.Event  `json:"events"`
	Snapshots   int           `json:"snapshots"`
}

// End is when the sitting stopped counting: submitted, or out of time.
func (s *Session) End() time.Time {
	if !s.SubmittedAt.IsZero() && s.SubmittedAt.Before(s.Deadline) {
		return s.SubmittedAt
	}
	return s.Deadline
}

// Status words.
const (
	NotStarted = "not started"
	InProgress = "in progress"
	Submitted  = "submitted"
	TimeOver   = "time over, not submitted"
)

// Status of a candidate's session at now.
func (c *Candidate) Status(now time.Time) string {
	s := c.Session
	switch {
	case s == nil:
		return NotStarted
	case !s.SubmittedAt.IsZero() && !s.SubmittedAt.After(s.Deadline.Add(AnswerGrace)):
		return Submitted
	case !now.Before(s.Deadline) || !s.SubmittedAt.IsZero():
		return TimeOver
	default:
		return InProgress
	}
}

// Review is one person's decision on a session. Reviews are append-only: a
// later review follows an earlier one and both stay on the report.
type Review struct {
	At       time.Time `json:"at"`
	Decision string    `json:"decision"`
	Note     string    `json:"note"`
	By       string    `json:"by"`
}

// Review decisions. Neither is a finding of cheating or of innocence: each
// records what a person concluded after looking.
var Decisions = map[string]string{
	"no-concern": "reviewed: no concern",
	"concern":    "reviewed: concern",
}

// statusError is a refusal the person can act on; its status picks the HTTP
// code at the edge, and its message is shown as it is.
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return e.msg }

func notFoundf(format string, args ...any) error {
	return &statusError{status: 404, msg: fmt.Sprintf(format, args...)}
}

func conflictf(format string, args ...any) error {
	return &statusError{status: 409, msg: fmt.Sprintf(format, args...)}
}

// isConflict reports whether err is a 409 refusal.
func isConflict(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.status == 409
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return hex.EncodeToString(b)
}

// codeAlphabet has no 0/O, 1/I/L: an access code is read off paper.
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newCode() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

// normalCode lets "abcd efgh", "ABCD-EFGH" and "abcdefgh" all match.
func normalCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// normalKey compares names and roll numbers with case, spaces and punctuation
// removed, so "ROLL 07" and "roll-07" are seen as one.
func normalKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Paper returns the paper with id.
func (d *Data) Paper(id string) (*Paper, error) {
	for _, p := range d.Papers {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, notFoundf("no paper %q", id)
}

// Candidate returns a paper's candidate by id.
func (p *Paper) Candidate(id string) (*Candidate, error) {
	for _, c := range p.Candidates {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, notFoundf("no candidate %q on this paper", id)
}

// PaperInput is what the console sends to create or change a paper.
type PaperInput struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Minutes       int        `json:"minutes"`
	Source        string     `json:"source"`
	Rules         exam.Rules `json:"rules"`
	CameraSeconds int        `json:"cameraSeconds"`
	Fullscreen    bool       `json:"fullscreen"`
}

// PaperErrors carries a paper's line-by-line problems back to the console.
type PaperErrors struct{ Lines []exam.LineError }

func (e *PaperErrors) Error() string {
	return fmt.Sprintf("the paper has %d problem(s); nothing was saved", len(e.Lines))
}

// SavePaper creates a paper or changes one that has not locked.
func (d *Data) SavePaper(in PaperInput, now time.Time) (*Paper, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, errors.New("give the paper a title")
	}
	if in.Minutes < 1 || in.Minutes > 600 {
		return nil, errors.New("the time allowed must be between 1 and 600 minutes")
	}
	if in.CameraSeconds != 0 && (in.CameraSeconds < 20 || in.CameraSeconds > 600) {
		return nil, errors.New("webcam snapshots are taken every 20 to 600 seconds, or switched off with 0")
	}
	if err := in.Rules.Validate(); err != nil {
		return nil, err
	}
	sections, lineErrs := exam.ParsePaper(in.Source)
	if lineErrs != nil {
		return nil, &PaperErrors{Lines: lineErrs}
	}
	var p *Paper
	if in.ID == "" {
		p = &Paper{ID: randomHex(6), CreatedAt: now, Corrections: []Correction{}, Candidates: []*Candidate{}}
		d.Papers = append(d.Papers, p)
	} else {
		var err error
		if p, err = d.Paper(in.ID); err != nil {
			return nil, err
		}
		if p.Locked() {
			return nil, conflictf("a candidate started this paper at %s, so its questions, timing and rules are fixed; correct a wrong key with a key correction", p.LockedAt.Format("2 Jan 15:04"))
		}
	}
	p.Title, p.Minutes, p.Source, p.Sections = title, in.Minutes, in.Source, sections
	p.Rules, p.CameraSeconds, p.Fullscreen = in.Rules, in.CameraSeconds, in.Fullscreen
	return p, nil
}

// AddResult reports what an add-candidates request did.
type AddResult struct {
	Added    int      `json:"added"`
	Refused  []string `json:"refused"`
	LookLike []string `json:"lookLike"`
}

// AddCandidates reads "roll, name" lines (a tab works as well as a comma).
// A roll number that matches one already on the paper — ignoring case, spaces
// and punctuation — is refused, never added twice; a repeated name is added
// but reported, because two students can share a name.
func (p *Paper) AddCandidates(text string, codeInUse func(string) bool, now time.Time) AddResult {
	res := AddResult{Refused: []string{}, LookLike: []string{}}
	rolls, names := map[string]string{}, map[string]string{}
	for _, c := range p.Candidates {
		rolls[normalKey(c.Roll)] = c.Roll
		names[normalKey(c.Name)] = c.Roll
	}
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		sep := strings.IndexAny(line, ",\t")
		if sep < 0 {
			res.Refused = append(res.Refused, fmt.Sprintf("line %d %q: write the roll number, a comma, then the name", i+1, line))
			continue
		}
		roll, name := strings.TrimSpace(line[:sep]), strings.TrimSpace(line[sep+1:])
		if normalKey(roll) == "" || normalKey(name) == "" {
			res.Refused = append(res.Refused, fmt.Sprintf("line %d %q: both a roll number and a name are needed", i+1, line))
			continue
		}
		if have, ok := rolls[normalKey(roll)]; ok {
			res.Refused = append(res.Refused, fmt.Sprintf("line %d: roll %q is already on this paper as %q", i+1, roll, have))
			continue
		}
		if have, ok := names[normalKey(name)]; ok {
			res.LookLike = append(res.LookLike, fmt.Sprintf("%q (roll %s) has the same name as roll %s — added; check they are two people", name, roll, have))
		}
		code := newCode()
		for codeInUse(normalCode(code)) {
			code = newCode()
		}
		c := &Candidate{ID: randomHex(6), Roll: roll, Name: name, Code: code, AddedAt: now, Reviews: []Review{}}
		p.Candidates = append(p.Candidates, c)
		rolls[normalKey(roll)], names[normalKey(name)] = roll, roll
		res.Added++
	}
	return res
}

// CodeInUse reports whether a normalised access code is on any paper.
func (d *Data) CodeInUse(code string) bool {
	_, _, err := d.ByCode(code)
	return err == nil
}

// ByCode finds a candidate by access code, typed however.
func (d *Data) ByCode(code string) (*Paper, *Candidate, error) {
	n := normalCode(code)
	if n == "" {
		return nil, nil, notFoundf("type the access code on your slip")
	}
	for _, p := range d.Papers {
		for _, c := range p.Candidates {
			if normalCode(c.Code) == n {
				return p, c, nil
			}
		}
	}
	return nil, nil, notFoundf("that access code is not on any paper; check it against your slip")
}

// ByToken finds a session by its token.
func (d *Data) ByToken(token string) (*Paper, *Candidate, error) {
	if token != "" {
		for _, p := range d.Papers {
			for _, c := range p.Candidates {
				if c.Session != nil && c.Session.Token == token {
					return p, c, nil
				}
			}
		}
	}
	return nil, nil, notFoundf("this session is not recognised; reload the page and enter your access code")
}

func (s *Session) log(kind, detail string, now time.Time) {
	s.Events = append(s.Events, exam.Event{Seq: len(s.Events) + 1, Kind: kind, ServerAt: now, Detail: detail})
}

// contact notes that the page was heard from, and writes down any silence
// before it that was long enough to matter — capped at the session's end, so
// a page heard from after time is up does not stretch the gap.
func (s *Session) contact(now time.Time) {
	end := s.End()
	upTo := now
	if upTo.After(end) {
		upTo = end
	}
	if !s.LastContact.IsZero() && upTo.After(s.LastContact) {
		if gap := upTo.Sub(s.LastContact); gap >= exam.GapRecordSeconds*time.Second {
			s.Events = append(s.Events, exam.Event{Seq: len(s.Events) + 1, Kind: exam.EvGap, ServerAt: upTo, Detail: fmt.Sprintf("%d", int(gap/time.Second))})
		}
	}
	if now.After(s.LastContact) {
		s.LastContact = now
	}
}

// Start begins or resumes a sitting for the holder of an access code in one
// browser. A second browser is refused and the refusal is written into the
// session's own log, where the report will show it. With peek, nothing starts:
// the candidate is shown what the paper records before the clock runs.
func (d *Data) Start(code, browser string, peek bool, now time.Time) (*Paper, *Candidate, error) {
	browser = strings.TrimSpace(browser)
	if len(browser) < 16 || len(browser) > 128 {
		return nil, nil, errors.New("this browser did not send its identifier; allow the page to use local storage and reload")
	}
	p, c, err := d.ByCode(code)
	if err != nil {
		return nil, nil, err
	}
	if s := c.Session; s != nil {
		if peek && (s.Browser == "" || s.Browser == browser) {
			return p, c, nil
		}
		if s.Browser == "" { // released by the proctor: the next browser takes it
			s.Browser = browser
			s.log(exam.EvResume, "in a new browser, after the proctor's release", now)
			s.contact(now)
			return p, c, nil
		}
		if s.Browser != browser {
			s.log(exam.EvSecondBrowser, "", now)
			return nil, nil, conflictf("this access code is already in use in another browser. If your computer failed, ask the proctor to release your session — your saved answers and remaining time are kept")
		}
		s.log(exam.EvResume, "", now)
		s.contact(now)
		return p, c, nil
	}
	if !p.Open {
		return nil, nil, conflictf("%q is not open for starting yet; wait for the proctor", p.Title)
	}
	if peek {
		return p, c, nil
	}
	if !p.Locked() {
		p.LockedAt = now
	}
	c.Session = &Session{
		Token: randomHex(16), Browser: browser, StartedAt: now,
		Deadline: now.Add(time.Duration(p.Minutes) * time.Minute), LastContact: now,
		Answers: []exam.Answer{}, Events: []exam.Event{},
	}
	c.Session.log(exam.EvStart, fmt.Sprintf("%d minutes allowed", p.Minutes), now)
	return p, c, nil
}

// SaveAnswer stores the latest answer to one question, refusing — and logging —
// anything after time or after submitting.
func (p *Paper) SaveAnswer(c *Candidate, number int, choices []int, value string, now time.Time) (exam.Answer, error) {
	s := c.Session
	s.contact(now)
	if !s.SubmittedAt.IsZero() || now.After(s.Deadline.Add(AnswerGrace)) {
		s.log(exam.EvLateAnswer, fmt.Sprintf("question %d", number), now)
		return exam.Answer{}, conflictf("time is up for this paper, so this answer was not saved")
	}
	q := exam.FindQuestion(p.Sections, number)
	if q == nil {
		return exam.Answer{}, notFoundf("there is no question %d", number)
	}
	ch, v, err := exam.CheckAnswer(*q, choices, value)
	if err != nil {
		return exam.Answer{}, err
	}
	for i := range s.Answers {
		if s.Answers[i].Number == number {
			s.Answers[i].Choices, s.Answers[i].Value, s.Answers[i].At = ch, v, now
			s.Answers[i].Changes++
			return s.Answers[i], nil
		}
	}
	a := exam.Answer{Number: number, Choices: ch, Value: v, At: now, Changes: 1}
	s.Answers = append(s.Answers, a)
	return a, nil
}

// ClientEvent is one event as the page sends it.
type ClientEvent struct {
	Kind   string `json:"kind"`
	At     int64  `json:"at"` // the page's clock, milliseconds since 1970
	Page   string `json:"page"`
	Detail string `json:"detail"`
}

// MaxEventsPerPost bounds one batch from the page.
const MaxEventsPerPost = 200

// RecordEvents appends the page's events to the log. sentAt is the page's clock
// when it sent the batch: each event is placed at the server's receipt time
// minus (sentAt − its own time), so a candidate clock that is wrong, or is
// changed during the test, does not move or shrink anything. Unknown kinds are
// refused as a whole batch, so a page that sends rubbish is noticed rather
// than half-recorded.
func (s *Session) RecordEvents(in []ClientEvent, sentAt int64, now time.Time) error {
	if len(in) > MaxEventsPerPost {
		return fmt.Errorf("too many events in one batch (%d; the most is %d)", len(in), MaxEventsPerPost)
	}
	for _, e := range in {
		if _, ok := exam.ClientKinds[e.Kind]; !ok {
			return fmt.Errorf("%q is not an event this tool records", e.Kind)
		}
		if len(e.Page) == 0 || len(e.Page) > 64 || len(e.Detail) > 200 {
			return errors.New("an event's page id or detail is missing or too long")
		}
	}
	s.contact(now)
	for _, e := range in {
		ev := exam.Event{Seq: len(s.Events) + 1, Kind: e.Kind, Page: e.Page, ServerAt: now, Detail: e.Detail}
		if e.At > 0 {
			ev.ClientAt = time.UnixMilli(e.At).UTC()
			held := time.Duration(0)
			if sentAt >= e.At {
				held = time.Duration(sentAt-e.At) * time.Millisecond
			}
			ev.At = now.Add(-held)
			if floor := s.StartedAt.Add(-time.Minute); ev.At.Before(floor) {
				ev.At = floor
			}
		}
		s.Events = append(s.Events, ev)
	}
	return nil
}

// Submit ends a sitting at the candidate's request.
func (s *Session) Submit(now time.Time) {
	s.contact(now)
	if !s.SubmittedAt.IsZero() {
		return
	}
	s.SubmittedAt = now
	detail := ""
	if now.After(s.Deadline) {
		detail = "after the deadline; answers after the deadline were not accepted"
	}
	s.log(exam.EvSubmit, detail, now)
}

// Release lets a sitting continue in a different browser, for a candidate
// whose computer failed. The release is written into the log.
func (c *Candidate) Release(by string, now time.Time) error {
	if c.Session == nil {
		return conflictf("%s has not started, so there is nothing to release", c.Name)
	}
	c.Session.Browser = ""
	// A new token, so the old browser cannot keep answering beside the new one.
	c.Session.Token = randomHex(16)
	c.Session.log(exam.EvReleased, "by "+by, now)
	return nil
}

// AddReview appends a person's decision on a session.
func (c *Candidate) AddReview(decision, note, by string, now time.Time) error {
	if _, ok := Decisions[decision]; !ok {
		return fmt.Errorf("%q is not a review decision", decision)
	}
	note, by = strings.TrimSpace(note), strings.TrimSpace(by)
	if note == "" || by == "" {
		return errors.New("a review needs the reviewer's name and a note of what was looked at")
	}
	if c.Session == nil {
		return conflictf("%s has not sat the paper", c.Name)
	}
	c.Reviews = append(c.Reviews, Review{At: now, Decision: decision, Note: note, By: by})
	return nil
}

// CorrectKey previews or applies a change to one question's key. The preview
// lists every candidate whose total moves; applying writes the same list into
// the correction, so the record shows what the change did when it was made.
func (p *Paper) CorrectKey(number int, newKey, reason string, apply bool, now time.Time) (Correction, error) {
	if !p.Locked() {
		return Correction{}, conflictf("nobody has started this paper yet, so edit the paper itself instead")
	}
	q := exam.FindQuestion(p.Sections, number)
	if q == nil {
		return Correction{}, notFoundf("there is no question %d", number)
	}
	fixed, err := exam.ParseKey(*q, newKey)
	if err != nil {
		return Correction{}, err
	}
	if exam.KeyText(fixed) == exam.KeyText(*q) {
		return Correction{}, fmt.Errorf("question %d's key is already %s", number, exam.KeyText(*q))
	}
	reason = strings.TrimSpace(reason)
	if apply && reason == "" {
		return Correction{}, errors.New("say why the key is being changed; the reason stays on every report")
	}
	before := *q
	corr := Correction{At: now, Number: number, Old: exam.KeyText(before), New: exam.KeyText(fixed), Reason: reason, Changed: []ScoreChange{}}
	for _, c := range p.Candidates {
		if c.Session == nil {
			continue
		}
		old := exam.Score(p.Sections, c.Session.Answers).Awarded
		*q = fixed
		nw := exam.Score(p.Sections, c.Session.Answers).Awarded
		*q = before
		if old != nw {
			corr.Changed = append(corr.Changed, ScoreChange{Roll: c.Roll, Name: c.Name, Old: old, New: nw})
		}
	}
	if apply {
		*q = fixed
		p.Corrections = append(p.Corrections, corr)
	}
	return corr, nil
}
