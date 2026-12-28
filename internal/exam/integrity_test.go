package exam

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

// ev builds a client event at s seconds after t0 on the candidate's clock,
// received by the server lag seconds later. skew shifts the candidate's clock.
func ev(kind, page string, s float64, skew time.Duration) Event {
	at := t0.Add(time.Duration(s * float64(time.Second)))
	return Event{Kind: kind, Page: page, ClientAt: at.Add(skew), At: at, ServerAt: at.Add(200 * time.Millisecond)}
}

func monitored(page string, skew time.Duration, extra ...Event) []Event {
	out := []Event{{Kind: EvStart, ServerAt: t0}, ev("page-load", page, 0, skew), ev("monitor-on", page, 0.1, skew)}
	return append(out, extra...)
}

func facts(endS int) Facts {
	return Facts{Start: t0, End: t0.Add(time.Duration(endS) * time.Second), LastContact: t0.Add(time.Duration(endS) * time.Second)}
}

func hasFlag(in Integrity, code string) bool {
	for _, f := range in.Flags {
		if f.Code == code {
			return true
		}
	}
	return false
}

// Mislead #4: switching tabs fires blur AND hidden; that is one trip away, not two.
func TestBlurAndHiddenAreOneEpisode(t *testing.T) {
	in := Analyse(monitored("p1", 0,
		ev("blur", "p1", 100, 0), ev("hidden", "p1", 100.05, 0),
		ev("visible", "p1", 112, 0), ev("focus", "p1", 112.02, 0),
	), facts(600), DefaultRules())
	if in.AwayCount != 1 || in.AwaySeconds != 12 {
		t.Fatalf("got %d episodes, %d s; want 1 episode of 12 s: %+v", in.AwayCount, in.AwaySeconds, in.Episodes)
	}
	if len(in.Flags) != 0 {
		t.Fatalf("one 12 s trip should flag nothing under default rules: %+v", in.Flags)
	}
}

// Analyse times events by At (see RecordEvents), never by the candidate's clock.
func TestAnalyseIgnoresTheCandidateClock(t *testing.T) {
	skew := -time.Hour
	in := Analyse(monitored("p1", skew, ev("hidden", "p1", 100, skew), ev("visible", "p1", 112, skew)), facts(600), DefaultRules())
	if in.AwaySeconds != 12 || !in.Episodes[0].From.Equal(t0.Add(100*time.Second)) {
		t.Fatalf("skewed clock: %+v", in.Episodes)
	}
}

func TestThresholdsFlagWithRuleAndObservation(t *testing.T) {
	var evs []Event
	for i := 0; i < 3; i++ {
		base := float64(100 + i*100)
		evs = append(evs, ev("hidden", "p1", base, 0), ev("visible", "p1", base+15, 0))
	}
	evs = append(evs, ev("fs-exit", "p1", 400, 0), ev("fs-exit", "p1", 410, 0), ev("copy", "p1", 420, 0), ev("paste", "p1", 421, 0), ev("contextmenu", "p1", 422, 0))
	in := Analyse(monitored("p1", 0, evs...), facts(600), DefaultRules())
	for _, code := range []string{"away-count", "away-seconds", "fullscreen", "blocked"} {
		if !hasFlag(in, code) {
			t.Errorf("missing flag %s: %+v", code, in.Flags)
		}
	}
	for _, f := range in.Flags {
		if f.Rule == "" || f.Observed == "" {
			t.Errorf("a flag must name its rule and what was seen: %+v", f)
		}
	}
	if in.AwaySeconds != 45 {
		t.Errorf("away seconds %d, want 45", in.AwaySeconds)
	}
}

// Mislead #1: a page that never confirms monitoring must not read as a quiet one.
func TestNoMonitoringIsFlagged(t *testing.T) {
	in := Analyse([]Event{{Kind: EvStart, ServerAt: t0}}, facts(600), DefaultRules())
	if !hasFlag(in, "no-monitoring") {
		t.Fatalf("silent session not flagged: %+v", in.Flags)
	}
}

// Mislead #1: a page that goes silent (script blocked, laptop shut) leaves a gap,
// including the silence from its last word to the end of the session.
func TestTrailingSilenceIsAGap(t *testing.T) {
	f := facts(600)
	f.LastContact = t0.Add(200 * time.Second)
	in := Analyse(monitored("p1", 0), f, DefaultRules())
	if in.LongestGap != 400 || !hasFlag(in, "gap") {
		t.Fatalf("trailing silence missed: gap %d, flags %+v", in.LongestGap, in.Flags)
	}
	recorded := append(monitored("p1", 0), Event{Kind: EvGap, ServerAt: t0.Add(300 * time.Second), Detail: "95"})
	if in := Analyse(recorded, facts(600), DefaultRules()); in.LongestGap != 95 || !hasFlag(in, "gap") {
		t.Fatalf("recorded gap missed: %d %+v", in.LongestGap, in.Flags)
	}
}

// Leaving and never coming back must be flagged, and timed to the end.
func TestAwayAtEndIsFlagged(t *testing.T) {
	in := Analyse(monitored("p1", 0, ev("hidden", "p1", 550, 0)), facts(600), DefaultRules())
	if in.AwayCount != 1 || in.AwaySeconds != 50 || !in.Episodes[0].OpenAtEnd || !hasFlag(in, "away-at-end") {
		t.Fatalf("open episode: %+v %+v", in.Episodes, in.Flags)
	}
	f := facts(600)
	f.Running = true
	if in := Analyse(monitored("p1", 0, ev("hidden", "p1", 550, 0)), f, DefaultRules()); hasFlag(in, "away-at-end") {
		t.Fatal("a running session is not over yet: no away-at-end flag")
	}
}

