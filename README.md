# Self-Hosted Lockdown Online-Test Proctor

A small test engine that a coaching, review or skilling centre runs on its own computer. It delivers timed objective papers in browser fullscreen, logs tab switches and focus loss, takes optional webcam snapshots, scores the objective questions, and writes an integrity report per candidate that flags sessions for a person to review.

Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)**: free, open-source tools for micro and small businesses in India and the Philippines. MSME-721.

## What it does

- **Papers in a plain text format.** Sections, single-answer, multi-answer (`[multi]`) and typed-number (`[numeric]`, with `answer: 9.81 ± 0.05`) questions, and `marks 4 -1` lines. The parser refuses a paper with any slip — a missing key, two keys on a single-answer question, a skipped or repeated question number, a third of a mark — and names the line. It never reads half a paper.
- **A server-side clock.** The start time and deadline are kept on the centre's computer. A reload resumes the same sitting with the time really left. Answers that arrive more than 10 seconds after the deadline, or after submitting, are refused and logged.
- **Browser lockdown and logging.** Questions show only in fullscreen. Copy, cut, paste, right-click and print are blocked and logged. Tab hidden, window blur, fullscreen exit, reload, page close and offline/online are recorded. A browser that refuses fullscreen never traps the candidate: they may carry on, and that is flagged.
- **Optional webcam snapshots.** A 320×240 JPEG at the start and every N seconds (20 to 600). A refused or unavailable camera is recorded and flagged, never silently skipped.
- **One access code, one browser.** A second browser using the same code is refused, and the refusal is logged and flagged. The proctor can release a sitting to a new browser for a candidate whose computer failed, and that is logged too. The release gives the sitting a new session token, so the old browser can no longer save answers beside the new one.
- **Scoring.** Correct earns the question's marks, wrong costs its penalty, and unattempted costs nought. A multi-answer question scores only on the exact set. Numeric answers are compared exactly, as decimals, within an inclusive tolerance. Marks are integer hundredths.
- **The integrity report.** Score by section and by question; each flag with the rule and what was seen; trips away; silences from the page; snapshots; the full event log; key corrections; reviews; and a fixed list of what the browser cannot see. It is printable.
- **Review and corrections.** Reviews ("no concern" / "concern", with name and note) are append-only. A paper locks when its first candidate starts. After that, a wrong key is fixed with a key correction. The correction shows every candidate whose total moves before it is saved, needs a reason, and stays on every report.
- **Results CSV**, with spreadsheet-formula guarding on text cells.

## Who it's for

Coaching centres, review centres (board exams, licensure) and skilling providers running weekly or monthly online tests who cannot justify per-candidate proctoring fees. It needs one computer that candidates' browsers can reach on the local network, or over the internet if you put it there.

## How it could mislead you, and what it does about each

These were written down before the design. Each has tests.

| # | The way it could mislead | What the tool does | Tests |
|---|---|---|---|
| 1 | **A report with no flags read as "this candidate did not cheat."** The page cannot see a phone, a second person or a second device, and a candidate can block the page's script so nothing is reported. | It never says "clean". It says "no flag rule was reached by what the browser observed", and every report lists what it cannot see. A page that never confirms monitoring is flagged. Silence from the page is recorded as a gap and flagged, including the silence from its last word to the end. | `TestNoMonitoringIsFlagged`, `TestTrailingSilenceIsAGap`, `TestSilenceIsRecordedAsAGap` |
| 2 | **Extra time** by reloading, a wrong candidate clock, or answers sent after the end. | Deadline on the server; reload resumes. Answers more than 10 s late are refused and logged. A submit after time stays "time over". | `TestDeadlineIsServerSideAndReloadDoesNotResetIt` |
| 3 | **A wrong score**: a penalty on unattempted questions, float drift (−0.25 × 4), part marks on multi-answer questions, a half-read paper, or a key quietly changed after the test. | Integer hundredths; exact decimals for numeric answers; unattempted = 0; exact-set rule; the parser refuses every slip; the paper locks at first start; key corrections are previewed, given a reason and recorded. Scores are always derived, never stored. | `TestScoreHandWorked`, `TestScoreNegativeTotalAndQuarterMarks`, `TestMultiIsExactSet`, `TestNumericToleranceIsInclusiveAndExact`, `TestParseRefusesEverySlip`, `TestLockedPaperAndKeyCorrection` |
| 4 | **Time away miscounted**: blur and hidden fire together and count twice; the camera prompt before the start counts; the candidate's clock is wrong or changed mid-test; queued events are mistimed. | Trips are merged across blur, hidden, page close and several tabs. Before-start and after-end events are not counted. Each event is placed at the server's receipt time minus how long the page held it, both page times coming from one clock moments apart, so clock error cancels. Trips under one second are dropped. | `TestBlurAndHiddenAreOneEpisode`, `TestBeforeStartAndAfterEndIgnored`, `TestCandidateClockCannotRewriteTimeAway`, `TestCloseAndReopenCountsAwayAndReload`, `TestTwoTabsPresentWhileEitherIs`, `TestSubSecondBlurIsNotAnEpisode` |
| 5 | **The answer key reaching a candidate**, from the proctor console on the same network or a key field in the paper the page receives. | Every proctor call needs the proctor key in a header (not a cookie). The candidate's paper is a separate type with no key fields at all. | `TestProctorAPINeedsTheKey`, `TestCandidatePayloadHasNoKey`, `TestCandidateViewCarriesNoKey` |
| 6 | **The webcam silently off**: plain http on a LAN makes browsers refuse it, or the candidate refuses, and the report just shows no pictures. | The refusal and its reason are logged and flagged. Fewer than half the expected snapshots is flagged. The console warns when the server is not on https. | `TestCameraRefusedAndTooFewSnapshots`, `TestSnapshots` |

