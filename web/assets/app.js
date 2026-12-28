/* Lockdown test proctor — the proctor console.
 *
 * Every rule lives in the Go code behind /api: the parser, the scorer, the
 * integrity analysis and the flags. This page only asks and draws, so there
 * is no second copy of any rule to drift out of step with the tested one.
 *
 * Everything typed by a person goes into the page as text, never as markup. */
(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function flash(msg, level) {
    var f = $("flash"); f.textContent = msg || "";
    if (level) f.setAttribute("data-level", level); else f.removeAttribute("data-level");
    f.hidden = !msg;
  }
  function fail(e) { flash(e && e.message ? e.message : String(e), "bad"); }
  function zero(t) { return !t || t.indexOf("0001-") === 0; }
  function when(t) { return zero(t) ? "—" : new Date(t).toLocaleString(); }
  function clock(t) { return zero(t) ? "—" : new Date(t).toLocaleTimeString(); }
  function secs(n) { n = Math.max(0, n | 0); return n >= 60 ? Math.floor(n / 60) + " min " + (n % 60) + " s" : n + " s"; }
  function td(tr, label, content, cls) {
    var c = el("td", cls || "");
    c.setAttribute("data-label", label);
    if (content instanceof Node) c.appendChild(content); else c.textContent = content === undefined ? "" : String(content);
    tr.appendChild(c);
    return c;
  }
  function chip(text, kind) { return el("span", "chip " + (kind || ""), text); }

  /* ---------- the key ---------- */

  var key = "";
  (function () {
    var m = /[#&]key=([0-9a-f]{32})/.exec(location.hash);
    if (m) { key = m[1]; history.replaceState(null, "", location.pathname); }
    else { try { key = sessionStorage.getItem("omsme-proctor-key") || ""; } catch (e) { key = ""; } }
    try { if (key) sessionStorage.setItem("omsme-proctor-key", key); } catch (e) { /* kept in memory only */ }
  })();

  function api(method, path, body, raw) {
    var opts = { method: method, headers: { "X-Proctor-Key": key } };
    if (body !== undefined) { opts.headers["Content-Type"] = "application/json"; opts.body = JSON.stringify(body); }
    return fetch(path, opts).then(function (r) {
      if (r.status === 401) { signOut(); throw new Error("The proctor key was not accepted. Sign in again with the key printed when the tool started."); }
      if (raw && r.ok) return r;
      return r.json().catch(function () { return {}; }).then(function (j) {
        if (!r.ok) { var e = new Error(j.error || ("the tool answered " + r.status)); e.payload = j; throw e; }
        return j;
      });
    });
  }

  function signOut() {
    key = "";
    try { sessionStorage.removeItem("omsme-proctor-key"); } catch (e) { /* nothing kept */ }
    $("signin").hidden = false;
    setEnabled(false);
  }
  $("signin-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    key = $("key").value.trim();
    try { sessionStorage.setItem("omsme-proctor-key", key); } catch (e) { /* memory only */ }
    $("key").value = "";
    start();
  });

  function setEnabled(on) {
    document.querySelectorAll("main .panel input, main .panel textarea, main .panel select, main .panel .btn, #paper").forEach(function (n) { n.disabled = !on; });
    if (!on) {
      ["papers-empty", "cand-empty", "live-empty"].forEach(function (id) { $(id).textContent = "Sign in with the proctor key to see this."; });
    }
  }

  /* ---------- tabs ---------- */

  var tab = "papers";
  document.querySelectorAll("[data-tab]").forEach(function (b) {
    b.addEventListener("click", function () {
      tab = b.getAttribute("data-tab");
      document.querySelectorAll("[data-tab]").forEach(function (x) { x.setAttribute("aria-pressed", String(x === b)); });
      document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + tab; });
      if (key && (tab === "live" || tab === "candidates")) refreshPaper();
    });
  });

  /* ---------- overview and the chosen paper ---------- */

  var overview = null, paper = null, current = "";

  function start() {
    $("candidate-link").value = location.origin + "/take/";
    if (!key) { signOut(); return; }
    api("GET", "/api/p/overview").then(function (o) {
      overview = o;
      $("signin").hidden = true;
      setEnabled(true);
      $("data-file").textContent = o.dataFile;
      $("setup-file").textContent = o.dataFile;
      $("gap-hint").textContent = "at least " + o.minGap + ", or 0";
      drawPapers();
      if (!current && o.papers.length) current = o.papers[o.papers.length - 1].id;
      $("paper").value = current;
      if (current) refreshPaper(); else newPaperForm();
    }).catch(fail);
  }

  function drawPapers() {
    var sel = $("paper"); clear(sel);
    var none = el("option", "", "— no paper yet —"); none.value = ""; sel.appendChild(none);
    var tb = $("papers-table").querySelector("tbody"); clear(tb);
    overview.papers.forEach(function (p) {
      var o = el("option", "", p.title); o.value = p.id; sel.appendChild(o);
      var tr = el("tr");
      td(tr, "Paper", p.title);
      td(tr, "Questions", p.questions + " · " + p.maxMarks + " marks");
      td(tr, "Time", p.minutes + " min");
      td(tr, "Candidates", p.started + " started of " + p.candidates);
      var st = el("span");
      st.appendChild(chip(p.open ? "open for starting" : "closed", p.open ? "ok" : ""));
      st.appendChild(document.createTextNode(" "));
      st.appendChild(chip(p.locked ? "locked " + when(p.lockedAt) : "editable", p.locked ? "warn" : ""));
      td(tr, "State", st);
      var b = el("button", "mini", "Choose"); b.type = "button";
      b.addEventListener("click", function () { current = p.id; $("paper").value = p.id; refreshPaper(); flash("Working on " + p.title + ".", "ok"); });
      td(tr, "", b);
      tb.appendChild(tr);
    });
    $("papers-empty").hidden = overview.papers.length > 0;
    $("papers-empty").textContent = "No papers yet. Write one under \"Write the paper\".";
    sel.value = current;
  }

  $("paper").addEventListener("change", function () {
    current = $("paper").value;
    report = null;
    if (current) refreshPaper(); else newPaperForm();
  });
  $("new-paper").addEventListener("click", function () {
    current = ""; $("paper").value = ""; newPaperForm();
    document.querySelector('[data-tab="write"]').click();
  });

  function refreshPaper() {
    if (!current) return Promise.resolve();
    return api("GET", "/api/p/paper?id=" + encodeURIComponent(current)).then(function (p) {
      paper = p;
      fillWrite(); drawCandidates(); drawLive(); fillReportSelect();
    }).catch(fail);
  }

  /* ---------- write ---------- */

  var RULES = ["awayEpisodes", "awaySeconds", "fullscreenExits", "blockedActions", "reloads", "gapSeconds"];

  function newPaperForm() {
    paper = null;
    $("write-title").textContent = "Write a new paper";
    $("w-title").value = ""; $("w-minutes").value = "60"; $("w-camera").value = "0"; $("w-fullscreen").checked = true;
    $("w-source").value = "";
    RULES.forEach(function (r) { $("r-" + r).value = overview ? overview.defaults[r] : ""; });
    lockForm(false);
    clear($("w-preview")); $("w-preview").appendChild(el("p", "empty", "Nothing saved yet."));
    clear($("w-errors"));
    $("key-fix").hidden = true;
    drawCandidates(); drawLive(); fillReportSelect();
    cameraWarn();
  }

  function lockForm(locked) {
    ["w-title", "w-minutes", "w-camera", "w-fullscreen", "w-source", "w-save"].concat(RULES.map(function (r) { return "r-" + r; }))
      .forEach(function (id) { $(id).disabled = locked; });
  }

  function fillWrite() {
    var b = paper.brief;
    $("write-title").textContent = "Paper: " + b.title;
    $("w-title").value = b.title; $("w-minutes").value = b.minutes; $("w-camera").value = b.cameraSeconds;
    $("w-fullscreen").checked = b.fullscreen; $("w-source").value = paper.source;
    RULES.forEach(function (r) { $("r-" + r).value = b.rules[r]; });
    lockForm(b.locked);
    var note = $("locked-note");
    note.hidden = !b.locked;
    note.textContent = b.locked ? "A candidate started this paper at " + when(b.lockedAt) + ", so its questions, timing, proctoring settings and flag rules are fixed as shown. The text below is as it was typed; key corrections listed under it override it." : "";
    $("key-fix").hidden = !b.locked;
    drawPreview(); drawCorrections(); cameraWarn();
  }

  function cameraWarn() { $("camera-warn").hidden = !(overview && !overview.tls && Number($("w-camera").value) > 0); }
  $("w-camera").addEventListener("input", cameraWarn);

  function drawPreview() {
    var root = $("w-preview"); clear(root);
    paper.sections.forEach(function (s) {
      root.appendChild(el("h4", "", s.name));
      s.questions.forEach(function (q) {
        var box = el("div", "qprev");
        var h = el("div", "qh");
        h.appendChild(el("b", "", "Q" + q.number));
        h.appendChild(chip(q.kind));
        h.appendChild(el("span", "", "+" + q.marks + (q.negative !== "0" ? " / −" + q.negative : " / no penalty")));
        box.appendChild(h);
        box.appendChild(el("div", "qt", q.text));
        if (q.kind === "numeric") {
          box.appendChild(el("p", "", "Key: " + q.numKey + (q.tolerance && q.tolerance !== "0" ? " ± " + q.tolerance + " (inclusive)" : " exactly")));
        } else {
          var ol = el("ol");
          q.options.forEach(function (o, i) {
            var right = q.key.indexOf(i) >= 0;
            ol.appendChild(el("li", right ? "key" : "", "(" + String.fromCharCode(97 + i) + ") " + o + (right ? "  ← key" : "")));
          });
          box.appendChild(ol);
        }
        root.appendChild(box);
      });
    });
  }

  $("w-save").addEventListener("click", function () {
    var blank = RULES.filter(function (r) { return $("r-" + r).value.trim() === ""; });
    if (blank.length) { flash("Give every flag threshold a number. 0 switches a rule off; a blank box is not the default.", "bad"); return; }
    var rules = {};
    RULES.forEach(function (r) { rules[r] = Number($("r-" + r).value) || 0; });
    var body = { id: paper ? paper.brief.id : "", title: $("w-title").value, minutes: Number($("w-minutes").value) || 0, source: $("w-source").value,
      rules: rules, cameraSeconds: Number($("w-camera").value) || 0, fullscreen: $("w-fullscreen").checked };
    clear($("w-errors"));
    api("POST", "/api/p/paper", body).then(function (r) {
      current = r.id;
      flash("Paper saved and checked: every question has a key and its marks.", "ok");
      return api("GET", "/api/p/overview").then(function (o) { overview = o; drawPapers(); return refreshPaper(); });
    }).catch(function (e) {
      fail(e);
      (e.payload && e.payload.lines || []).forEach(function (l) {
        $("w-errors").appendChild(el("li", "", (l.line ? "Line " + l.line + ": " : "") + l.message));
      });
    });
  });

  /* key corrections */
  var previewed = null;
  function keyBody(apply) {
    return { paper: current, number: Number($("k-number").value) || 0, key: $("k-key").value, reason: $("k-reason").value, apply: apply };
  }
  ["k-number", "k-key"].forEach(function (id) { $(id).addEventListener("input", function () { previewed = null; $("k-apply").disabled = true; }); });
  $("k-preview").addEventListener("click", function () {
    var body = keyBody(false);
    api("POST", "/api/p/key", body).then(function (c) {
      previewed = body.number + "|" + body.key;
      var box = $("k-result"); clear(box);
      box.appendChild(el("p", "", "Question " + c.number + ": key " + c.old + " → " + c.new + ". " +
        (c.changed.length ? c.changed.length + " candidate(s) would change:" : "No candidate's total changes.")));
      if (c.changed.length) {
        var ul = el("ul");
        c.changed.forEach(function (x) { ul.appendChild(el("li", "", x.roll + " " + x.name + ": " + x.old + " → " + x.new)); });
        box.appendChild(ul);
      }
      $("k-apply").disabled = false;
    }).catch(fail);
  });
  $("k-apply").addEventListener("click", function () {
    var body = keyBody(true);
    if (previewed !== body.number + "|" + body.key) { flash("Show who the correction changes first.", "bad"); return; }
    api("POST", "/api/p/key", body).then(function () {
      flash("Key corrected and recorded.", "ok");
      clear($("k-result")); $("k-apply").disabled = true; previewed = null;
      $("k-key").value = ""; $("k-reason").value = "";
      return refreshPaper();
    }).catch(fail);
  });

  function drawCorrections() {
    var box = $("k-history"); clear(box);
    if (!paper.corrections.length) return;
    box.appendChild(el("h4", "", "Corrections made"));
    var ul = el("ul");
    paper.corrections.forEach(function (c) {
      ul.appendChild(el("li", "", when(c.at) + " — question " + c.number + ": " + c.old + " → " + c.new + " (" + c.reason + "); moved " + c.changed.length + " candidate(s) at the time"));
    });
    box.appendChild(ul);
  }

  /* ---------- candidates ---------- */

  function drawCandidates() {
    var tb = $("cand-table").querySelector("tbody"); clear(tb);
    var list = paper ? paper.candidates : [];
    list.forEach(function (c) {
      var tr = el("tr");
      td(tr, "Roll", c.roll); td(tr, "Name", c.name);
      td(tr, "Access code", c.code, "mono");
      td(tr, "Status", c.status + (c.released ? " · released to a new browser" : ""));
      tb.appendChild(tr);
    });
    $("cand-empty").hidden = list.length > 0;
    $("cand-empty").textContent = paper ? "No candidates on this paper." : "Save a paper first.";
    var open = paper && paper.brief.open;
    $("c-open").textContent = open ? "Close the paper to new starts" : "Open the paper for starting";
  }

  $("c-add").addEventListener("click", function () {
    if (!current) { flash("Save the paper first.", "bad"); return; }
    api("POST", "/api/p/candidates", { paper: current, lines: $("c-lines").value }).then(function (r) {
      var box = $("c-result"); clear(box);
      box.appendChild(el("p", r.refused.length ? "note" : "hint", r.added + " added" + (r.refused.length ? ", " + r.refused.length + " refused:" : ".")));
      [["refused", r.refused], ["lookLike", r.lookLike]].forEach(function (pair) {
        if (!pair[1].length) return;
        if (pair[0] === "lookLike") box.appendChild(el("p", "hint", "Look-alikes, added — check them:"));
        var ul = el("ul");
        pair[1].forEach(function (m) { ul.appendChild(el("li", "", m)); });
        box.appendChild(ul);
      });
      if (!r.refused.length) $("c-lines").value = "";
      return refreshPaper();
    }).catch(fail);
  });

  $("c-open").addEventListener("click", function () {
    if (!paper) return;
    api("POST", "/api/p/open", { paper: current, open: !paper.brief.open }).then(function (r) {
      flash(r.open ? "Open: candidates can start now." : "Closed to new starts. Sittings already running carry on to their own deadlines.", "ok");
      return api("GET", "/api/p/overview").then(function (o) { overview = o; drawPapers(); return refreshPaper(); });
    }).catch(fail);
  });

  $("c-print").addEventListener("click", function () {
    if (!paper || !paper.candidates.length) { flash("No candidates to print.", "bad"); return; }
    var box = el("div"); box.id = "slips";
    paper.candidates.forEach(function (c) {
      var s = el("div", "slip");
      s.appendChild(el("b", "", paper.brief.title));
      s.appendChild(el("div", "", c.roll + " · " + c.name));
      s.appendChild(el("div", "mono big", c.code));
      s.appendChild(el("div", "hint", "Open " + location.origin + "/take/ and type this code. It works in one browser only."));
      box.appendChild(s);
    });
    document.body.appendChild(box);
    document.body.classList.add("printing-slips");
    window.print();
    document.body.classList.remove("printing-slips");
    box.remove();
  });

  /* ---------- live ---------- */

  function drawLive() {
    var tb = $("live-table").querySelector("tbody"); clear(tb);
    var list = paper ? paper.candidates : [];
    var counts = { "not started": 0, "in progress": 0, "submitted": 0, "time over": 0, flagged: 0 };
    list.forEach(function (c) {
      counts[c.status.indexOf("time over") === 0 ? "time over" : c.status]++;
      if (c.flags.length) counts.flagged++;
      var tr = el("tr", c.flags.length ? "flagged" : "");
      var who = el("span"); who.appendChild(el("b", "", c.name)); who.appendChild(el("span", "sub2", c.roll));
      td(tr, "Candidate", who);
      td(tr, "Status", c.status);
      td(tr, "Time left", c.status === "in progress" ? secs(c.remaining) : "—", "num");
      var heard = td(tr, "Last heard", c.status === "in progress" ? secs(c.lastHeard) + " ago" : "—", "num");
      if (c.status === "in progress" && c.lastHeard >= 45) heard.appendChild(chip("silent", "bad"));
      td(tr, "Answered", c.status === "not started" ? "—" : c.answered, "num");
      td(tr, "Score", c.status === "not started" ? "—" : c.score + " / " + paper.brief.maxMarks, "num");
      var f = el("span");
      if (c.status === "not started") f.textContent = "—";
      else if (!c.flags.length) f.textContent = "no rule reached";
      else c.flags.forEach(function (x) { f.appendChild(chip(x, "bad")); f.appendChild(document.createTextNode(" ")); });
      td(tr, "Flags", f);
      td(tr, "Review", c.review || (c.flags.length ? "not yet reviewed" : "—"));
      var b = el("button", "mini", "Report"); b.type = "button";
      b.disabled = c.status === "not started";
      b.addEventListener("click", function () { $("r-cand").value = c.id; loadReport(); document.querySelector('[data-tab="report"]').click(); });
      td(tr, "", b);
      tb.appendChild(tr);
    });
    $("live-empty").hidden = list.length > 0;
    $("live-empty").textContent = paper ? "No candidates on this paper." : "Save a paper first.";
    var cs = $("live-counts"); clear(cs);
    Object.keys(counts).forEach(function (k) {
      var c = el("div", "c"); c.appendChild(el("div", "n", counts[k])); c.appendChild(el("div", "l", k === "flagged" ? "flagged for review" : k)); cs.appendChild(c);
    });
  }
  setInterval(function () { if (key && tab === "live" && current && !document.hidden) refreshPaper(); }, 10000);
  $("live-refresh").addEventListener("click", function () { refreshPaper(); });

  $("csv").addEventListener("click", function () {
    if (!current) return;
    api("GET", "/api/p/results.csv?paper=" + encodeURIComponent(current), undefined, true).then(function (r) { return r.blob(); }).then(function (blob) {
      var a = el("a"); a.href = URL.createObjectURL(blob);
      a.download = "results-" + (paper.brief.title.replace(/[^A-Za-z0-9]+/g, "-").replace(/^-|-$/g, "") || "paper") + ".csv";
      document.body.appendChild(a); a.click(); a.remove();
      setTimeout(function () { URL.revokeObjectURL(a.href); }, 5000);
    }).catch(fail);
  });

  /* ---------- report ---------- */

  var report = null, objectURLs = [];

  function fillReportSelect() {
    var sel = $("r-cand"), keep = sel.value; clear(sel);
    var o = el("option", "", "— choose a candidate —"); o.value = ""; sel.appendChild(o);
    (paper ? paper.candidates : []).forEach(function (c) {
      if (c.status === "not started") return;
      var x = el("option", "", c.roll + " · " + c.name + (c.flags.length ? " · flagged" : "")); x.value = c.id; sel.appendChild(x);
    });
    sel.value = keep;
    if (sel.value !== keep) sel.value = "";
  }
  $("r-cand").addEventListener("change", loadReport);

  function loadReport() {
    var id = $("r-cand").value;
    objectURLs.forEach(URL.revokeObjectURL); objectURLs = [];
    if (!id) { report = null; clear($("report")); $("report").appendChild(el("p", "empty", "Choose a candidate who has started the paper.")); $("review-box").hidden = true; return; }
    api("GET", "/api/p/report?paper=" + encodeURIComponent(current) + "&candidate=" + encodeURIComponent(id)).then(function (r) {
      report = r; drawReport(); $("review-box").hidden = false;
    }).catch(fail);
  }

  function factList(pairs) {
    var dl = el("dl", "facts");
    pairs.forEach(function (p) { var d = el("div"); d.appendChild(el("dt", "", p[0])); d.appendChild(el("dd", "", p[1])); dl.appendChild(d); });
    return dl;
  }

  function table(head, rows, label) {
    var wrap = el("div", "tablewrap"); wrap.tabIndex = 0;
    if (label) wrap.setAttribute("aria-label", label);
    var t = el("table", "list"), th = el("thead"), hr = el("tr");
    head.forEach(function (h) { hr.appendChild(el("th", "", h)); });
    th.appendChild(hr); t.appendChild(th);
    var tb = el("tbody");
    rows.forEach(function (r) { var tr = el("tr"); r.forEach(function (c, i) { td(tr, head[i], c, typeof c === "number" ? "num" : ""); }); tb.appendChild(tr); });
    t.appendChild(tb); wrap.appendChild(t);
    return wrap;
  }

  function drawReport() {
    var r = report, root = $("report"); clear(root);
    var g = r.integrity;
    root.appendChild(el("h3", "", r.name + " · roll " + r.roll + " — " + r.paper.title));
    root.appendChild(factList([
      ["Status", r.status], ["Started", when(r.startedAt)], ["Deadline", when(r.deadline)], ["Submitted", when(r.submittedAt)],
      ["Score", r.result.awarded + " of " + r.result.max], ["Report made", when(r.now)]
    ]));

    var v = el("div", "verdict " + (g.flags.length ? "flagged" : "quiet"));
    v.appendChild(el("p", "v", g.flags.length ? g.flags.length + " flag(s) — a person should review this session" : "No flag rule was reached by what the browser observed"));
    v.appendChild(el("p", "hint", g.flags.length
      ? "A flag is a reason to look, not a finding of cheating. Each one names the rule you set and what was seen."
      : "This is not a finding that the candidate worked alone. See what this report cannot see, below."));
    if (g.flags.length) {
      var ul = el("ul", "flags");
      g.flags.forEach(function (f) { var li = el("li"); li.appendChild(el("b", "", f.rule)); li.appendChild(document.createTextNode(" — seen: " + f.observed)); ul.appendChild(li); });
      v.appendChild(ul);
    }
    if (g.rulesOff.length) v.appendChild(el("p", "hint", "Rules switched off on this paper: " + g.rulesOff.join(", ") + "."));
    root.appendChild(v);

    root.appendChild(el("h4", "", "What this report cannot see"));
    var cs = el("ul", "cannot");
    g.cannotSee.forEach(function (c) { cs.appendChild(el("li", "", c)); });
    root.appendChild(cs);

    root.appendChild(el("h4", "", "Observed"));
    root.appendChild(factList([
      ["Times away", g.awayCount], ["Total away", secs(g.awaySeconds)], ["Longest away", secs(g.longestAway)],
      ["Fullscreen exits", g.fullscreenExits], ["Blocked actions", g.blockedActions], ["Reloads / reopened", g.reloads],
      ["Longest silence", secs(g.longestGap)], ["Second-browser tries", g.secondBrowser], ["Late answers refused", g.lateAnswers],
      ["Monitoring confirmed", g.monitorStarted ? "yes" : "NO"], ["Camera", g.camera],
      ["Snapshots", r.paper.cameraSeconds ? g.snapshots + " received of about " + g.expectedSnapshots + " expected" : "not asked for"]
    ]));
    if (g.eventsAfterEnd) root.appendChild(el("p", "hint", g.eventsAfterEnd + " page event(s) after the session ended were not counted."));

    if (g.episodes.length) {
      root.appendChild(el("h4", "", "Time away from the test"));
      root.appendChild(table(["From", "To", "Length", "Why"], g.episodes.map(function (e) {
        return [clock(e.from), clock(e.to), secs(e.seconds), e.cause + (e.openAtEnd ? " — still away when the session ended" : "")];
      }), "Time away"));
    }
    if (g.gaps.length) {
      root.appendChild(el("h4", "", "Silences from the page"));
      root.appendChild(el("p", "hint", "Nothing reached the server for this long. A browser slows a hidden tab, so short silences during time away are expected; a long one means the page was closed, offline or stopped."));
      root.appendChild(table(["From", "To", "Length"], g.gaps.map(function (x) { return [clock(x.from), x.live ? "still silent" : clock(x.to), secs(x.seconds)]; }), "Silences"));
    }

    root.appendChild(el("h4", "", "Score by section"));
    root.appendChild(table(["Section", "Marks", "Out of", "Right", "Wrong", "Unattempted", "Unreadable"], r.result.sections.map(function (s) {
      return [s.name, s.awarded, s.max, s.correct, s.wrong, s.unattempted, s.unreadable];
    }), "Score by section"));
    root.appendChild(el("p", "hint", "Right: full marks. Wrong: minus the penalty. Unattempted: nought, never a penalty. A [multi] question is right only on the exact set. Scored against the key as it stands now" + (r.corrections.length ? ", after " + r.corrections.length + " key correction(s) listed below." : ".")));
    var qd = el("details", "assumptions"); qd.appendChild(el("summary", "", "Every question"));
    qd.appendChild(table(["Q", "Section", "Given", "Key", "Outcome", "Marks"], r.result.questions.map(function (q) { return [q.number, q.section, q.given || "—", q.key, q.outcome, q.awarded]; }), "Every question"));
    root.appendChild(qd);

    if (r.corrections.length) {
      root.appendChild(el("h4", "", "Key corrections applied"));
      var cl = el("ul");
      r.corrections.forEach(function (c) { cl.appendChild(el("li", "", when(c.at) + " — Q" + c.number + ": " + c.old + " → " + c.new + " (" + c.reason + ")")); });
      root.appendChild(cl);
    }

    if (r.paper.cameraSeconds) {
      root.appendChild(el("h4", "", "Webcam snapshots"));
      if (!r.snapshots.length) root.appendChild(el("p", "empty", g.snapshots ? "The images were deleted; " + g.snapshots + " had been received." : "None on disk."));
      var grid = el("div", "shots");
      r.snapshots.forEach(function (n) {
        var fig = el("figure"), img = el("img"); img.alt = "Snapshot " + n + " of " + r.name;
        fig.appendChild(img); fig.appendChild(el("figcaption", "", "#" + n)); grid.appendChild(fig);
        api("GET", "/api/p/snapshot?paper=" + encodeURIComponent(current) + "&candidate=" + encodeURIComponent($("r-cand").value) + "&n=" + n, undefined, true)
          .then(function (res) { return res.blob(); }).then(function (b) { var u = URL.createObjectURL(b); objectURLs.push(u); img.src = u; })
          .catch(function () { fig.appendChild(el("span", "", " (could not load)")); });
      });
      root.appendChild(grid);
    }

    root.appendChild(el("h4", "", "Reviews"));
    if (!r.reviews.length) root.appendChild(el("p", "empty", "Not reviewed yet."));
    else {
      var rl = el("ul");
      r.reviews.forEach(function (x) { rl.appendChild(el("li", "", when(x.at) + " — " + r.decisions[x.decision] + " by " + x.by + ": " + x.note)); });
      root.appendChild(rl);
    }

    root.appendChild(el("h4", "", "Rules in force (locked with the paper)"));
    var ru = r.paper.rules;
    root.appendChild(el("p", "hint", "Flag at: " + [["times away", ru.awayEpisodes], ["seconds away", ru.awaySeconds], ["fullscreen exits", ru.fullscreenExits],
      ["blocked actions", ru.blockedActions], ["reloads", ru.reloads], ["seconds of silence", ru.gapSeconds]]
      .map(function (p) { return p[1] ? p[1] + " " + p[0] : p[0] + " off"; }).join(" · ") + ". Fullscreen lockdown " + (r.paper.fullscreen ? "on" : "off") + "."));

    var ed = el("details", "assumptions"); ed.appendChild(el("summary", "", "Full event log (" + r.events.length + ")"));
    ed.appendChild(el("p", "hint", "\"page\" events are what the candidate's page reported; \"server\" events the server wrote itself. Times are the server's estimate of when each happened."));
    ed.appendChild(table(["#", "Time", "From", "Event", "Detail"], r.events.map(function (e) {
      return [e.seq, clock(zero(e.at) ? e.serverAt : e.at), e.source, e.label || e.kind, e.detail || ""];
    }), "Event log"));
    root.appendChild(ed);
  }

  function candRef() { return { paper: current, candidate: $("r-cand").value }; }

  $("rv-save").addEventListener("click", function () {
    var body = candRef(); body.decision = $("rv-decision").value; body.note = $("rv-note").value; body.by = $("rv-by").value;
    api("POST", "/api/p/review", body).then(function () {
      flash("Review added.", "ok"); $("rv-note").value = ""; $("rv-decision").value = "";
      loadReport(); refreshPaper();
    }).catch(fail);
  });
  $("r-print").addEventListener("click", function () { window.print(); });
  var armed = {};
  function twice(id, msg, fn) {
    $(id).addEventListener("click", function () {
      if (armed[id] !== $("r-cand").value) { armed[id] = $("r-cand").value; flash(msg, "bad"); return; }
      armed[id] = null; fn();
    });
  }
  twice("r-release", "Release lets this candidate's sitting continue in a different browser, with their answers and remaining time, and is written into their log. Press again to release.", function () {
    api("POST", "/api/p/release", candRef()).then(function () { flash("Released: the next browser to use this access code continues the sitting.", "ok"); loadReport(); }).catch(fail);
  });
  twice("r-delimg", "This deletes the webcam images for this candidate from disk for good. The count received stays on the report. Press again to delete.", function () {
    api("POST", "/api/p/snapshots/delete", candRef()).then(function () { flash("Images deleted.", "ok"); loadReport(); }).catch(fail);
  });

  start();
})();
