package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/self-hosted-lockdown-online-test-proctor/internal/exam"
)

const maxBodyBytes = 1 << 20 // 1 MiB: a long paper's text is well inside this

// Server is the JSON API and the two pages: the proctor console at / and the
// candidate's test page at /take/. Every /api/p/ call needs the proctor key in
// the X-Proctor-Key header; every /api/t/ call except start needs the
// session token in X-Session. Both are headers, never cookies, so another
// site open in the same browser cannot make a request on anyone's behalf.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time
	tls   bool
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS, tls bool) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now, tls: tls}
	s.mux.Handle("GET /", http.FileServerFS(ui))

	s.mux.HandleFunc("GET /api/p/overview", s.proctor(s.handleOverview))
	s.mux.HandleFunc("GET /api/p/paper", s.proctor(s.handlePaper))
	s.mux.HandleFunc("POST /api/p/paper", s.proctor(s.handleSavePaper))
	s.mux.HandleFunc("POST /api/p/open", s.proctor(s.handleOpen))
	s.mux.HandleFunc("POST /api/p/candidates", s.proctor(s.handleAddCandidates))
	s.mux.HandleFunc("POST /api/p/key", s.proctor(s.handleCorrectKey))
	s.mux.HandleFunc("POST /api/p/release", s.proctor(s.handleRelease))
	s.mux.HandleFunc("POST /api/p/review", s.proctor(s.handleReview))
	s.mux.HandleFunc("POST /api/p/snapshots/delete", s.proctor(s.handleDeleteSnapshots))
	s.mux.HandleFunc("GET /api/p/report", s.proctor(s.handleReport))
	s.mux.HandleFunc("GET /api/p/snapshot", s.proctor(s.handleGetSnapshot))
	s.mux.HandleFunc("GET /api/p/results.csv", s.proctor(s.handleResultsCSV))

	s.mux.HandleFunc("POST /api/t/start", s.handleStart)
	s.mux.HandleFunc("POST /api/t/answer", s.candidate(s.handleAnswer))
	s.mux.HandleFunc("POST /api/t/events", s.candidate(s.handleEvents))
	s.mux.HandleFunc("POST /api/t/snapshot", s.candidate(s.handleSnapshot))
	s.mux.HandleFunc("POST /api/t/submit", s.candidate(s.handleSubmit))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) proctor(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var key string
		s.store.Read(func(d *Data) { key = d.ProctorKey })
		got := r.Header.Get("X-Proctor-Key")
		if subtle.ConstantTimeCompare([]byte(got), []byte(key)) != 1 {
			writeError(w, http.StatusUnauthorized, errors.New("the proctor key is missing or wrong: use the one printed when the tool started"))
			return
		}
		next(w, r)
	}
}

type candidateHandler func(w http.ResponseWriter, r *http.Request, token string)

func (s *Server) candidate(next candidateHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { next(w, r, r.Header.Get("X-Session")) }
}

// ---------- proctor reads ----------

type paperBrief struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Minutes       int        `json:"minutes"`
	Open          bool       `json:"open"`
	Locked        bool       `json:"locked"`
	LockedAt      time.Time  `json:"lockedAt,omitempty"`
	CameraSeconds int        `json:"cameraSeconds"`
	Fullscreen    bool       `json:"fullscreen"`
	Rules         exam.Rules `json:"rules"`
	Questions     int        `json:"questions"`
	MaxMarks      exam.Marks `json:"maxMarks"`
	Candidates    int        `json:"candidates"`
	Started       int        `json:"started"`
}

