package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const testPaper = `== Physics
marks 4 -1
1. Speed after 2 s from rest, g = 10
a) 5
b) 20 *
c) 40
2. Vectors [multi]
a) velocity *
b) mass
c) force *
== Maths
marks 1 -0.25
3. Pi to two places [numeric]
answer: 3.14 ± 0.005
`

type rig struct {
	t     *testing.T
	srv   *Server
	key   string
	clock time.Time
	dir   string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := OpenStore(filepath.Join(dir, "test-data.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, clock: time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC), dir: dir}
	r.srv = NewServer(st, fstest.MapFS{"index.html": {Data: []byte("console")}}, false)
	r.srv.now = func() time.Time { return r.clock }
	st.Read(func(d *Data) { r.key = d.ProctorKey })
	return r
}

func (r *rig) do(method, path string, body any, headers map[string]string) (int, map[string]any, string) {
	r.t.Helper()
	var buf bytes.Buffer
	if b, ok := body.([]byte); ok {
		buf.Write(b)
	} else if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.srv.ServeHTTP(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func (r *rig) p(method, path string, body any) (int, map[string]any, string) {
	return r.do(method, path, body, map[string]string{"X-Proctor-Key": r.key})
}

func (r *rig) take(token, path string, body any) (int, map[string]any, string) {
	return r.do("POST", path, body, map[string]string{"X-Session": token})
}

// setup makes a paper with two candidates, opens it, and returns ids and codes.
func (r *rig) setup(camera int) (paper string, codes []string, ids []string) {
	r.t.Helper()
	code, out, body := r.p("POST", "/api/p/paper", map[string]any{"title": "Weekly test", "minutes": 30, "source": testPaper,
		"rules":         map[string]int{"awayEpisodes": 3, "awaySeconds": 30, "fullscreenExits": 2, "blockedActions": 3, "reloads": 3, "gapSeconds": 90},
		"cameraSeconds": camera, "fullscreen": true})
	if code != 200 {
		r.t.Fatalf("save paper: %d %s", code, body)
	}
	paper = out["id"].(string)
	if code, _, body := r.p("POST", "/api/p/candidates", map[string]string{"paper": paper, "lines": "R01, Asha Rao\nR02, Ben Cruz"}); code != 200 {
		r.t.Fatalf("add: %d %s", code, body)
	}
	if code, _, body := r.p("POST", "/api/p/open", map[string]any{"paper": paper, "open": true}); code != 200 {
		r.t.Fatalf("open: %d %s", code, body)
	}
	_, detail, _ := r.p("GET", "/api/p/paper?id="+paper, nil)
	for _, c := range detail["candidates"].([]any) {
		m := c.(map[string]any)
		codes, ids = append(codes, m["code"].(string)), append(ids, m["id"].(string))
	}
	return paper, codes, ids
}

const browserA = "browser-aaaaaaaaaaaaaaaa"
const browserB = "browser-bbbbbbbbbbbbbbbb"

func (r *rig) start(code, browser string) (int, map[string]any, string) {
	return r.do("POST", "/api/t/start", map[string]string{"code": code, "browser": browser}, nil)
}

// Mislead #5: nobody without the proctor key reads a paper, a key or a report.
func TestProctorAPINeedsTheKey(t *testing.T) {
	r := newRig(t)
	paper, codes, _ := r.setup(0)
	_, s, _ := r.start(codes[0], browserA)
	for _, path := range []string{"/api/p/overview", "/api/p/paper?id=" + paper, "/api/p/results.csv?paper=" + paper} {
		for _, h := range []map[string]string{nil, {"X-Proctor-Key": "wrong"}, {"X-Session": s["token"].(string)}} {
			if code, _, _ := r.do("GET", path, nil, h); code != http.StatusUnauthorized {
				t.Errorf("%s with %v: %d, want 401", path, h, code)
			}
		}
	}
}

// Mislead #5: the candidate's start payload carries the questions and no key.
func TestCandidatePayloadHasNoKey(t *testing.T) {
	r := newRig(t)
	_, codes, _ := r.setup(0)
	code, out, body := r.start(strings.ToLower(strings.ReplaceAll(codes[0], "-", " ")), browserA) // typed loosely
	if code != 200 {
		t.Fatalf("start: %d %s", code, body)
	}
	if len(out["questions"].([]any)) != 3 {
		t.Fatalf("questions: %s", body)
	}
	for _, leak := range []string{"numKey", `"key"`, "tolerance", "3.14", "*", "proctorKey", codes[1]} {
		if strings.Contains(body, leak) {
			t.Errorf("start payload leaks %s", leak)
		}
	}
}

// The whole job once: sit, answer, get flagged, score, report — checked by hand.
func TestSittingScoredAndReported(t *testing.T) {
	r := newRig(t)
	paper, codes, ids := r.setup(0)
	_, s, _ := r.start(codes[0], browserA)
	tok := s["token"].(string)
	now := r.clock.UnixMilli()
	r.take(tok, "/api/t/events", map[string]any{"events": []map[string]any{{"kind": "page-load", "at": now, "page": "pg1"}, {"kind": "monitor-on", "at": now, "page": "pg1"}}})
	for _, a := range []map[string]any{{"number": 1, "choices": []int{1}}, {"number": 2, "choices": []int{0}}, {"number": 3, "value": "3.145"}} {
		if code, _, body := r.take(tok, "/api/t/answer", a); code != 200 {
			t.Fatalf("answer %v: %d %s", a, code, body)
		}
	}
	// Away twice for 20 s each: 40 s total crosses the 30 s rule; two trips do not cross the 3-trip rule.
	// Each event is sent when it happens, 300 ms of network later.
	start := r.clock
	send := func(sec int, kinds ...string) {
		r.clock = start.Add(time.Duration(sec)*time.Second + 300*time.Millisecond)
		var evs []map[string]any
		for _, k := range kinds {
			evs = append(evs, map[string]any{"kind": k, "at": start.Add(time.Duration(sec) * time.Second).UnixMilli(), "page": "pg1"})
		}
		if code, _, body := r.take(tok, "/api/t/events", map[string]any{"events": evs, "sentAt": start.Add(time.Duration(sec) * time.Second).UnixMilli()}); code != 200 {
			t.Fatalf("events: %d %s", code, body)
		}
	}
	send(10, "blur", "hidden")
	send(30, "visible", "focus")
	send(35, "hidden")
	send(55, "visible")
	r.clock = start.Add(60 * time.Second)
	if code, _, body := r.take(tok, "/api/t/submit", nil); code != 200 {
		t.Fatalf("submit: %d %s", code, body)
	}
	_, rep, _ := r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	res := rep["result"].(map[string]any)
	// Q1 right +4, Q2 subset of the right set → wrong −1, Q3 inside tolerance +1: total 4 of 9.
	if res["awarded"] != "4" || res["max"] != "9" {
		t.Fatalf("score %v of %v, want 4 of 9", res["awarded"], res["max"])
	}
	in := rep["integrity"].(map[string]any)
	if in["awayCount"].(float64) != 2 || in["awaySeconds"].(float64) != 40 {
		t.Fatalf("away: %v trips, %v s; want 2, 40", in["awayCount"], in["awaySeconds"])
	}
	flags := in["flags"].([]any)
	if len(flags) != 1 || !strings.Contains(flags[0].(map[string]any)["rule"].(string), "total time away") {
		t.Fatalf("want exactly the time-away flag: %v", flags)
	}
	if rep["status"] != Submitted || len(in["cannotSee"].([]any)) == 0 {
		t.Fatalf("status %v / cannotSee missing", rep["status"])
	}
	// The other candidate never started: no score, no flags, not a zero that looks like a sat paper.
	_, _, csvBody := r.p("GET", "/api/p/results.csv?paper="+paper, nil)
	if !strings.Contains(csvBody, "R01,Asha Rao,submitted") || !strings.Contains(csvBody, "R02,Ben Cruz,not started,,,,,,9,0") {
		t.Fatalf("csv:\n%s", csvBody)
	}
}

// Mislead #2: the deadline is the server's; a reload resumes the clock, it does not reset it.
func TestDeadlineIsServerSideAndReloadDoesNotResetIt(t *testing.T) {
	r := newRig(t)
	paper, codes, ids := r.setup(0)
	_, s, _ := r.start(codes[0], browserA)
	tok := s["token"].(string)
	r.clock = r.clock.Add(10 * time.Minute)
	_, again, _ := r.start(codes[0], browserA)
	if again["token"] != tok || int64(again["remainingMs"].(float64)) != (20*time.Minute).Milliseconds() {
		t.Fatalf("reload: token %v remaining %v, want same token and 20 min", again["token"], again["remainingMs"])
	}
	r.clock = r.clock.Add(20*time.Minute + AnswerGrace - time.Second) // inside the network grace
	if code, _, body := r.take(tok, "/api/t/answer", map[string]any{"number": 1, "choices": []int{1}}); code != 200 {
		t.Fatalf("answer inside grace: %d %s", code, body)
	}
	r.clock = r.clock.Add(2 * time.Second) // past it
	if code, _, _ := r.take(tok, "/api/t/answer", map[string]any{"number": 1, "choices": []int{0}}); code != http.StatusConflict {
		t.Fatalf("late answer accepted: %d", code)
	}
	_, rep, _ := r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	if rep["result"].(map[string]any)["awarded"] != "4" {
		t.Fatalf("the late answer changed the score: %v", rep["result"])
	}
	if rep["status"] != TimeOver || rep["integrity"].(map[string]any)["lateAnswers"].(float64) != 1 {
		t.Fatalf("status %v late %v", rep["status"], rep["integrity"].(map[string]any)["lateAnswers"])
	}
	r.take(tok, "/api/t/submit", nil) // a submit after time does not turn "time over" into "submitted"
	if _, rep, _ = r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil); rep["status"] != TimeOver {
		t.Fatalf("late submit changed status to %v", rep["status"])
	}
	_, after, _ := r.start(codes[0], browserA)
	if len(after["questions"].([]any)) != 0 {
		t.Fatal("a finished sitting must not show the questions again")
	}
}

// Mislead (identity): one code, one browser. The refusal is logged and flagged; a release is logged too.
func TestSecondBrowserRefusedThenReleased(t *testing.T) {
	r := newRig(t)
	paper, codes, ids := r.setup(0)
	_, s, _ := r.start(codes[0], browserA)
	if code, _, body := r.start(codes[0], browserB); code != http.StatusConflict || !strings.Contains(body, "another browser") {
		t.Fatalf("second browser: %d %s", code, body)
	}
	_, rep, _ := r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	if rep["integrity"].(map[string]any)["secondBrowser"].(float64) != 1 {
		t.Fatal("second-browser refusal not in the log")
	}
	r.take(s["token"].(string), "/api/t/answer", map[string]any{"number": 1, "choices": []int{1}})
	r.p("POST", "/api/p/release", map[string]string{"paper": paper, "candidate": ids[0]})
	_, s2, body := r.start(codes[0], browserB)
	if s2["remainingMs"] != s["remainingMs"] || len(s2["answers"].([]any)) != 1 {
		t.Fatalf("release did not hand over the same sitting: %s", body)
	}
	// Review: the old browser kept its token and could answer beside the new one.
	if s2["token"] == s["token"] {
		t.Fatal("the new browser got the old browser's token")
	}
	if code, _, _ := r.take(s["token"].(string), "/api/t/answer", map[string]any{"number": 2, "choices": []int{0}}); code != http.StatusNotFound {
		t.Fatalf("the released browser can still answer: %d", code)
	}
	if code, _, _ := r.start(codes[0], browserA); code != http.StatusConflict {
		t.Fatal("old browser should now be the second one")
	}
}

// Mislead #3 and trap 15/24: a started paper cannot be edited; a key correction
// names everyone it moves before it is saved, and is recorded.
func TestLockedPaperAndKeyCorrection(t *testing.T) {
	r := newRig(t)
	paper, codes, ids := r.setup(0)
	_, a, _ := r.start(codes[0], browserA)
	_, b, _ := r.start(codes[1], browserB)
	r.take(a["token"].(string), "/api/t/answer", map[string]any{"number": 1, "choices": []int{1}}) // b, right by the key
	r.take(b["token"].(string), "/api/t/answer", map[string]any{"number": 1, "choices": []int{2}}) // c, wrong by the key
	if code, _, _ := r.p("POST", "/api/p/paper", map[string]any{"id": paper, "title": "x", "minutes": 99, "source": testPaper, "rules": map[string]int{}}); code != http.StatusConflict {
		t.Fatalf("locked paper edited: %d", code)
	}
	_, prev, body := r.p("POST", "/api/p/key", map[string]any{"paper": paper, "number": 1, "key": "c"})
	ch := prev["changed"].([]any)
	if len(ch) != 2 || prev["old"] != "b" || prev["new"] != "c" {
		t.Fatalf("preview: %s", body)
	}
	_, rep, _ := r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	if rep["result"].(map[string]any)["awarded"] != "4" || len(rep["corrections"].([]any)) != 0 {
		t.Fatal("preview changed the key")
	}
	if code, _, _ := r.p("POST", "/api/p/key", map[string]any{"paper": paper, "number": 1, "key": "c", "apply": true}); code != http.StatusBadRequest {
		t.Fatal("correction without a reason accepted")
	}
	r.p("POST", "/api/p/key", map[string]any{"paper": paper, "number": 1, "key": "c", "reason": "printed key was wrong", "apply": true})
	_, rep, _ = r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	if rep["result"].(map[string]any)["awarded"] != "-1" || len(rep["corrections"].([]any)) != 1 {
		t.Fatalf("after correction: %v", rep["result"].(map[string]any)["awarded"])
	}
	_, rep, _ = r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[1], nil)
	if rep["result"].(map[string]any)["awarded"] != "4" {
		t.Fatal("the other candidate should now be right")
	}
}

func TestDuplicateRollRefusedAndLookAlikeNameReported(t *testing.T) {
	r := newRig(t)
	paper, _, _ := r.setup(0)
	_, out, _ := r.p("POST", "/api/p/candidates", map[string]string{"paper": paper, "lines": "r-01, Someone\nR03, asha  rao\nno comma here"})
	if out["added"].(float64) != 1 || len(out["refused"].([]any)) != 2 || len(out["lookLike"].([]any)) != 1 {
		t.Fatalf("%v", out)
	}
}

// Mislead #1: a silent page leaves a recorded gap, and the report flags it.
func TestSilenceIsRecordedAsAGap(t *testing.T) {
	r := newRig(t)
	paper, codes, ids := r.setup(0)
	_, s, _ := r.start(codes[0], browserA)
	r.clock = r.clock.Add(100 * time.Second)
	r.take(s["token"].(string), "/api/t/events", map[string]any{"events": []map[string]any{}})
	_, rep, _ := r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	in := rep["integrity"].(map[string]any)
	if in["longestGap"].(float64) != 100 {
		t.Fatalf("gap %v, want 100", in["longestGap"])
	}
	var codesSeen []string
	for _, f := range in["flags"].([]any) {
		codesSeen = append(codesSeen, f.(map[string]any)["code"].(string))
	}
	if !strings.Contains(strings.Join(codesSeen, ","), "gap") || !strings.Contains(strings.Join(codesSeen, ","), "no-monitoring") {
		t.Fatalf("flags %v", codesSeen)
	}
}

func TestUnknownEventKindRefused(t *testing.T) {
	r := newRig(t)
	_, codes, _ := r.setup(0)
	_, s, _ := r.start(codes[0], browserA)
	if code, _, _ := r.take(s["token"].(string), "/api/t/events", map[string]any{"events": []map[string]any{{"kind": "all-clear", "page": "p"}}}); code != 400 {
		t.Fatalf("unknown event accepted: %d", code)
	}
}

func TestSnapshots(t *testing.T) {
	r := newRig(t)
	paper, codes, ids := r.setup(60)
	_, s, _ := r.start(codes[0], browserA)
	tok := s["token"].(string)
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3}
	post := func(body []byte, ct string) int {
		req := httptest.NewRequest("POST", "/api/t/snapshot", bytes.NewReader(body))
		req.Header.Set("X-Session", tok)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		r.srv.ServeHTTP(rec, req)
		return rec.Code
	}
	if post([]byte("<svg/>"), "image/jpeg") != 400 || post(jpeg, "image/png") != 415 {
		t.Fatal("a non-JPEG was accepted")
	}
	if code := post(jpeg, "image/jpeg"); code != 200 {
		t.Fatalf("snapshot: %d", code)
	}
	path := r.srv.store.snapshotPath(paper, ids[0], 1)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot file: %v %v", info, err)
	}
	_, rep, _ := r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	if len(rep["snapshots"].([]any)) != 1 {
		t.Fatal("report does not list the snapshot")
	}
	if code, _, body := r.p("GET", "/api/p/snapshot?paper="+paper+"&candidate="+ids[0]+"&n=1", nil); code != 200 || body != string(jpeg) {
		t.Fatalf("get snapshot: %d", code)
	}
	r.p("POST", "/api/p/snapshots/delete", map[string]string{"paper": paper, "candidate": ids[0]})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("image not deleted")
	}
	_, rep, _ = r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	if len(rep["snapshots"].([]any)) != 0 || rep["integrity"].(map[string]any)["snapshots"].(float64) != 1 {
		t.Fatal("after delete the images go but the count received stays on the record")
	}
}