// Closing the tab and reopening it: the time between is away, and it is a reload.
func TestCloseAndReopenCountsAwayAndReload(t *testing.T) {
	in := Analyse(monitored("p1", 0,
		ev("page-hide", "p1", 100, 0),
		ev("page-load", "p2", 160, 0), ev("monitor-on", "p2", 160.1, 0),
	), facts(600), DefaultRules())
	if in.AwayCount != 1 || in.AwaySeconds != 60 || in.Reloads != 1 || in.Episodes[0].Cause != "test page closed" {
		t.Fatalf("close/reopen: %+v reloads %d", in.Episodes, in.Reloads)
	}
}

// Two tabs of the same session: the candidate is present while either one is.
func TestSubSecondBlurIsNotAnEpisode(t *testing.T) {
	in := Analyse(monitored("p1", 0, ev("blur", "p1", 100, 0), ev("focus", "p1", 100.4, 0), ev("blur", "p1", 200, 0), ev("focus", "p1", 201.5, 0)), facts(600), DefaultRules())
	if in.AwayCount != 1 || in.AwaySeconds != 2 {
		t.Fatalf("0.4 s blur should be dropped, 1.5 s kept: %+v", in.Episodes)
	}
}

func TestTwoTabsPresentWhileEitherIs(t *testing.T) {
	in := Analyse(monitored("p1", 0,
		ev("page-load", "p2", 50, 0), ev("hidden", "p1", 50.1, 0), // p2 in front
		ev("hidden", "p2", 200, 0), ev("visible", "p2", 210, 0),
	), facts(600), DefaultRules())
	if in.AwayCount != 1 || in.AwaySeconds != 10 {
		t.Fatalf("two tabs: %+v", in.Episodes)
	}
}

// The camera permission prompt blurs the window before the session starts; that
// must not count. Events after the end (the page leaving fullscreen once it
// is done) must not count either.
func TestBeforeStartAndAfterEndIgnored(t *testing.T) {
	evs := []Event{ev("blur", "p1", -20, 0), {Kind: EvStart, ServerAt: t0}, ev("page-load", "p1", -25, 0), ev("monitor-on", "p1", 0.1, 0), ev("focus", "p1", 0.2, 0),
		ev("fs-exit", "p1", 700, 0), ev("hidden", "p1", 701, 0)}
	in := Analyse(evs, facts(600), DefaultRules())
	if in.AwayCount != 0 || in.AwaySeconds != 0 || in.FullscreenExits != 0 || in.EventsAfterEnd != 2 {
		t.Fatalf("pre-start/post-end counted: away %d s, fs %d, after %d, %+v", in.AwaySeconds, in.FullscreenExits, in.EventsAfterEnd, in.Episodes)
	}
}

// Mislead #6: the camera being refused, or silently producing almost nothing,
// is flagged when the paper asked for it.
func TestCameraRefusedAndTooFewSnapshots(t *testing.T) {
	f := facts(600)
	f.CameraInterval = 60 // 11 expected
	in := Analyse(monitored("p1", 0, Event{Kind: "camera-refused", Page: "p1", ServerAt: t0, Detail: "insecure page (not https)"}), f, DefaultRules())
	if !hasFlag(in, "camera") || !strings.Contains(in.Camera, "insecure") {
		t.Fatalf("refused camera: %q %+v", in.Camera, in.Flags)
	}
	evs := monitored("p1", 0, ev("camera-on", "p1", 1, 0))
	for i := 0; i < 5; i++ {
		evs = append(evs, Event{Kind: EvSnapshot, ServerAt: t0.Add(time.Duration(i) * time.Minute)})
	}
	if in := Analyse(evs, f, DefaultRules()); in.ExpectedSnapshots != 11 || !hasFlag(in, "camera-few") {
		t.Fatalf("5 of 11: expected %d %+v", in.ExpectedSnapshots, in.Flags)
	}
	evs = append(evs, Event{Kind: EvSnapshot, ServerAt: t0})
	if in := Analyse(evs, f, DefaultRules()); hasFlag(in, "camera-few") {
		t.Fatal("6 of 11 is at least half")
	}
	if in := Analyse(monitored("p1", 0), facts(600), DefaultRules()); hasFlag(in, "camera") || !strings.Contains(in.Camera, "not asked") {
		t.Fatal("camera not asked for must not flag")
	}
}

func TestServerEventsAlwaysFlag(t *testing.T) {
	in := Analyse(monitored("p1", 0, Event{Kind: EvSecondBrowser, ServerAt: t0}, Event{Kind: EvLateAnswer, ServerAt: t0}), facts(600), DefaultRules())
	if !hasFlag(in, "second-browser") || !hasFlag(in, "late-answer") {
		t.Fatalf("%+v", in.Flags)
	}
}

func TestRulesOffAreListedAndEveryReportSaysWhatItCannotSee(t *testing.T) {
	var r Rules
	r.GapSeconds = 0
	in := Analyse(monitored("p1", 0, ev("hidden", "p1", 10, 0), ev("visible", "p1", 400, 0)), facts(600), r)
	if len(in.Flags) != 0 || len(in.RulesOff) != 6 {
		t.Fatalf("rules off: flags %+v, off %v", in.Flags, in.RulesOff)
	}
	if len(in.CannotSee) == 0 {
		t.Fatal("report must carry what it cannot see")
	}
	if err := (Rules{GapSeconds: 30}).Validate(); err == nil {
		t.Fatal("a 30 s silence threshold would flag ordinary hidden-tab throttling")
	}
	if err := DefaultRules().Validate(); err != nil {
		t.Fatal(err)
	}
}