func brief(p *Paper) paperBrief {
	b := paperBrief{ID: p.ID, Title: p.Title, Minutes: p.Minutes, Open: p.Open, Locked: p.Locked(), LockedAt: p.LockedAt,
		CameraSeconds: p.CameraSeconds, Fullscreen: p.Fullscreen, Rules: p.Rules, Candidates: len(p.Candidates)}
	for _, sec := range p.Sections {
		for _, q := range sec.Questions {
			b.Questions++
			b.MaxMarks += q.Marks
		}
	}
	for _, c := range p.Candidates {
		if c.Session != nil {
			b.Started++
		}
	}
	return b
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	out := struct {
		DataFile  string       `json:"dataFile"`
		TLS       bool         `json:"tls"`
		Now       time.Time    `json:"now"`
		Defaults  exam.Rules   `json:"defaults"`
		MinGap    int          `json:"minGap"`
		Heartbeat int          `json:"heartbeat"`
		Papers    []paperBrief `json:"papers"`
	}{DataFile: s.store.Path(), TLS: s.tls, Now: s.now(), Defaults: exam.DefaultRules(), MinGap: exam.MinGapSeconds, Heartbeat: exam.HeartbeatSeconds, Papers: []paperBrief{}}
	s.store.Read(func(d *Data) {
		for _, p := range d.Papers {
			out.Papers = append(out.Papers, brief(p))
		}
	})
	writeJSON(w, http.StatusOK, out)
}

type candidateRow struct {
	ID        string     `json:"id"`
	Roll      string     `json:"roll"`
	Name      string     `json:"name"`
	Code      string     `json:"code"`
	Status    string     `json:"status"`
	StartedAt time.Time  `json:"startedAt,omitempty"`
	Remaining int        `json:"remaining"` // seconds, while in progress
	LastHeard int        `json:"lastHeard"` // seconds since the page was last heard from, while in progress
	Answered  int        `json:"answered"`
	Score     exam.Marks `json:"score"`
	Flags     []string   `json:"flags"`
	Review    string     `json:"review"`
	Released  bool       `json:"released"`
}

func facts(p *Paper, s *Session, now time.Time) exam.Facts {
	end, running := s.End(), false
	if s.SubmittedAt.IsZero() && now.Before(s.Deadline) {
		end, running = now, true
	}
	return exam.Facts{Start: s.StartedAt, End: end, Running: running, LastContact: s.LastContact, CameraInterval: p.CameraSeconds, FullscreenAsked: p.Fullscreen}
}

func row(p *Paper, c *Candidate, now time.Time) candidateRow {
	r := candidateRow{ID: c.ID, Roll: c.Roll, Name: c.Name, Code: c.Code, Status: c.Status(now), Flags: []string{}}
	if len(c.Reviews) > 0 {
		r.Review = Decisions[c.Reviews[len(c.Reviews)-1].Decision]
	}
	s := c.Session
	if s == nil {
		return r
	}
	r.StartedAt, r.Released = s.StartedAt, s.Browser == ""
	if r.Status == InProgress {
		r.Remaining = int(s.Deadline.Sub(now) / time.Second)
		r.LastHeard = int(now.Sub(s.LastContact) / time.Second)
	}
	for _, a := range s.Answers {
		if !a.Empty() {
			r.Answered++
		}
	}
	r.Score = exam.Score(p.Sections, s.Answers).Awarded
	for _, f := range exam.Analyse(s.Events, facts(p, s, now), p.Rules).Flags {
		r.Flags = append(r.Flags, f.Rule)
	}
	return r
}

