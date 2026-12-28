package exam

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Event is one line of a session's integrity log. Client events are reported
// by the candidate's page; server events are written by the server itself and
// cannot be suppressed by the page.
type Event struct {
	Seq      int       `json:"seq"`
	Kind     string    `json:"kind"`
	Page     string    `json:"page,omitempty"`     // which load of the test page sent it
	ClientAt time.Time `json:"clientAt,omitempty"` // the candidate's clock, as reported; shown, never trusted on its own
	ServerAt time.Time `json:"serverAt"`           // when the server received or wrote it
	// At is when it happened on the server's clock: received time minus how
	// long the page says it held the event before sending. Both of those page
	// times come from one clock moments apart, so a wrong or changed candidate
	// clock cancels out.
	At     time.Time `json:"at,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// ClientKinds are the events a candidate's page may report, with the words
// the report uses for them. Anything else is refused at the API.
var ClientKinds = map[string]string{
	"page-load":       "test page opened",
	"page-hide":       "test page closed or navigated away",
	"monitor-on":      "monitoring started",
	"hidden":          "test tab hidden (another tab, app or window in front)",
	"visible":         "test tab visible again",
	"blur":            "test window lost focus",
	"focus":           "test window has focus again",
	"fs-exit":         "left fullscreen",
	"fs-enter":        "entered fullscreen",
	"fs-unsupported":  "this browser cannot go fullscreen",
	"copy":            "copy attempted (blocked)",
	"cut":             "cut attempted (blocked)",
	"paste":           "paste attempted (blocked)",
	"contextmenu":     "right-click menu attempted (blocked)",
	"print":           "print attempted",
	"camera-on":       "camera on",
	"camera-refused":  "camera refused or unavailable",
	"camera-lost":     "camera stopped",
	"screen-extended": "the browser reports more than one screen",
	"offline":         "page lost its connection",
	"online":          "page reconnected",
}

// Server event kinds.
const (
	EvStart         = "start"
	EvResume        = "resume"
	EvSecondBrowser = "second-browser-refused"
	EvLateAnswer    = "late-answer"
	EvSubmit        = "submit"
	EvReleased      = "released-to-new-browser"
	EvGap           = "gap"
	EvSnapshot      = "snapshot"
	EvSnapshotsGone = "snapshots-deleted"
)

// ServerKinds labels the events only the server writes.
var ServerKinds = map[string]string{
	EvStart:         "session started (server clock)",
	EvResume:        "session resumed in the same browser",
	EvSecondBrowser: "refused: the access code was used from a second browser",
	EvLateAnswer:    "refused: answer arrived after time or after submitting",
	EvSubmit:        "submitted",
	EvReleased:      "proctor released the session to a new browser",
	EvGap:           "nothing heard from the page",
	EvSnapshot:      "webcam snapshot received",
	EvSnapshotsGone: "proctor deleted this session's webcam images",
}

// Rules are the thresholds at which a session is flagged for a person to
// review. They are the proctor's own judgment — no standard sets them — and
// they are frozen into the paper the moment the first candidate starts, so a
// threshold cannot be loosened afterwards to make a past session read better.
// A threshold of 0 switches that rule off, and the report says so.
type Rules struct {
	AwayEpisodes    int `json:"awayEpisodes"`
	AwaySeconds     int `json:"awaySeconds"`
	FullscreenExits int `json:"fullscreenExits"`
	BlockedActions  int `json:"blockedActions"`
	Reloads         int `json:"reloads"`
	GapSeconds      int `json:"gapSeconds"`
}

// DefaultRules are starting points, not a standard.
func DefaultRules() Rules {
	return Rules{AwayEpisodes: 3, AwaySeconds: 30, FullscreenExits: 2, BlockedActions: 3, Reloads: 3, GapSeconds: 90}
}

// HeartbeatSeconds is how often the test page reports in when nothing else
// happens. MinGapSeconds is the lowest gap threshold allowed: browsers slow the
// timers of a hidden tab to about once a minute, so a lower threshold would
// flag ordinary tab switches twice.
const (
	HeartbeatSeconds = 15
	MinGapSeconds    = 75
	// GapRecordSeconds is the shortest silence the server writes down as a gap.
	GapRecordSeconds = 40
)

// Validate refuses a threshold that cannot work.
func (r Rules) Validate() error {
	for name, v := range map[string]int{"away episodes": r.AwayEpisodes, "seconds away": r.AwaySeconds,
		"fullscreen exits": r.FullscreenExits, "blocked actions": r.BlockedActions, "reloads": r.Reloads, "gap seconds": r.GapSeconds} {
		if v < 0 || v > 100000 {
			return fmt.Errorf("the %s threshold must be between 0 and 100000", name)
		}
	}
	if r.GapSeconds != 0 && r.GapSeconds < MinGapSeconds {
		return fmt.Errorf("the silence threshold must be at least %d seconds (or 0 to switch it off): Chrome wakes the timers of a tab hidden for five minutes only once a minute", MinGapSeconds)
	}
	return nil
}

// Facts is what the analysis needs to know about one session besides its log.
type Facts struct {
	Start           time.Time
	End             time.Time // submitted, deadline, or now while still running
	Running         bool
	LastContact     time.Time
	CameraInterval  int // seconds between snapshots; 0 = camera not asked for
	FullscreenAsked bool
}

// Episode is one stretch of time when no test page was in front of the
// candidate: the tab hidden, the window unfocused, or the page closed.
type Episode struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Seconds   int       `json:"seconds"`
	Cause     string    `json:"cause"`
	OpenAtEnd bool      `json:"openAtEnd"` // the session ended while the candidate was still away
}

// Gap is a stretch when the server heard nothing from the page.
type Gap struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Seconds int       `json:"seconds"`
	Live    bool      `json:"live"` // still going: the session is running and the page is silent now
}

// Flag is one reason a person should look at this session. It always names
// the rule and the observation, never a conclusion.
type Flag struct {
	Code     string `json:"code"`
	Rule     string `json:"rule"`
	Observed string `json:"observed"`
}

// Integrity is the per-candidate integrity report.
type Integrity struct {
	Episodes          []Episode `json:"episodes"`
	AwayCount         int       `json:"awayCount"`
	AwaySeconds       int       `json:"awaySeconds"`
	LongestAway       int       `json:"longestAway"`
	FullscreenExits   int       `json:"fullscreenExits"`
	BlockedActions    int       `json:"blockedActions"`
	Reloads           int       `json:"reloads"`
	Gaps              []Gap     `json:"gaps"`
	LongestGap        int       `json:"longestGap"`
	SecondBrowser     int       `json:"secondBrowser"`
	LateAnswers       int       `json:"lateAnswers"`
	Snapshots         int       `json:"snapshots"`
	ExpectedSnapshots int       `json:"expectedSnapshots"`
	Camera            string    `json:"camera"`
	MonitorStarted    bool      `json:"monitorStarted"`
	EventsAfterEnd    int       `json:"eventsAfterEnd"`
	Flags             []Flag    `json:"flags"`
	RulesOff          []string  `json:"rulesOff"`
	CannotSee         []string  `json:"cannotSee"`
}

// CannotSee is printed on every report, flagged or not. A report with no flag
// means no rule was triggered by what the browser could observe — it is not a
// finding that the candidate worked alone.
var CannotSee = []string{
	"A phone, book, notes or a second computer used beside the test screen.",
	"Another person in the room, or someone helping over a call.",
	"A second screen on most browsers (only Chromium-based browsers report one, and only with the candidate's permission).",
	"A candidate who edits or blocks the page's script: the page reports on itself, so a determined candidate can silence it. Silence is flagged as a gap, but what happened during it is unknown.",
	"Webcam images are only as good as their interval: anything between two snapshots is not seen, and this tool does not analyse the images — a person has to look at them.",
}

// Analyse reads one session's log into its integrity report. Every number in
// the report is derived here from the log, never stored, so a report always
// agrees with the events beneath it.
func Analyse(events []Event, f Facts, rules Rules) Integrity {
	out := Integrity{Episodes: []Episode{}, Gaps: []Gap{}, Flags: []Flag{}, RulesOff: []string{}, CannotSee: CannotSee}

	when := func(e Event) time.Time {
		if !e.At.IsZero() {
			return e.At
		}
		return e.ServerAt
	}

	type timed struct {
		Event
		t time.Time
	}
	var client []timed
	cameraState := ""
	for _, e := range events {
		switch e.Kind {
		case EvSecondBrowser:
			out.SecondBrowser++
		case EvLateAnswer:
			out.LateAnswers++
		case EvSnapshot:
			out.Snapshots++
		case EvGap:
			var secs int
			fmt.Sscanf(e.Detail, "%d", &secs)
			out.Gaps = append(out.Gaps, Gap{From: e.ServerAt.Add(-time.Duration(secs) * time.Second), To: e.ServerAt, Seconds: secs})
		}
		if _, ok := ClientKinds[e.Kind]; !ok {
			continue
		}
		t := when(e)
		if t.After(f.End.Add(5 * time.Second)) {
			out.EventsAfterEnd++
			continue
		}
		client = append(client, timed{e, t})
	}
	sort.SliceStable(client, func(i, j int) bool { return client[i].t.Before(client[j].t) })

	type pageState struct{ hidden, blurred, closed bool }
	pages := map[string]*pageState{}
	var order []string
	away := func() (bool, string) {
		if len(pages) == 0 {
			return false, ""
		}
		var causes []string
		for _, id := range order {
			p := pages[id]
			if !p.closed && !p.hidden && !p.blurred {
				return false, ""
			}
			switch {
			case p.closed:
			case p.hidden:
				causes = append(causes, "tab hidden")
			case p.blurred:
				causes = append(causes, "window lost focus")
			}
		}
		if len(causes) == 0 {
			return true, "test page closed"
		}
		return true, causes[len(causes)-1]
	}

	var open *Episode
	extended, unsupported := false, false
	for _, e := range client {
		p := pages[e.Page]
		if p == nil {
			p = &pageState{}
			pages[e.Page] = p
			order = append(order, e.Page)
		}
		switch e.Kind {
		case "page-hide":
			p.closed = true
		case "hidden":
			p.hidden = true
		case "visible":
			p.hidden = false
		case "blur":
			p.blurred = true
		case "focus":
			p.blurred = false
		case "monitor-on":
			out.MonitorStarted = true
		case "fs-exit":
			out.FullscreenExits++
		case "fs-unsupported":
			unsupported = true
		case "copy", "cut", "paste", "contextmenu", "print":
			out.BlockedActions++
		case "camera-on":
			cameraState = "on"
		case "camera-refused":
			cameraState = "refused or unavailable: " + e.Detail
		case "camera-lost":
			cameraState = "stopped during the test: " + e.Detail
		case "screen-extended":
			extended = true
		}
		t := e.t
		if t.Before(f.Start) {
			t = f.Start
		}
		isAway, cause := away()
		switch {
		case isAway && open == nil:
			open = &Episode{From: t, Cause: cause}
		case !isAway && open != nil:
			open.To = t
			out.Episodes = append(out.Episodes, *open)
			open = nil
		}
	}
	if open != nil {
		open.To, open.OpenAtEnd = f.End, !f.Running
		out.Episodes = append(out.Episodes, *open)
	}
	// Under a second away is noise (a notification, the camera prompt closing),
	// not a trip anywhere; it is dropped rather than counted as an episode.
	kept := out.Episodes[:0]
	for _, ep := range out.Episodes {
		if ep.To.Sub(ep.From) >= time.Second || ep.OpenAtEnd {
			kept = append(kept, ep)
		}
	}
	out.Episodes = kept
	for i := range out.Episodes {
		ep := &out.Episodes[i]
		ep.Seconds = int(ep.To.Sub(ep.From).Round(time.Second) / time.Second)
		out.AwaySeconds += ep.Seconds
		if ep.Seconds > out.LongestAway {
			out.LongestAway = ep.Seconds
		}
	}
	out.AwayCount = len(out.Episodes)
	if len(order) > 1 {
		out.Reloads = len(order) - 1 // every page after the first is a reload or a reopened tab
	}

	// The silence from the page's last word to the end is a gap too: a page
	// that stops reporting must not read as a quiet, well-behaved one.
	if !f.LastContact.IsZero() && f.End.After(f.LastContact) {
		if secs := int(f.End.Sub(f.LastContact) / time.Second); secs >= GapRecordSeconds {
			out.Gaps = append(out.Gaps, Gap{From: f.LastContact, To: f.End, Seconds: secs, Live: f.Running})
		}
	}
	for _, g := range out.Gaps {
		if g.Seconds > out.LongestGap {
			out.LongestGap = g.Seconds
		}
	}

	if f.CameraInterval > 0 {
		active := int(f.End.Sub(f.Start) / time.Second)
		if active < 0 {
			active = 0
		}
		out.ExpectedSnapshots = active/f.CameraInterval + 1
		if cameraState == "" {
			cameraState = "asked for, but the page never reported the camera on"
		}
		out.Camera = cameraState
	} else {
		out.Camera = "not asked for on this paper"
	}

	flag := func(code, rule, observed string) {
		out.Flags = append(out.Flags, Flag{Code: code, Rule: rule, Observed: observed})
	}
	threshold := func(code, what string, limit, got int, unit string) {
		if limit == 0 {
			out.RulesOff = append(out.RulesOff, what)
			return
		}
		if got >= limit {
			flag(code, fmt.Sprintf("%s: %d%s or more", what, limit, unit), fmt.Sprintf("%d%s", got, unit))
		}
	}

	if !out.MonitorStarted {
		flag("no-monitoring", "the test page must confirm that monitoring started", "it never did: nothing this report shows about tabs, focus or fullscreen can be relied on for this session")
	}
	threshold("away-count", "times away from the test", rules.AwayEpisodes, out.AwayCount, "")
	threshold("away-seconds", "total time away from the test", rules.AwaySeconds, out.AwaySeconds, " s")
	threshold("fullscreen", "fullscreen exits", rules.FullscreenExits, out.FullscreenExits, "")
	threshold("blocked", "blocked copy, paste, right-click or print attempts", rules.BlockedActions, out.BlockedActions, "")
	threshold("reloads", "test page reopened or reloaded", rules.Reloads, out.Reloads, "")
	threshold("gap", "longest silence from the page", rules.GapSeconds, out.LongestGap, " s")
	for _, ep := range out.Episodes {
		if ep.OpenAtEnd {
			flag("away-at-end", "the session must not end while the candidate is away from it", fmt.Sprintf("away (%s) from %s until the session ended", ep.Cause, ep.From.Format("15:04:05")))
		}
	}
	if out.SecondBrowser > 0 {
		flag("second-browser", "one access code, one browser", fmt.Sprintf("the code was tried from another browser %d time(s)", out.SecondBrowser))
	}
	if out.LateAnswers > 0 {
		flag("late-answer", "answers are accepted only while time remains", fmt.Sprintf("%d answer(s) refused for arriving after time or after submitting", out.LateAnswers))
	}
	if f.CameraInterval > 0 {
		if strings.HasPrefix(out.Camera, "refused") || strings.HasPrefix(out.Camera, "asked for") || strings.HasPrefix(out.Camera, "stopped") {
			flag("camera", "webcam snapshots were asked for on this paper", "camera "+out.Camera)
		} else if out.Snapshots*2 < out.ExpectedSnapshots {
			flag("camera-few", "webcam snapshots: at least half of those expected", fmt.Sprintf("%d received of about %d expected", out.Snapshots, out.ExpectedSnapshots))
		}
	}
	if extended {
		flag("extended-screen", "one screen", "the browser reported more than one screen attached")
	}
	if unsupported && f.FullscreenAsked {
		flag("no-fullscreen", "the paper asks for fullscreen lockdown", "fullscreen was not possible on this browser (unsupported or refused), so the paper was shown without it")
	}
	return out
}