func TestPaperErrorsComeBackByLine(t *testing.T) {
	r := newRig(t)
	code, out, _ := r.p("POST", "/api/p/paper", map[string]any{"title": "t", "minutes": 10, "source": "marks 1\n1. Q\na) x\nb) y\n", "rules": map[string]int{}})
	if code != 422 || len(out["lines"].([]any)) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	_, ov, _ := r.p("GET", "/api/p/overview", nil)
	if len(ov["papers"].([]any)) != 0 {
		t.Fatal("a paper with errors was saved")
	}
}

func TestCSVGuardsFormulas(t *testing.T) {
	if csvText("=HYPERLINK(1)") != "'=HYPERLINK(1)" || csvText("Asha") != "Asha" {
		t.Fatal("formula guard")
	}
}

// Peeking shows the settings, starts no clock and carries no questions or token.
func TestPeekStartsNothing(t *testing.T) {
	r := newRig(t)
	paper, codes, _ := r.setup(60)
	code, out, body := r.do("POST", "/api/t/start", map[string]any{"code": codes[0], "browser": browserA, "peek": true}, nil)
	if code != 200 || out["token"] != "" || len(out["questions"].([]any)) != 0 || out["cameraSeconds"].(float64) != 60 || out["status"] != NotStarted {
		t.Fatalf("peek: %d %s", code, body)
	}
	_, ov, _ := r.p("GET", "/api/p/overview", nil)
	if ov["papers"].([]any)[0].(map[string]any)["locked"] != false {
		t.Fatalf("peek locked paper %s", paper)
	}
}