func (s *Server) handlePaper(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	now := s.now()
	var out struct {
		Brief       paperBrief     `json:"brief"`
		Source      string         `json:"source"`
		Sections    []exam.Section `json:"sections"`
		Corrections []Correction   `json:"corrections"`
		Candidates  []candidateRow `json:"candidates"`
		Now         time.Time      `json:"now"`
	}
	var err error
	s.store.Read(func(d *Data) {
		var p *Paper
		if p, err = d.Paper(id); err != nil {
			return
		}
		out.Brief, out.Source, out.Sections, out.Corrections, out.Now = brief(p), p.Source, p.Sections, p.Corrections, now
		out.Candidates = []candidateRow{}
		for _, c := range p.Candidates {
			out.Candidates = append(out.Candidates, row(p, c, now))
		}
	})
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type labelledEvent struct {
	exam.Event
	Label  string    `json:"label"`
	Source string    `json:"source"` // "page" or "server"
	At     time.Time `json:"at"`
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	now := s.now()
	var out struct {
		Paper       paperBrief        `json:"paper"`
		Roll        string            `json:"roll"`
		Name        string            `json:"name"`
		Status      string            `json:"status"`
		StartedAt   time.Time         `json:"startedAt,omitempty"`
		Deadline    time.Time         `json:"deadline,omitempty"`
		SubmittedAt time.Time         `json:"submittedAt,omitempty"`
		Result      *exam.Result      `json:"result"`
		Integrity   *exam.Integrity   `json:"integrity"`
		Events      []labelledEvent   `json:"events"`
		Reviews     []Review          `json:"reviews"`
		Corrections []Correction      `json:"corrections"`
		Snapshots   []int             `json:"snapshots"`
		Decisions   map[string]string `json:"decisions"`
		Now         time.Time         `json:"now"`
	}
	var err error
	var paperID, candID string
	s.store.Read(func(d *Data) {
		var p *Paper
		var c *Candidate
		if p, err = d.Paper(q.Get("paper")); err != nil {
			return
		}
		if c, err = p.Candidate(q.Get("candidate")); err != nil {
			return
		}
		paperID, candID = p.ID, c.ID
		out.Paper, out.Roll, out.Name, out.Status, out.Now = brief(p), c.Roll, c.Name, c.Status(now), now
		out.Reviews, out.Corrections, out.Decisions = c.Reviews, p.Corrections, Decisions
		out.Events, out.Snapshots = []labelledEvent{}, []int{}
		if c.Session == nil {
			return
		}
		ss := c.Session
		out.StartedAt, out.Deadline, out.SubmittedAt = ss.StartedAt, ss.Deadline, ss.SubmittedAt
		res := exam.Score(p.Sections, ss.Answers)
		in := exam.Analyse(ss.Events, facts(p, ss, now), p.Rules)
		out.Result, out.Integrity = &res, &in
		for _, e := range ss.Events {
			le := labelledEvent{Event: e, Source: "server", At: e.ServerAt, Label: exam.ServerKinds[e.Kind]}
			if l, ok := exam.ClientKinds[e.Kind]; ok {
				le.Source, le.Label = "page", l
				if !e.ClientAt.IsZero() {
					le.At = e.ClientAt
				}
			}
			out.Events = append(out.Events, le)
		}
	})
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	if entries, e := os.ReadDir(s.store.snapshotDir(paperID, candID)); e == nil {
		for _, en := range entries {
			if n, e := strconv.Atoi(strings.TrimSuffix(en.Name(), ".jpg")); e == nil {
				out.Snapshots = append(out.Snapshots, n)
			}
		}
		sort.Ints(out.Snapshots)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetSnapshot(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, err := strconv.Atoi(q.Get("n"))
	if err != nil || n < 1 {
		writeError(w, http.StatusBadRequest, errors.New("no snapshot number"))
		return
	}
	var path string
	s.store.Read(func(d *Data) {
		p, e := d.Paper(q.Get("paper"))
		if e != nil {
			err = e
			return
		}
		c, e := p.Candidate(q.Get("candidate"))
		if e != nil {
			err = e
			return
		}
		path = s.store.snapshotPath(p.ID, c.ID, n)
	})
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	img, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("that snapshot is not on disk (deleted, or never received)"))
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(img)
}

// csvText guards a text cell against being run as a formula when the file is
// opened in a spreadsheet. Numbers are written as they are.
func csvText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (s *Server) handleResultsCSV(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	var buf bytes.Buffer
	var err error
	s.store.Read(func(d *Data) {
		var p *Paper
		if p, err = d.Paper(r.URL.Query().Get("paper")); err != nil {
			return
		}
		cw := csv.NewWriter(&buf)
		head := []string{"roll", "name", "status", "started", "ended"}
		for _, sec := range p.Sections {
			head = append(head, "section: "+csvText(sec.Name))
		}
		head = append(head, "total", "out of", "flags", "flag rules", "latest review", "reviewed by", "key corrections applied")
		cw.Write(head)
		for _, c := range p.Candidates {
			line := []string{csvText(c.Roll), csvText(c.Name), c.Status(now), "", ""}
			res := exam.Score(p.Sections, nil)
			var rules []string
			if ss := c.Session; ss != nil {
				line[3] = ss.StartedAt.Local().Format("2006-01-02 15:04:05")
				if line[2] != InProgress {
					line[4] = ss.End().Local().Format("2006-01-02 15:04:05")
				}
				res = exam.Score(p.Sections, ss.Answers)
				for _, f := range exam.Analyse(ss.Events, facts(p, ss, now), p.Rules).Flags {
					rules = append(rules, f.Rule)
				}
			}
			for _, sr := range res.Sections {
				if c.Session == nil {
					line = append(line, "")
				} else {
					line = append(line, sr.Awarded.String())
				}
			}
			total := ""
			if c.Session != nil {
				total = res.Awarded.String()
			}
			review, by := "", ""
			if len(c.Reviews) > 0 {
				last := c.Reviews[len(c.Reviews)-1]
				review, by = Decisions[last.Decision], csvText(last.By)
			}
			line = append(line, total, res.Max.String(), strconv.Itoa(len(rules)), csvText(strings.Join(rules, "; ")), review, by, strconv.Itoa(len(p.Corrections)))
			cw.Write(line)
		}
		cw.Flush()
	})
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="results.csv"`)
	w.Write(buf.Bytes())
}

// ---------- proctor writes ----------

func (s *Server) handleSavePaper(w http.ResponseWriter, r *http.Request) {
	var in PaperInput
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var id string
	err := s.store.Write(func(d *Data) error {
		p, err := d.SavePaper(in, s.now())
		if err == nil {
			id = p.ID
		}
		return err
	})
	var pe *PaperErrors
	if errors.As(err, &pe) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": pe.Error(), "lines": pe.Lines})
		return
	}
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (s *Server) handleOpen(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paper string `json:"paper"`
		Open  bool   `json:"open"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	err := s.store.Write(func(d *Data) error {
		p, err := d.Paper(in.Paper)
		if err != nil {
			return err
		}
		if in.Open && len(p.Candidates) == 0 {
			return conflictf("add candidates before opening the paper")
		}
		p.Open = in.Open
		return nil
	})
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"open": in.Open})
}