Also handled: "saved" is shown only after the server confirms, and "NOT SAVED" otherwise (for example `3,145` is refused with a reason). Duplicate roll numbers are refused even when typed differently, and same-name candidates are pointed out. A damaged or empty data file is refused rather than opened as empty.

## The named rules it implements

This tool implements no regulation. These are the external facts it relies on or prints:

| Rule / fact | Where it is used | Source (checked) |
|---|---|---|
| Browsers expose `getUserMedia` (the camera) only in a secure context: https, or localhost | Camera refusal reason; console warning; `-tls-cert` / `-tls-key` flags | [MDN, MediaDevices.getUserMedia()](https://developer.mozilla.org/en-US/docs/Web/API/MediaDevices/getUserMedia), 28 Dec 2026 |
| Chrome throttles timers of a page hidden for 5 minutes to one wake-up per minute | Minimum silence threshold of 75 s (heartbeat 15 s) | [Chrome for Developers, "Heavy throttling of chained JS timers beginning in Chrome 88"](https://developer.chrome.com/blog/timer-throttling-in-chrome-88), 29 Dec 2026 |
| Digital Personal Data Protection Act, 2023 (India): section 5 Notice, section 6 Consent | Named on the Setup tab and in the docs as a law to check; the candidate sees what is recorded before starting | [India Code, Act 22 of 2023 (PDF)](https://www.indiacode.nic.in/bitstream/123456789/22037/2/a2023-22.pdf), 28 Dec 2026. Section headings only. Commencement: the DPDP Rules, 2025 were notified on 13 November 2025, and secondary sources (for example [Bar & Bench](https://www.barandbench.com/law-firms/view-point/meity-notifies-final-digital-personal-data-protection-rules-2025), checked 29 Dec 2026) put sections 3 to 17, which include 5 and 6, in force 18 months later, around May 2027. **Not checked against the Gazette notification** |
| Data Privacy Act of 2012, Republic Act No. 10173 (Philippines): section 16, rights of the data subject (to be informed) | Same | [National Privacy Commission, Data Privacy Act](https://www.privacy.gov.ph/data-privacy-act/), 28 Dec 2026 |

**Not standards:** the flag thresholds (defaults: 3 trips away, 30 s away, 2 fullscreen exits, 3 blocked actions, 3 reloads, 90 s of silence) and the "fewer than half the expected snapshots" rule are this tool's starting points. They are the proctor's judgment, editable per paper, and they lock with it. The 10-second answer grace is a fixed network allowance.

## Install and run

Go 1.25 or newer; standard library only.

```sh
go build
./self-hosted-lockdown-online-test-proctor -addr 0.0.0.0:8080 -data ./weekly-tests-data.json
```

It prints the proctor address with its key (`http://…/#key=…`; keep it private) and the candidate address (`/take/`). For webcam snapshots from other machines, serve https with `-tls-cert cert.pem -tls-key key.pem`. The certificate is yours to provide, and a self-signed one makes browsers warn first.

Tests: `gofmt -l .`, `go vet ./...`, `go test ./...`.

### Who can read the data

Everything is in one JSON file (`-data`, mode 0600) and webcam images in `<data file>.snapshots/` (folders 0700, files 0600). Image paths use random ids, never names or roll numbers. Anyone with the computer account that runs the tool, or an administrator of that machine, can read them, and so can anyone holding the proctor key through the console. Nothing is sent anywhere: the program makes no outbound connection. Back up the data file after each test. Webcam images can be deleted per candidate; the count received stays on the record.

## Scope and accuracy: what it does not do

- **It cannot detect cheating.** It records what one browser tab can observe about itself and flags sessions against your thresholds for a person to review. It cannot see phones, books, other people, other devices or other screens. Only Chromium reports multiple screens, and only sometimes. A candidate who disables the page's script defeats the logging; that shows as silence, not as an event.
- **The lockdown is a web page.** It cannot stop a candidate leaving fullscreen or switching apps; it hides the questions and records it. On browsers without fullscreen (iPhone Safari), or ones that refuse it, the paper is shown without it, and that is flagged.
- **No image analysis.** Snapshots are pictures for a person to look at.
- **Objective questions only.** No essay or written answers, no part marking on multi-answer questions, no question or option shuffling, no "bonus/drop a question" (use a key correction), and no per-candidate extra time.
- **No accounts or roles.** One proctor key per data file. No rate limiting on access-code guesses; codes are 8 characters from a 31-symbol alphabet (about 8.5 × 10¹¹ combinations).
- **Not built for scale.** It suits a small centre: each answer and each 15-second heartbeat rewrites the single data file.
- **It does not make you compliant** with any privacy law, examination rule or accreditation requirement.

## Licence

MIT. See `LICENSE`.