func TestNotOpenPaperCannotStart(t *testing.T) {
	r := newRig(t)
	paper, codes, _ := r.setup(0)
	r.p("POST", "/api/p/open", map[string]any{"paper": paper, "open": false})
	if code, _, _ := r.start(codes[0], browserA); code != http.StatusConflict {
		t.Fatal("closed paper started")
	}
	if code, _, _ := r.start("ZZZZ-ZZZZ", browserA); code != http.StatusNotFound {
		t.Fatal("unknown code")
	}
}

// Mislead #4: the candidate's clock cannot shrink or move time away. Here the
// clock is an hour slow, then jumps forward two hours mid-test, and one batch
// is held for 60 s while offline. Every trip still measures right.
func TestCandidateClockCannotRewriteTimeAway(t *testing.T) {
	r := newRig(t)
	paper, codes, ids := r.setup(0)
	_, s, _ := r.start(codes[0], browserA)
	tok := s["token"].(string)
	start := r.clock
	skew := -time.Hour
	post := func(arrive int, sentSkew time.Duration, evs ...[2]any) { // evs: {kind, second it happened}
		r.clock = start.Add(time.Duration(arrive) * time.Second)
		var out []map[string]any
		for _, e := range evs {
			out = append(out, map[string]any{"kind": e[0], "page": "pg1", "at": start.Add(time.Duration(e[1].(int))*time.Second + sentSkew).UnixMilli()})
		}
		r.take(tok, "/api/t/events", map[string]any{"events": out, "sentAt": r.clock.Add(sentSkew).UnixMilli()})
	}
	post(0, skew, [2]any{"page-load", 0}, [2]any{"monitor-on", 0})
	post(100, skew, [2]any{"hidden", 100})
	post(115, skew, [2]any{"visible", 115}) // 15 s away on the slow clock
	skew = time.Hour                        // the candidate sets the clock two hours forward
	post(200, skew, [2]any{"hidden", 200})
	post(220, skew, [2]any{"visible", 220}) // 20 s away
	// offline: these two happen at 300 and 310 and arrive together at 370
	post(370, skew, [2]any{"hidden", 300}, [2]any{"visible", 310}) // 10 s away
	_, rep, _ := r.p("GET", "/api/p/report?paper="+paper+"&candidate="+ids[0], nil)
	in := rep["integrity"].(map[string]any)
	eps := in["episodes"].([]any)
	if len(eps) != 3 || in["awaySeconds"].(float64) != 45 {
		t.Fatalf("want 3 trips, 45 s: %v", eps)
	}
	if eps[2].(map[string]any)["seconds"].(float64) != 10 {
		t.Fatalf("queued trip: %v", eps[2])
	}
	from, _ := time.Parse(time.RFC3339, eps[2].(map[string]any)["from"].(string))
	if !from.Equal(start.Add(300 * time.Second)) {
		t.Fatalf("queued trip placed at %v, want start+300s", from)
	}
}