func (s *Server) handleAddCandidates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paper string `json:"paper"`
		Lines string `json:"lines"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var res AddResult
	err := s.store.Write(func(d *Data) error {
		p, err := d.Paper(in.Paper)
		if err != nil {
			return err
		}
		res = p.AddCandidates(in.Lines, d.CodeInUse, s.now())
		return nil
	})
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCorrectKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paper  string `json:"paper"`
		Number int    `json:"number"`
		Key    string `json:"key"`
		Reason string `json:"reason"`
		Apply  bool   `json:"apply"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out Correction
	run := func(d *Data) error {
		p, err := d.Paper(in.Paper)
		if err != nil {
			return err
		}
		out, err = p.CorrectKey(in.Number, in.Key, in.Reason, in.Apply, s.now())
		return err
	}
	var err error
	if in.Apply {
		err = s.store.Write(run)
	} else {
		// A preview changes nothing; it runs on a throwaway copy.
		s.store.Read(func(d *Data) {
			raw, _ := json.Marshal(d)
			cp := &Data{}
			if e := json.Unmarshal(raw, cp); e != nil {
				err = e
				return
			}
			err = run(cp)
		})
	}
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type candidateRef struct {
	Paper     string `json:"paper"`
	Candidate string `json:"candidate"`
}

func (s *Server) withCandidate(w http.ResponseWriter, ref candidateRef, fn func(p *Paper, c *Candidate) error) bool {
	err := s.store.Write(func(d *Data) error {
		p, err := d.Paper(ref.Paper)
		if err != nil {
			return err
		}
		c, err := p.Candidate(ref.Candidate)
		if err != nil {
			return err
		}
		return fn(p, c)
	})
	if err != nil {
		writeError(w, statusFor(err), err)
		return false
	}
	return true
}

