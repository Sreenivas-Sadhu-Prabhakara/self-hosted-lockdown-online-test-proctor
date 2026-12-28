/* The candidate's test page.
 *
 * The server owns the clock, the questions and the score; this page shows the
 * paper, saves each answer as it is given, and reports what it can observe
 * about itself. It says "saved" only after the server has said so, and it says
 * "not saved" loudly whenever that is the truth.
 *
 * All text goes into the page through textContent, never as markup. */
(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };
  var KEY_BROWSER = "omsme-proctor-browser", KEY_CODE = "omsme-proctor-code";

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function randomId(bytes) {
    var a = new Uint8Array(bytes);
    crypto.getRandomValues(a);
    return Array.prototype.map.call(a, function (b) { return ("0" + b.toString(16)).slice(-2); }).join("");
  }
  function store(k, v) { try { if (v === null) localStorage.removeItem(k); else localStorage.setItem(k, v); } catch (e) { /* private mode: resume will need the code again */ } }
  function load(k) { try { return localStorage.getItem(k); } catch (e) { return null; } }

  var browser = load(KEY_BROWSER);
  if (!browser) { browser = "b-" + randomId(16); store(KEY_BROWSER, browser); }
  var page = "p-" + randomId(6);        // this load of the page
  var code = load(KEY_CODE) || "";
  var token = "", info = null;
  var monitoring = false, finished = false, wantFs = false;
  var queue = [], flushing = false;
  var deadline = 0;                     // performance.now() at which time is up
  var answers = {};                     // number -> {inflight, dirty, state, msg}
  var questions = [];
  var camStream = null, camTimer = 0;

  function flash(msg) { var f = $("flash"); f.textContent = msg || ""; f.hidden = !msg; }
  function show(id) {
    ["s-code", "s-consent", "s-paper", "s-done"].forEach(function (s) { $(s).hidden = s !== id; });
    $("topbar").hidden = id === "s-paper";
  }

  function api(path, body, extra) {
    var opts = { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) };
    if (token) opts.headers["X-Session"] = token;
    if (extra) Object.keys(extra).forEach(function (k) { opts[k] = extra[k]; });
    return fetch(path, opts).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (j) {
        if (!r.ok) { var e = new Error(j.error || ("the server answered " + r.status)); e.status = r.status; throw e; }
        return j;
      });
    });
  }

  /* ---------- 1 and 2: code, then what is recorded ---------- */

  function peek(c) {
    flash("");
    return api("/api/t/start", { code: c, browser: browser, peek: true }).then(function (p) {
      code = c; store(KEY_CODE, c); info = p;
      if (p.status === "submitted" || p.status.indexOf("time over") === 0) return done(p.status);
      wantFs = !!p.fullscreen;
      $("c-title").textContent = p.status === "in progress" ? "Continue: " + p.title : p.title;
      $("c-who").textContent = p.name + " · roll " + p.roll;
      $("c-time").textContent = p.status === "in progress"
        ? "Your test is already running: about " + Math.max(0, Math.round(p.remainingMs / 60000)) + " minute(s) left. Your saved answers are kept."
        : p.minutes + " minutes, starting the moment you press Start. The clock is on the centre's computer, so it keeps running if you close this page.";
      var rec = $("c-records"); rec.textContent = "";
      [
        "when this tab is hidden, or the window loses focus (another tab, window or app in front), and for how long",
        p.fullscreen ? "when you leave fullscreen — the questions are hidden until you return" : "",
        "attempts to copy, cut, paste, right-click or print (these are also blocked)",
        "when this page closes, reloads or loses its connection",
        "each answer you save, with the time it reached the centre",
        p.cameraSeconds ? "a small webcam picture when you start and about every " + p.cameraSeconds + " seconds after, if you allow the camera" : ""
      ].forEach(function (t) { if (t) rec.appendChild(el("li", "", t)); });
      var note = $("c-camnote");
      note.hidden = !p.cameraSeconds;
      if (p.cameraSeconds) {
        note.textContent = window.isSecureContext && navigator.mediaDevices
          ? "Your browser will ask to use the camera. If you refuse, the test still runs, and the refusal is recorded for the proctor."
          : "Your centre asked for webcam pictures, but this page was not opened over a secure (https) address, so your browser will not allow the camera. The test still runs; the proctor will see that no pictures were possible.";
      }
      $("c-go").textContent = p.status === "in progress" ? "Continue the test" : "I understand — start the test";
      show("s-consent");
    }).catch(function (e) {
      if (e.status === 404) { store(KEY_CODE, null); code = ""; }
      show("s-code"); flash(e.message);
    });
  }

  $("code-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var c = $("code").value.trim();
    if (c) peek(c);
  });
  $("c-back").addEventListener("click", function () { store(KEY_CODE, null); code = ""; show("s-code"); });

  function fsSupported() { return !!(document.fullscreenEnabled && document.documentElement.requestFullscreen); }
  var fsRefused = "", fsWaived = false;
  function enterFs() {
    if (!wantFs || !fsSupported() || document.fullscreenElement) return Promise.resolve();
    return document.documentElement.requestFullscreen().then(function () { fsRefused = ""; gate(); }, function (e) {
      // A browser may refuse fullscreen. The candidate must never be trapped behind the gate for it.
      fsRefused = (e && e.message) || "refused";
      gate();
    });
  }

  $("c-go").addEventListener("click", function () {
    $("c-go").disabled = true;
    var fs = enterFs(); // inside the click, so the browser allows it
    api("/api/t/start", { code: code, browser: browser }).then(function (s) {
      if (s.status !== "in progress") return done(s.status);
      token = s.token; info = s;
      return fs.then(function () { return startCamera(); }).then(function () { begin(s); });
    }).catch(function (e) {
      if (document.fullscreenElement) document.exitFullscreen();
      flash(e.message);
    }).then(function () { $("c-go").disabled = false; });
  });

  /* ---------- monitoring ---------- */

  function record(kind, detail) {
    if (!monitoring || finished) return;
    queue.push({ kind: kind, at: Date.now(), page: page, detail: detail || "" });
    flush();
  }

  function setNet(ok, text) {
    var n = $("net");
    n.textContent = text;
    n.className = "net chip " + (ok ? "ok" : "bad");
  }

  function flush(keepalive) {
    if (flushing || !token) return;
    flushing = true;
    var batch = queue.slice(0, 200);
    api("/api/t/events", { events: batch, sentAt: Date.now() }, keepalive ? { keepalive: true } : null).then(function (r) {
      queue.splice(0, batch.length);
      syncClock(r.remainingMs);
      setNet(true, "connected · answers and records reaching the centre");
      retryAnswers();
      if (r.status !== "in progress") done(r.status);
    }).catch(function (e) {
      if (e.status === 400) { queue.splice(0, batch.length); } // the server refused the batch itself; resending it would only repeat that
      setNet(false, "NOT CONNECTED — " + queue.length + " record(s) and " + unsaved().length + " answer(s) waiting; keep working, they are sent when the connection returns");
    }).then(function () {
      flushing = false;
      if (queue.length && navigator.onLine !== false) setTimeout(flush, 1000);
    });
  }

  function begin(s) {
    questions = s.questions;
    renderPaper(s);
    syncClock(s.remainingMs);
    show("s-paper");
    monitoring = true;
    var caps = "fullscreen=" + (fsSupported() ? (document.fullscreenElement ? "on" : "off") : "unsupported") + " camera=" + (camStream ? "on" : (info.cameraSeconds ? "off" : "not-asked"));
    record("page-load", "");
    record("monitor-on", caps);
    if (wantFs && !fsSupported()) record("fs-unsupported", navigator.userAgent.slice(0, 120));
    if (document.hidden) record("hidden", "already hidden at start");
    if (!document.hasFocus()) record("blur", "no focus at start");
    if (camStream) record("camera-on", ""); else if (camRefusal) record("camera-refused", camRefusal);
    if (window.screen && "isExtended" in window.screen) {
      if (window.screen.isExtended) record("screen-extended", "");
      window.screen.addEventListener && window.screen.addEventListener("change", function () { if (window.screen.isExtended) record("screen-extended", "changed during the test"); });
    }
    gate();
    setInterval(function () { flush(); }, (s.heartbeatSeconds || 15) * 1000);
    setInterval(tick, 250);
    if (camStream) {
      var v = $("cam");
      if (v.videoWidth) snap(); else v.addEventListener("loadeddata", snap, { once: true }); // the first picture waits for the first frame
      camTimer = setInterval(snap, info.cameraSeconds * 1000);
    }
  }

  document.addEventListener("visibilitychange", function () { record(document.hidden ? "hidden" : "visible"); });
  window.addEventListener("blur", function () { record("blur"); });
  window.addEventListener("focus", function () { record("focus"); });
  document.addEventListener("fullscreenchange", function () {
    if (!monitoring || finished) return;
    record(document.fullscreenElement ? "fs-enter" : "fs-exit");
    gate();
  });
  ["copy", "cut", "paste", "contextmenu"].forEach(function (t) {
    document.addEventListener(t, function (e) { if (monitoring && !finished) { e.preventDefault(); record(t); } });
  });
  window.addEventListener("beforeprint", function () { record("print"); });
  window.addEventListener("offline", function () { record("offline"); setNet(false, "NOT CONNECTED — keep working; answers are sent when the connection returns"); });
  window.addEventListener("online", function () { record("online"); flush(); });
  window.addEventListener("pagehide", function () { record("page-hide"); flushing = false; flush(true); });

  function gate() {
    var hide = monitoring && !finished && wantFs && fsSupported() && !fsWaived && !document.fullscreenElement;
    $("gate").hidden = !hide;
    $("paper").hidden = hide;
    $("gate-text").textContent = fsRefused
      ? "Your browser refused to go fullscreen (" + fsRefused + "). Try again, or carry on without fullscreen — that is recorded for the proctor, and your time is still running."
      : "This test runs in fullscreen. Leaving fullscreen has been recorded. Return to fullscreen to carry on; your time is still running.";
    $("gate-skip").hidden = !fsRefused;
  }
  $("gate-btn").addEventListener("click", function () { enterFs(); });
  $("gate-skip").addEventListener("click", function () {
    fsWaived = true;
    record("fs-unsupported", "the browser refused fullscreen (" + fsRefused + "); the candidate carried on without it");
    gate();
  });

  /* ---------- camera ---------- */

  var camRefusal = "";
  function startCamera() {
    if (!info.cameraSeconds) return Promise.resolve();
    if (!window.isSecureContext || !navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
      camRefusal = "page not served over https, so the browser does not offer the camera";
      return Promise.resolve();
    }
    var ask = navigator.mediaDevices.getUserMedia({ video: { width: 320, height: 240, facingMode: "user" }, audio: false }).then(function (stream) {
      camStream = stream;
      var v = $("cam"); v.srcObject = stream; v.hidden = false;
      stream.getVideoTracks().forEach(function (t) { t.addEventListener("ended", function () { record("camera-lost", "the camera track ended"); camStream = null; $("cam").hidden = true; }); });
    }).catch(function (e) { camRefusal = (e && e.name) || "refused"; });
    var wait = new Promise(function (res) { setTimeout(function () { if (!camStream && !camRefusal) camRefusal = "no answer to the camera prompt within 20 s"; res(); }, 20000); });
    return Promise.race([ask, wait]);
  }

  function snap() {
    if (!camStream || finished) return;
    var v = $("cam");
    if (!v.videoWidth) return;
    var c = document.createElement("canvas");
    c.width = 320; c.height = 240;
    c.getContext("2d").drawImage(v, 0, 0, 320, 240);
    c.toBlob(function (blob) {
      if (!blob) return;
      fetch("/api/t/snapshot", { method: "POST", headers: { "Content-Type": "image/jpeg", "X-Session": token }, body: blob }).catch(function () { /* missing pictures show on the proctor's report as fewer than expected */ });
    }, "image/jpeg", 0.6);
  }

  /* ---------- the clock ---------- */

  function syncClock(ms) { if (typeof ms === "number") deadline = performance.now() + ms; }
  function tick() {
    if (finished) return;
    var left = Math.max(0, deadline - performance.now());
    var s = Math.floor(left / 1000);
    var h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60;
    var c = $("clock");
    c.textContent = (h ? h + ":" + ("0" + m).slice(-2) : m) + ":" + ("0" + sec).slice(-2) + " left";
    c.className = "clock" + (s < 300 ? " low" : "");
    if (left <= 0) done("time over, not submitted");
  }

  /* ---------- the paper ---------- */

  function renderPaper(s) {
    var root = $("paper"); root.textContent = "";
    root.appendChild(el("h1", "", s.title));
    root.appendChild(el("p", "hint", s.name + " · roll " + s.roll + " · each answer is saved to the centre as you give it; a question shows 'saved' only once the centre has it."));
    var given = {};
    s.answers.forEach(function (a) { given[a.number] = a; });
    var lastSection = null;
    s.questions.forEach(function (q) {
      if (q.section !== lastSection) { root.appendChild(el("h2", "sec", q.section)); lastSection = q.section; }
      var box = el("div", "q"); box.id = "q" + q.number;
      var fs = el("fieldset");
      var lg = el("legend", "", "Question " + q.number + " ");
      lg.appendChild(el("span", "marks", "(+" + q.marks + (q.negative !== "0" ? ", −" + q.negative + " if wrong" : "") + (q.kind === "multi" ? "; choose every correct option" : "") + ")"));
      fs.appendChild(lg);
      fs.appendChild(el("div", "qt", q.text));
      var a = given[q.number];
      answers[q.number] = { state: a ? "saved" : "", msg: a ? "saved earlier" : "" };
      if (q.kind === "numeric") {
        var id = "in" + q.number;
        var lab = el("label", "hint", "Type a number (use a point for decimals)"); lab.htmlFor = id;
        var inp = el("input"); inp.type = "text"; inp.id = id; inp.inputMode = "decimal"; inp.autocomplete = "off";
        inp.value = a ? a.value : "";
        inp.addEventListener("change", function () { save(q.number); });
        inp.addEventListener("input", function () { // an edited number is not the saved one until it is sent
          var x = answers[q.number];
          if (x.state === "saved") { x.state = ""; x.msg = "changed, not saved yet: press Enter or leave the box to save"; paint(q.number); }
        });
        inp.addEventListener("keydown", function (e) { if (e.key === "Enter") { e.preventDefault(); save(q.number); } });
        fs.appendChild(lab); fs.appendChild(inp);
      } else {
        q.options.forEach(function (o, i) {
          var lab = el("label", "opt");
          var inp = el("input"); inp.type = q.kind === "multi" ? "checkbox" : "radio"; inp.name = "q" + q.number; inp.value = String(i);
          inp.checked = !!(a && a.choices.indexOf(i) >= 0);
          inp.addEventListener("change", function () { save(q.number); });
          lab.appendChild(inp);
          lab.appendChild(el("span", "", "(" + String.fromCharCode(97 + i) + ") " + o));
          fs.appendChild(lab);
        });
        var clr = el("button", "mini", "Clear my answer"); clr.type = "button";
        clr.addEventListener("click", function () { fs.querySelectorAll("input").forEach(function (x) { x.checked = false; }); save(q.number); });
        fs.appendChild(clr);
      }
      var st = el("div", "state"); st.id = "st" + q.number; st.setAttribute("aria-live", "polite");
      fs.appendChild(st);
      box.appendChild(fs);
      root.appendChild(box);
      paint(q.number);
    });
    summary();
  }

  function valueOf(n) {
    var q = questions.filter(function (x) { return x.number === n; })[0];
    if (q.kind === "numeric") { var inp = $("in" + n); return { number: n, value: inp ? inp.value.trim() : "" }; }
    var ch = [];
    document.querySelectorAll('input[name="q' + n + '"]').forEach(function (x) { if (x.checked) ch.push(Number(x.value)); });
    return { number: n, choices: ch };
  }

  function save(n) {
    var a = answers[n];
    if (a.inflight) { a.dirty = true; a.state = "pending"; a.msg = "saving…"; paint(n); return; }
    a.inflight = true; a.dirty = false; a.state = "pending"; a.msg = "saving…"; paint(n);
    api("/api/t/answer", valueOf(n)).then(function (r) {
      a.state = "saved"; a.msg = "saved at " + new Date(r.at).toLocaleTimeString();
      syncClock(r.remainingMs);
    }).catch(function (e) {
      if (e.status === 409) { a.state = "bad"; a.msg = "NOT SAVED: " + e.message; done("time over, not submitted"); }
      else if (e.status) { a.state = "bad"; a.msg = "NOT SAVED: " + e.message; }
      else { a.state = "pending"; a.msg = "NOT SAVED YET — no connection; it will be sent when the connection returns"; a.dirty = true; }
    }).then(function () {
      a.inflight = false; paint(n);
      if (a.dirty && navigator.onLine !== false && a.state !== "pending") save(n);
    });
  }

  function retryAnswers() { Object.keys(answers).forEach(function (n) { var a = answers[n]; if (a.dirty && !a.inflight) save(Number(n)); }); }
  function unsaved() { return Object.keys(answers).filter(function (n) { return answers[n].state === "pending" || answers[n].state === "bad"; }); }

  function paint(n) {
    var a = answers[n], st = $("st" + n);
    if (!st) return;
    st.textContent = a.msg;
    st.className = "state " + (a.state || "");
    summary();
  }

  function summary() {
    var answered = 0;
    questions.forEach(function (q) {
      var v = valueOf(q.number);
      if ((v.choices && v.choices.length) || (v.value)) answered++;
    });
    var bad = unsaved().length;
    var text = "Answered " + answered + " of " + questions.length + (bad ? " · " + bad + " NOT SAVED" : "");
    $("progress").textContent = text;
    $("submit-summary").textContent = text + ". Unanswered questions score nought.";
  }

  /* ---------- finishing ---------- */

  $("submit").addEventListener("click", function () { $("confirm").hidden = false; $("submit").hidden = true; });
  $("confirm-no").addEventListener("click", function () { $("confirm").hidden = true; $("submit").hidden = false; });
  $("confirm-yes").addEventListener("click", function () {
    var bad = unsaved();
    if (bad.length) { flash("Question(s) " + bad.join(", ") + " are not saved yet. Wait for the connection, or change the answer to try again, before submitting."); $("confirm").hidden = true; $("submit").hidden = false; return; }
    $("confirm-yes").disabled = true;
    flush();
    api("/api/t/submit", {}).then(function (r) { done(r.status); }).catch(function (e) { flash("Not submitted: " + e.message); $("confirm-yes").disabled = false; });
  });

  function done(status) {
    if (finished) return;
    finished = true; monitoring = false;
    clearInterval(camTimer);
    if (camStream) camStream.getTracks().forEach(function (t) { t.stop(); });
    $("cam").hidden = true;
    $("gate").hidden = true;
    if (document.fullscreenElement) document.exitFullscreen().catch(function () {});
    store(KEY_CODE, null);
    $("d-title").textContent = status === "submitted" ? "Submitted" : "Time is up";
    $("d-text").textContent = status === "submitted"
      ? "Your test was submitted. Answers that showed 'saved' are with your centre."
      : "The time for this paper is over. Answers saved before the end are kept; anything that did not reach the centre in time is not.";
    show("s-done");
  }

  /* ---------- on load ---------- */
  show("s-code");
  if (code) peek(code);
})();