func (s *Server) handleRelease(w http.ResponseWriter, r *http.Request) {
	var in candidateRef
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if s.withCandidate(w, in, func(p *Paper, c *Candidate) error { return c.Release("the proctor", s.now()) }) {
		writeJSON(w, http.StatusOK, map[string]bool{"released": true})
	}
}

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		candidateRef
		Decision string `json:"decision"`
		Note     string `json:"note"`
		By       string `json:"by"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if s.withCandidate(w, in.candidateRef, func(p *Paper, c *Candidate) error {
		if len(in.Note) > 2000 || len(in.By) > 100 {
			return errors.New("the note or reviewer name is too long")
		}
		return c.AddReview(in.Decision, in.Note, in.By, s.now())
	}) {
		writeJSON(w, http.StatusOK, map[string]bool{"saved": true})
	}
}

func (s *Server) handleDeleteSnapshots(w http.ResponseWriter, r *http.Request) {
	var in candidateRef
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if s.withCandidate(w, in, func(p *Paper, c *Candidate) error {
		if c.Session == nil {
			return conflictf("%s has no images", c.Name)
		}
		if err := os.RemoveAll(s.store.snapshotDir(p.ID, c.ID)); err != nil {
			return fmt.Errorf("could not delete the images: %w", err)
		}
		c.Session.log(exam.EvSnapshotsGone, "", s.now())
		return nil
	}) {
		writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// ---------- candidate ----------

type answerOut struct {
	Number  int    `json:"number"`
	Choices []int  `json:"choices"`
	Value   string `json:"value"`
}

type takeResponse struct {
	Token            string                   `json:"token"`
	Title            string                   `json:"title"`
	Name             string                   `json:"name"`
	Roll             string                   `json:"roll"`
	Status           string                   `json:"status"`
	Minutes          int                      `json:"minutes"`
	RemainingMs      int64                    `json:"remainingMs"`
	CameraSeconds    int                      `json:"cameraSeconds"`
	Fullscreen       bool                     `json:"fullscreen"`
	HeartbeatSeconds int                      `json:"heartbeatSeconds"`
	Questions        []exam.CandidateQuestion `json:"questions"`
	Answers          []answerOut              `json:"answers"`
}

func takeView(p *Paper, c *Candidate, now time.Time) takeResponse {
	s := c.Session
	out := takeResponse{Token: s.Token, Title: p.Title, Name: c.Name, Roll: c.Roll, Status: c.Status(now), Minutes: p.Minutes,
		CameraSeconds: p.CameraSeconds, Fullscreen: p.Fullscreen, HeartbeatSeconds: exam.HeartbeatSeconds,
		Questions: []exam.CandidateQuestion{}, Answers: []answerOut{}}
	if out.Status != InProgress {
		return out // a finished sitting shows no questions
	}
	out.RemainingMs = s.Deadline.Sub(now).Milliseconds()
	out.Questions = exam.ForCandidate(p.Sections)
	for _, a := range s.Answers {
		ch := a.Choices
		if ch == nil {
			ch = []int{}
		}
		out.Answers = append(out.Answers, answerOut{Number: a.Number, Choices: ch, Value: a.Value})
	}
	return out
}

// peekView is what the candidate sees before starting: the paper's settings,
// never its questions, and no token.
func peekView(p *Paper, c *Candidate, now time.Time) takeResponse {
	out := takeResponse{Title: p.Title, Name: c.Name, Roll: c.Roll, Status: c.Status(now), Minutes: p.Minutes,
		CameraSeconds: p.CameraSeconds, Fullscreen: p.Fullscreen, HeartbeatSeconds: exam.HeartbeatSeconds,
		Questions: []exam.CandidateQuestion{}, Answers: []answerOut{}}
	if c.Session != nil && out.Status == InProgress {
		out.RemainingMs = c.Session.Deadline.Sub(now).Milliseconds()
	}
	return out
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code    string `json:"code"`
		Browser string `json:"browser"`
		Peek    bool   `json:"peek"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out takeResponse
	var refused error
	err := s.store.Write(func(d *Data) error {
		now := s.now()
		p, c, err := d.Start(in.Code, in.Browser, in.Peek, now)
		if isConflict(err) {
			refused = err // still save: a second-browser refusal is written into the log
			return nil
		}
		if err != nil {
			return err
		}
		if in.Peek {
			out = peekView(p, c, now)
			return nil
		}
		out = takeView(p, c, now)
		return nil
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// onSession runs fn on the session for token, saving afterwards even when fn
// refuses, because a refusal (a late answer) is itself written into the log.
func (s *Server) onSession(w http.ResponseWriter, token string, fn func(p *Paper, c *Candidate, now time.Time) (any, error)) {
	var out any
	var refused error
	err := s.store.Write(func(d *Data) error {
		p, c, err := d.ByToken(token)
		if err != nil {
			return err
		}
		out, refused = fn(p, c, s.now())
		return nil
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAnswer(w http.ResponseWriter, r *http.Request, token string) {
	var in struct {
		Number  int    `json:"number"`
		Choices []int  `json:"choices"`
		Value   string `json:"value"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.onSession(w, token, func(p *Paper, c *Candidate, now time.Time) (any, error) {
		a, err := p.SaveAnswer(c, in.Number, in.Choices, in.Value, now)
		if err != nil {
			return nil, err
		}
		return map[string]any{"saved": a.Number, "at": a.At, "remainingMs": c.Session.Deadline.Sub(now).Milliseconds()}, nil
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, token string) {
	var in struct {
		Events []ClientEvent `json:"events"`
		SentAt int64         `json:"sentAt"` // the page's clock when it sent this batch
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.onSession(w, token, func(p *Paper, c *Candidate, now time.Time) (any, error) {
		if err := c.Session.RecordEvents(in.Events, in.SentAt, now); err != nil {
			return nil, err
		}
		return map[string]any{"status": c.Status(now), "remainingMs": c.Session.Deadline.Sub(now).Milliseconds()}, nil
	})
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request, token string) {
	s.onSession(w, token, func(p *Paper, c *Candidate, now time.Time) (any, error) {
		c.Session.Submit(now)
		return map[string]string{"status": c.Status(now)}, nil
	})
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request, token string) {
	if ct := r.Header.Get("Content-Type"); ct != "image/jpeg" {
		writeError(w, http.StatusUnsupportedMediaType, errors.New("a snapshot must be sent as image/jpeg"))
		return
	}
	img, err := io.ReadAll(io.LimitReader(r.Body, MaxSnapshotBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(img) > MaxSnapshotBytes || len(img) < 4 || !bytes.HasPrefix(img, []byte{0xFF, 0xD8, 0xFF}) {
		writeError(w, http.StatusBadRequest, errors.New("that is not a JPEG image of a sensible size"))
		return
	}
	s.onSession(w, token, func(p *Paper, c *Candidate, now time.Time) (any, error) {
		ss := c.Session
		ss.contact(now)
		if p.CameraSeconds == 0 {
			return nil, conflictf("this paper does not take webcam snapshots")
		}
		if c.Status(now) != InProgress {
			return nil, conflictf("the sitting is over")
		}
		limit := p.Minutes*60/p.CameraSeconds*2 + 10
		if ss.Snapshots >= limit {
			return nil, conflictf("more snapshots than this paper can need (%d)", limit)
		}
		n := ss.Snapshots + 1
		if _, err := s.store.writeSnapshot(p.ID, c.ID, n, img); err != nil {
			return nil, err
		}
		ss.Snapshots = n
		ss.log(exam.EvSnapshot, strconv.Itoa(n), now)
		return map[string]int{"snapshot": n}, nil
	})
}

// ---------- plumbing ----------

func statusFor(err error) int {
	var se *statusError
	if errors.As(err, &se) {
		return se.status
	}
	return http.StatusBadRequest
}

func decodeBody(r *http.Request, target any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
