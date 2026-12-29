/* SSF Booking & Usage Ledger — the local interface.
 *
 * Every rule and every sum lives in the Go package behind /api. This file
 * reads the answers and draws them; amounts go to the server as the text the
 * person typed and are parsed there, so the browser does no money arithmetic.
 *
 * Everything is built with createElement and textContent rather than
 * innerHTML: a member name is whatever was typed, and it goes into the page as
 * text and never as markup. */
(function () {
  "use strict";

  /* ---------- helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }
  function add(parent) { for (var i = 1; i < arguments.length; i++) if (arguments[i]) parent.appendChild(arguments[i]); return parent; }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
    if (message) box.scrollIntoView({ block: "nearest" });
  }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) {
          var err = new Error((payload && payload.error) || ("the tool returned " + response.status));
          err.payload = payload;
          err.status = response.status;
          throw err;
        }
        return payload;
      }, function () { throw new Error("the tool returned " + response.status + " and no readable answer"); });
    });
  }
  function fail(err) { flash("Not saved: " + (err && err.message ? err.message : String(err)), "bad"); }

  function peso(c) {
    var neg = c < 0; if (neg) c = -c;
    var whole = Math.floor(c / 100).toLocaleString("en-US");
    var cents = String(c % 100); if (cents.length < 2) cents = "0" + cents;
    return (neg ? "-" : "") + "₱" + whole + "." + cents;
  }
  function qty(t) {
    var whole = Math.floor(t / 1000).toLocaleString("en-US");
    var frac = String(t % 1000); while (frac.length < 3) frac = "0" + frac;
    frac = frac.replace(/0+$/, "");
    return frac ? whole + "." + frac : whole;
  }
  function hours(m) {
    if (m < 60) return m + "m";
    var r = m % 60;
    return Math.floor(m / 60) + "h" + (r ? " " + (r < 10 ? "0" : "") + r + "m" : "");
  }
  function when(s) { return s ? s.replace("T", " ") : ""; }
  function recordedAt(t) { return t ? t.slice(0, 16).replace("T", " ") : ""; }
  function option(value, label) { var o = el("option", null, label); o.value = value; return o; }
  function chip(text, kind) { return el("span", "chip" + (kind ? " " + kind : ""), text); }
  function button(label, onClick, cls) { var b = el("button", cls || null, label); b.type = "button"; b.addEventListener("click", onClick); return b; }
  function ask(question) { var r = window.prompt(question); return r === null ? null : r.trim(); }

  var state = null;
  var fixingSession = null;

  function memberName(id) {
    for (var i = 0; i < state.members.length; i++) if (state.members[i].id === id) return state.members[i].name;
    return id;
  }
  function machine(id) {
    for (var i = 0; i < state.machines.length; i++) if (state.machines[i].id === id) return state.machines[i];
    return null;
  }

  /* ---------- tabs ---------- */

  var tabs = document.querySelectorAll("[data-tab]");
  function showTab(name) {
    tabs.forEach(function (t) { t.setAttribute("aria-pressed", t.getAttribute("data-tab") === name ? "true" : "false"); });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
  }
  tabs.forEach(function (t) { t.addEventListener("click", function () { flash(""); showTab(t.getAttribute("data-tab")); }); });

  /* ---------- load ---------- */

  function refresh() {
    return api("GET", "api/state").then(function (s) {
      state = s;
      render();
    }).catch(function (err) { flash("Could not read the ledger: " + err.message, "bad"); });
  }

  function render() {
    byId("data-file").textContent = state.dataFile;
    var broken = byId("broken");
    if (state.broken) {
      broken.textContent = "The log fails its integrity check at entry " + state.broken.seq + ": " + state.broken.reason +
        ". The ledger is open read-only. Restore the data file from a good copy before recording anything or submitting a report.";
      broken.hidden = false;
    } else broken.hidden = true;
    fillSelects();
    renderBookings();
    renderSessions();
    renderFees();
    renderMembers();
    renderMachines();
    byId("book-needs").hidden = state.members.length > 0 && state.machines.length > 0;
    if (!byId("r-from").value) preset("this-month");
  }

  function fillMemberSelect(select, keep) {
    var was = keep ? select.value : "";
    clear(select);
    select.appendChild(option("", state.members.length ? "Choose a member" : "No members yet"));
    state.members.forEach(function (m) { select.appendChild(option(m.id, m.name + " · " + m.id + (m.place ? " · " + m.place : ""))); });
    select.value = was;
  }
  function fillMachineSelect(select, keep) {
    var was = keep ? select.value : "";
    clear(select);
    select.appendChild(option("", state.machines.length ? "Choose a machine" : "No machines yet"));
    state.machines.forEach(function (m) { select.appendChild(option(m.id, m.name + " · " + m.id)); });
    select.value = was;
  }
  function fillSelects() {
    fillMachineSelect(byId("b-machine"), true);
    fillMemberSelect(byId("b-member"), true);
    var sm = byId("s-machine"), had = sm.value;
    fillMachineSelect(sm, true);
    if (sm.value !== had) machineChanged();
    fillBookingSelect();
    byId("s-lines").querySelectorAll("select.l-member").forEach(function (s) { fillMemberSelect(s, true); });
    if (!byId("s-lines").children.length) addLine();
    if (!byId("b-day").value) byId("b-day").value = state.today;
  }

  /* ---------- bookings ---------- */

  function statusChip(b) {
    var kind = { used: "ok", "no-show": "bad", cancelled: null, upcoming: "tool", "under way": "warn" }[b.status];
    return chip(b.status + (b.usedBy ? " by " + b.usedBy : ""), kind);
  }

  function bookingCard(b, withCancel) {
    var card = el("div", "rec " + (b.status === "cancelled" ? "gone" : "live"));
    add(card, add(el("div", "head"), el("span", "what", b.machineName + " · " + b.memberName), el("span", "id", b.id), el("span", "sp"), statusChip(b)));
    add(card, el("div", "meta", when(b.start) + " to " + when(b.end) + " · " + hours(b.minutes) + (b.note ? " · " + b.note : "")));
    if (b.cancelled) card.appendChild(el("div", "meta dim", "Cancelled " + recordedAt(b.cancelled.recorded) + ": " + b.cancelled.reason));
    if (withCancel && (b.status === "upcoming" || b.status === "no-show" || b.status === "under way")) {
      var acts = el("div", "acts");
      acts.appendChild(button("Cancel booking", function () {
        var reason = ask("Why is booking " + b.id + " cancelled?");
        if (reason === null) return;
        api("POST", "api/booking-cancel", { target: b.id, reason: reason }).then(function () { flash("Booking " + b.id + " cancelled; it stays in the log.", "ok"); return refresh(); }).catch(fail);
      }, "danger"));
      acts.appendChild(button("Log the session", function () { startSessionFromBooking(b); }));
      card.appendChild(acts);
    }
    return card;
  }

  function renderBookings() {
    var day = byId("b-day").value || state.today;
    var onDay = byId("book-day"); clear(onDay);
    var list = el("div", "recs");
    state.bookings.forEach(function (b) { if (b.start.slice(0, 10) <= day && b.end.slice(0, 10) >= day) list.appendChild(bookingCard(b, true)); });
    onDay.appendChild(list.children.length ? list : el("p", "empty", "No bookings on " + day + "."));
    var ahead = byId("book-ahead"); clear(ahead);
    var list2 = el("div", "recs");
    state.bookings.forEach(function (b) { if (b.status === "upcoming" || b.status === "under way" || b.status === "no-show") list2.appendChild(bookingCard(b, true)); });
    ahead.appendChild(list2.children.length ? list2 : el("p", "empty", "Nothing booked ahead."));
  }

  byId("b-day").addEventListener("change", renderBookings);
  byId("book-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "api/booking", {
      equipment: byId("b-machine").value, member: byId("b-member").value,
      start: byId("b-start").value, end: byId("b-end").value, note: byId("b-note").value
    }).then(function (e) {
      flash("Booked " + e.booking.id + ": " + when(e.booking.start) + " to " + when(e.booking.end) + ".", "ok");
      byId("b-day").value = e.booking.start.slice(0, 10);
      byId("b-note").value = "";
      return refresh();
    }).catch(fail);
  });

  /* ---------- log a session ---------- */

  var BASES = [
    ["machine's hourly rate", "Machine's hourly rate"],
    ["per piece or per kg price", "Per piece or per kg price"],
    ["flat fee", "Flat fee"],
    ["free use", "Free use (fee 0)"]
  ];

  var lineCount = 0;
  function addLine(data) {
    data = data || {};
    lineCount++;
    var n = lineCount;
    var box = el("div", "lineform");
    var grid = el("div", "grid");
    function field(label, input, id) {
      var f = el("div", "field");
      var l = el("label", null, label); l.htmlFor = id; input.id = id;
      return add(f, l, input.tagName === "SELECT" ? input : add(el("div", "inp"), input));
    }
    var member = el("select", "l-member"); fillMemberSelect(member, false); member.value = data.member || "";
    var output = el("input", "l-output"); output.type = "text"; output.inputMode = "decimal"; output.placeholder = "e.g. 40"; output.value = data.output || "";
    var unit = el("input", "l-unit"); unit.type = "text"; unit.placeholder = "pcs, kg, m"; unit.maxLength = 20; unit.value = data.unit || "";
    var fee = el("input", "l-fee"); fee.type = "text"; fee.inputMode = "decimal"; fee.placeholder = "0.00"; fee.value = data.fee || "";
    add(grid, field("Member", member, "l-member-" + n), field("Output", output, "l-output-" + n), field("Counted in", unit, "l-unit-" + n), field("Fee (₱)", fee, "l-fee-" + n));
    var grid2 = el("div", "grid2");
    var basis = el("select", "l-basis");
    basis.appendChild(option("", "How was the fee set?"));
    BASES.forEach(function (b) { basis.appendChild(option(b[0], b[1])); });
    basis.value = data.basis || "";
    if (data.basis && basis.value !== data.basis) { basis.appendChild(option(data.basis, data.basis)); basis.value = data.basis; }
    var remove = button("Remove this member", function () { box.remove(); if (!byId("s-lines").children.length) addLine(); }, "btn small");
    add(grid2, field("Fee basis", basis, "l-basis-" + n), el("span"), add(el("div", "field"), remove));
    basis.addEventListener("change", function () { if (basis.value === "free use") fee.value = "0"; });
    add(box, grid, grid2);
    byId("s-lines").appendChild(box);
  }
  byId("s-addline").addEventListener("click", function () { addLine(); });

  function machineChanged() {
    // a booking or a rate worked out for another machine must not carry over
    fillBookingSelect();
    byId("s-booking").value = "";
    byId("s-rate-note").textContent = "";
    byId("s-lines").querySelectorAll(".lineform").forEach(function (box) {
      if (box.querySelector(".l-basis").value === "machine's hourly rate") { box.querySelector(".l-fee").value = ""; box.querySelector(".l-basis").value = ""; }
    });
  }
  function fillBookingSelect() {
    var select = byId("s-booking"), was = select.value, id = byId("s-machine").value;
    clear(select);
    select.appendChild(option("", "Walk-in, no booking"));
    state.bookings.forEach(function (b) {
      var mine = fixingSession && fixingSession.current.booking === b.id;
      if (b.equipment === id && (mine || b.status === "upcoming" || b.status === "under way" || b.status === "no-show"))
        select.appendChild(option(b.id, b.id + " · " + b.memberName + " · " + when(b.start)));
    });
    select.value = was;
  }
  byId("s-machine").addEventListener("change", machineChanged);
  byId("s-booking").addEventListener("change", function () {
    var id = byId("s-booking").value;
    state.bookings.forEach(function (b) {
      if (b.id !== id) return;
      byId("s-start").value = b.start; byId("s-end").value = b.end; showLength();
      var first = byId("s-lines").querySelector("select.l-member");
      if (first && !first.value) first.value = b.member;
    });
  });

  function showLength() {
    var s = byId("s-start").value, e = byId("s-end").value, out = byId("s-length");
    if (!s || !e) { out.textContent = ""; return; }
    var ms = Date.parse(e + ":00Z") - Date.parse(s + ":00Z");
    out.textContent = ms > 0 ? "Runs " + hours(Math.round(ms / 60000)) + "." : "The end is not after the start.";
    byId("s-rate-note").textContent = "";
  }
  byId("s-start").addEventListener("change", showLength);
  byId("s-end").addEventListener("change", showLength);

  byId("s-rate").addEventListener("click", function () {
    var q = "?equipment=" + encodeURIComponent(byId("s-machine").value) + "&start=" + encodeURIComponent(byId("s-start").value) + "&end=" + encodeURIComponent(byId("s-end").value);
    api("GET", "api/fee" + q).then(function (s) {
      var lines = byId("s-lines").querySelectorAll(".lineform");
      var note = s.note;
      if (s.ratePerHour > 0 && lines.length === 1) {
        lines[0].querySelector(".l-fee").value = (s.fee / 100).toFixed(2);
        lines[0].querySelector(".l-basis").value = "machine's hourly rate";
        note += ". Filled in for the one member.";
      } else if (s.ratePerHour > 0) {
        note += ". There are " + lines.length + " members on this session: type each one's share; the tool does not split a fee for you.";
      }
      byId("s-rate-note").textContent = note;
    }).catch(function (err) { byId("s-rate-note").textContent = err.message; });
  });

  function sessionBody() {
    var lines = [];
    byId("s-lines").querySelectorAll(".lineform").forEach(function (box) {
      lines.push({
        member: box.querySelector(".l-member").value, output: box.querySelector(".l-output").value,
        unit: box.querySelector(".l-unit").value, fee: box.querySelector(".l-fee").value, basis: box.querySelector(".l-basis").value
      });
    });
    return {
      id: fixingSession ? fixingSession.current.id : "", equipment: byId("s-machine").value, booking: byId("s-booking").value,
      operator: byId("s-operator").value, start: byId("s-start").value, end: byId("s-end").value,
      lines: lines, note: byId("s-note").value, reason: fixingSession ? byId("s-reason").value : ""
    };
  }

  function resetSessionForm() {
    fixingSession = null;
    byId("session-form").reset();
    clear(byId("s-lines")); addLine();
    byId("s-title").textContent = "Log a session";
    byId("s-fixing").hidden = true;
    byId("s-reason-field").hidden = true;
    byId("s-cancelfix").hidden = true;
    byId("s-save").textContent = "Save session";
    byId("s-length").textContent = ""; byId("s-rate-note").textContent = "";
    fillBookingSelect();
  }
  byId("s-cancelfix").addEventListener("click", resetSessionForm);

  byId("session-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var body = sessionBody();
    api("POST", "api/session", body).then(function (e) {
      var s = e.session;
      var total = 0; s.lines.forEach(function (l) { total += l.fee; });
      flash((body.id ? "Corrected " : "Logged ") + s.id + ": " + s.lines.length + " member(s), fees " + peso(total) + ". The original stays in the log.", "ok");
      resetSessionForm();
      return refresh();
    }).catch(fail);
  });

  function startSessionFromBooking(b) {
    resetSessionForm();
    showTab("session");
    byId("s-machine").value = b.equipment; fillBookingSelect();
    byId("s-booking").value = b.id;
    byId("s-start").value = b.start; byId("s-end").value = b.end; showLength();
    byId("s-lines").querySelector("select.l-member").value = b.member;
  }

  function correctSession(st) {
    resetSessionForm();
    fixingSession = st;
    var s = st.current;
    showTab("session");
    byId("s-title").textContent = "Correct session " + s.id;
    byId("s-fixing").textContent = "You are writing a corrected version of " + s.id + ". The version logged " + recordedAt(st.history[0].recorded) + " stays in the log, visible under the session.";
    byId("s-fixing").hidden = false;
    byId("s-reason-field").hidden = false;
    byId("s-cancelfix").hidden = false;
    byId("s-save").textContent = "Save the correction";
    byId("s-machine").value = s.equipment; fillBookingSelect();
    byId("s-booking").value = s.booking || "";
    byId("s-operator").value = s.operator;
    byId("s-start").value = s.start; byId("s-end").value = s.end; showLength();
    byId("s-note").value = s.note || "";
    clear(byId("s-lines"));
    s.lines.forEach(function (l) { addLine({ member: l.member, output: qty(l.output).replace(/,/g, ""), unit: l.unit, fee: (l.fee / 100).toFixed(2), basis: l.basis }); });
  }

  /* ---------- sessions ---------- */

  function linesList(s, names, paid) {
    var ul = el("ul", "lines");
    s.lines.forEach(function (l) {
      var text = (names[l.member] || l.member) + " (" + l.member + "): " + qty(l.output) + " " + l.unit + " · fee " + peso(l.fee) + " (" + l.basis + ")";
      if (paid) text += " · paid " + peso(paid[l.member] || 0);
      ul.appendChild(el("li", null, text));
    });
    return ul;
  }

  function renderSessions() {
    var box = byId("session-list"); clear(box);
    if (!state.sessions.length) { box.appendChild(el("p", "empty", "No sessions logged yet.")); return; }
    var list = el("div", "recs");
    state.sessions.slice().reverse().forEach(function (st) {
      var s = st.current;
      var card = el("div", "rec " + (st.voided ? "gone" : (st.history.length > 1 ? "warn" : "live")));
      var head = add(el("div", "head"), el("span", "what", st.machineName + " · " + when(s.start)), el("span", "id", s.id), el("span", "sp"));
      if (st.voided) head.appendChild(chip("voided", "bad"));
      else if (st.history.length > 1) head.appendChild(chip("corrected ×" + (st.history.length - 1), "warn"));
      card.appendChild(head);
      card.appendChild(el("div", "meta", "To " + when(s.end) + " · " + hours(st.minutes) + " · operator " + s.operator + (s.booking ? " · booking " + s.booking : " · walk-in") + (s.note ? " · " + s.note : "")));
      card.appendChild(linesList(s, st.names, st.voided ? null : st.paid));
      card.appendChild(el("div", "meta dim", "Recorded " + recordedAt(st.history[0].recorded) + (st.history.length > 1 ? "; this version " + recordedAt(s.recorded) + ": " + s.reason : "")));
      if (st.voided) card.appendChild(el("div", "meta dim", "Voided " + recordedAt(st.voided.recorded) + ": " + st.voided.reason));
      if (st.history.length > 1) {
        var d = el("details"); d.appendChild(el("summary", null, "Earlier versions"));
        st.history.slice(0, -1).forEach(function (h, i) {
          var old = el("div", "old");
          old.appendChild(el("div", null, "Version " + (i + 1) + ", recorded " + recordedAt(h.recorded) + (h.reason ? " (" + h.reason + ")" : "") + ": " + when(h.start) + " to " + when(h.end) + ", operator " + h.operator));
          old.appendChild(linesList(h, st.names, null));
          d.appendChild(old);
        });
        card.appendChild(d);
      }
      if (!st.voided) {
        var acts = el("div", "acts");
        acts.appendChild(button("Correct", function () { correctSession(st); }));
        acts.appendChild(button("Void", function () {
          var reason = ask("Why should session " + s.id + " never have been recorded?");
          if (reason === null) return;
          api("POST", "api/session-void", { target: s.id, reason: reason }).then(function () { flash("Session " + s.id + " voided; it stays in the log.", "ok"); return refresh(); }).catch(fail);
        }, "danger"));
        card.appendChild(acts);
      }
      list.appendChild(card);
    });
    box.appendChild(list);
  }

  /* ---------- fees ---------- */

  function count(label, value, sub, cls) {
    var c = el("div", "c" + (cls ? " " + cls : ""));
    return add(c, el("div", "n", value), el("div", "l", label), sub ? el("div", "s", sub) : null);
  }

  function renderFees() {
    var owed = 0; state.outstanding.forEach(function (o) { owed += o.due; });
    var counts = byId("fee-counts"); clear(counts);
    add(counts, count("Owed now", peso(owed), state.outstanding.length + " unpaid line(s)", owed ? "warn" : null));
    var paid = 0, n = 0; state.payments.forEach(function (p) { if (!p.voided) { paid += p.amount; n++; } });
    add(counts, count("Paid, all time", peso(paid), n + " payment(s)", "tool"));

    var box = byId("owing"); clear(box);
    var list = el("div", "recs");
    state.outstanding.forEach(function (o) {
      var m = machine(o.machine);
      var card = add(el("div", "rec warn"), add(el("div", "head"), el("span", "what", o.name + " · " + peso(o.due) + " owed"), el("span", "id", o.session + " · " + o.member)));
      card.appendChild(el("div", "meta", (m ? m.name : o.machine) + " on " + o.date + " · fee " + peso(o.fee) + " · paid " + peso(o.paid)));
      list.appendChild(card);
    });
    box.appendChild(list.children.length ? list : el("p", "empty", state.sessions.length ? "Every fee on a live session is paid." : "No sessions logged yet, so nothing is owed."));

    var select = byId("p-line"), was = select.value;
    clear(select);
    select.appendChild(option("", state.outstanding.length ? "Choose what is being paid" : "Nothing is owed"));
    state.outstanding.forEach(function (o) { select.appendChild(option(o.session + "|" + o.member, o.session + " · " + o.date + " · " + o.name + " · owes " + peso(o.due))); });
    select.value = was;

    var pbox = byId("payments"); clear(pbox);
    var plist = el("div", "recs");
    state.payments.slice().reverse().forEach(function (p) {
      var card = el("div", "rec " + (p.voided ? "gone" : "live"));
      add(card, add(el("div", "head"), el("span", "what", peso(p.amount) + " · " + memberName(p.member)), el("span", "id", p.id), el("span", "sp"), p.voided ? chip("voided", "bad") : chip("receipt " + p.receipt, "ok")));
      card.appendChild(el("div", "meta", "Paid " + p.date + " for session " + p.session + " · recorded " + recordedAt(p.recorded)));
      if (p.voided) card.appendChild(el("div", "meta dim", "Voided " + recordedAt(p.voided.recorded) + ": " + p.voided.reason));
      else card.appendChild(add(el("div", "acts"), button("Void", function () {
        var reason = ask("Why is payment " + p.id + " (receipt " + p.receipt + ") voided?");
        if (reason === null) return;
        api("POST", "api/payment-void", { target: p.id, reason: reason }).then(function () { flash("Payment " + p.id + " voided; it stays in the log.", "ok"); return refresh(); }).catch(fail);
      }, "danger")));
      plist.appendChild(card);
    });
    pbox.appendChild(plist.children.length ? plist : el("p", "empty", "No payments recorded yet."));
  }

  byId("pay-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var parts = byId("p-line").value.split("|");
    api("POST", "api/payment", { session: parts[0] || "", member: parts[1] || "", amount: byId("p-amount").value, date: byId("p-date").value, receipt: byId("p-receipt").value })
      .then(function (e) {
        flash("Recorded " + peso(e.payment.amount) + " from " + memberName(e.payment.member) + " on " + e.payment.date + ", receipt " + e.payment.receipt + ".", "ok");
        byId("pay-form").reset();
        return refresh();
      }).catch(fail);
  });

  /* ---------- report ---------- */

  function pad(n) { return (n < 10 ? "0" : "") + n; }
  function iso(y, m, d) { return y + "-" + pad(m) + "-" + pad(d); }
  function lastDay(y, m) { return new Date(Date.UTC(y, m, 0)).getUTCDate(); }
  function preset(name) {
    // "today" is the server's date at the last refresh, not the browser's at page load
    var t = state.today.split("-"), y = +t[0], m = +t[1], from, to;
    if (name === "this-month") { from = iso(y, m, 1); to = iso(y, m, lastDay(y, m)); }
    if (name === "last-month") { if (--m === 0) { m = 12; y--; } from = iso(y, m, 1); to = iso(y, m, lastDay(y, m)); }
    var q = Math.floor((m - 1) / 3);
    if (name === "this-quarter") { from = iso(y, q * 3 + 1, 1); to = iso(y, q * 3 + 3, lastDay(y, q * 3 + 3)); }
    if (name === "last-quarter") { if (--q < 0) { q = 3; y--; } from = iso(y, q * 3 + 1, 1); to = iso(y, q * 3 + 3, lastDay(y, q * 3 + 3)); }
    byId("r-from").value = from; byId("r-to").value = to;
    document.querySelectorAll("#r-presets button").forEach(function (b) { b.setAttribute("aria-pressed", b.getAttribute("data-preset") === name ? "true" : "false"); });
    updateCSV();
  }
  document.querySelectorAll("#r-presets button").forEach(function (b) {
    b.addEventListener("click", function () { preset(b.getAttribute("data-preset")); runReport(); });
  });
  function updateCSV() {
    byId("r-csv").href = "api/report.csv?from=" + encodeURIComponent(byId("r-from").value) + "&to=" + encodeURIComponent(byId("r-to").value);
  }
  ["r-from", "r-to"].forEach(function (id) {
    byId(id).addEventListener("change", function () {
      updateCSV(); clear(byId("r-body"));
      document.querySelectorAll("#r-presets button").forEach(function (b) { b.setAttribute("aria-pressed", "false"); });
    });
  });

  function cell(tr, label, value, cls) {
    var td = el("td", cls || null); td.setAttribute("data-label", label);
    var span = el("span", null, value); td.appendChild(span); tr.appendChild(td); return td;
  }
  function table(headers, numeric) {
    var t = el("table", "breakdown stack"), thead = el("thead"), tr = el("tr");
    headers.forEach(function (h, i) { tr.appendChild(el("th", numeric[i] ? "num" : null, h)); });
    thead.appendChild(tr); t.appendChild(thead); t.appendChild(el("tbody"));
    return t;
  }

  function runReport() {
    updateCSV();
    var q = "?from=" + encodeURIComponent(byId("r-from").value) + "&to=" + encodeURIComponent(byId("r-to").value);
    api("GET", "api/report" + q).then(drawReport).catch(function (err) { clear(byId("r-body")); flash(err.message, "bad"); });
  }
  byId("r-run").addEventListener("click", runReport);
  byId("r-print").addEventListener("click", function () { window.print(); });

  function drawReport(r) {
    flash("");
    byId("r-notice").textContent = r.notice;
    var body = byId("r-body"); clear(body);
    body.appendChild(el("h3", "sub", "Period " + r.from + " to " + r.to + (r.partial ? " (counted through today, " + r.through + ")" : "")));
    if (r.warnings.length) {
      var wl = el("ul", "warnlist");
      r.warnings.forEach(function (w) { wl.appendChild(el("li", null, w)); });
      body.appendChild(wl);
    }
    var counts = el("div", "counts");
    add(counts,
      count("Utilization", r.utilization, hours(r.used) + " used of " + hours(r.available) + " available", "tool"),
      count("Unique beneficiaries", String(r.unique), r.newCount + " new · " + r.cumulative + " to date · " + r.enrolled + " enrolled", r.lookAlikes.length ? "warn" : "tool"),
      count("Sessions", String(r.sessions), r.corrected + " corrected · " + r.voided + " voided (left out)"),
      count("Fees charged", peso(r.charged), "on sessions that started in the period"),
      count("Fees collected", peso(r.collected), "payments dated in the period"),
      count("Outstanding", peso(r.outstanding), "owed at the end of " + r.through, r.outstanding ? "warn" : null));
    body.appendChild(counts);

    body.appendChild(el("h3", "sub", "By machine"));
    var t = table(["Machine", "Available", "Used", "Utilization", "Sessions", "Fees", "Output", "Bookings"], [0, 1, 1, 1, 1, 1, 0, 0]);
    r.machines.forEach(function (m) {
      var tr = el("tr");
      cell(tr, "Machine", m.name + " (" + m.id + ")");
      cell(tr, "Available", hours(m.available), "num");
      cell(tr, "Used", hours(m.used) + (m.closedUse ? " (" + hours(m.closedUse) + " on closed days)" : ""), "num");
      cell(tr, "Utilization", m.utilization + (m.over ? " — over capacity" : ""), "num");
      cell(tr, "Sessions", String(m.sessions), "num");
      cell(tr, "Fees", peso(m.fees), "num");
      cell(tr, "Output", m.outputs.length ? m.outputs.map(function (o) { return o.text; }).join("; ") : "none logged");
      cell(tr, "Bookings", hours(m.bookedMins) + " booked · " + m.noShows + " no-show");
      t.tBodies[0].appendChild(tr);
    });
    body.appendChild(r.machines.length ? t : el("p", "empty", "No machines set up."));
    var bases = el("ul", "assumptions");
    r.machines.forEach(function (m) {
      bases.appendChild(el("li", null, m.name + ": " + (m.bases.length ? m.bases.join("; ") : "not in service in this period")));
    });
    body.appendChild(el("p", "hint", "Available hours come from your own capacity settings under Machines:"));
    body.appendChild(bases);

    body.appendChild(el("h3", "sub", "Beneficiaries in the period"));
    if (r.lookAlikes.length) {
      var la = el("div", "lookalike");
      la.appendChild(el("p", null, "These members look alike. If any pair is one business, the unique count above is too high by one for each such pair:"));
      var ul = el("ul");
      r.lookAlikes.forEach(function (p) { ul.appendChild(el("li", null, p.a + " and " + p.b + ": " + p.why)); });
      la.appendChild(ul); body.appendChild(la);
    }
    var bt = table(["Member", "Business", "Place", "Sessions", "Fees charged", "First use"], [0, 0, 0, 1, 1, 0]);
    r.people.forEach(function (p) {
      var tr = el("tr");
      cell(tr, "Member", p.id); cell(tr, "Business", p.name); cell(tr, "Place", p.place || "—");
      cell(tr, "Sessions", String(p.sessions), "num"); cell(tr, "Fees charged", peso(p.fees), "num");
      cell(tr, "First use", p.new ? "new this period" : "returning");
      bt.tBodies[0].appendChild(tr);
    });
    body.appendChild(r.people.length ? bt : el("p", "empty", "Nobody used a machine in this period, as far as this log shows."));

    var b = r.bookings;
    body.appendChild(el("p", "hint", "Bookings starting in the period: " + b.made + " made, " + b.used + " used, " + b.cancelled + " cancelled, " + b.noShow + " no-show, " + b.ahead + " still ahead. Utilization counts logged sessions only, never bookings."));
    var facts = el("dl", "facts");
    add(facts, el("dt", null, "Log head"), el("dd", null, r.headSeq ? "entry " + r.headSeq + " · " + r.headHash : "empty log"));
    body.appendChild(facts);
  }

  /* ---------- members ---------- */

  function memberReset() {
    byId("member-form").reset();
    byId("m-id").value = "";
    byId("m-title").textContent = "Enrol a member";
    byId("m-save").textContent = "Enrol member";
    byId("m-reason-field").hidden = true;
    byId("m-cancelfix").hidden = true;
    byId("m-lookalike").hidden = true;
  }
  byId("m-cancelfix").addEventListener("click", memberReset);
  ["m-name", "m-phone"].forEach(function (id) { byId(id).addEventListener("input", function () { byId("m-lookalike").hidden = true; byId("m-sameok").checked = false; }); });

  byId("member-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "api/member", {
      id: byId("m-id").value, name: byId("m-name").value, contact: byId("m-contact").value, phone: byId("m-phone").value,
      place: byId("m-place").value, joined: byId("m-joined").value, reason: byId("m-reason").value, sameNameOK: byId("m-sameok").checked
    }).then(function (e) {
      flash((byId("m-id").value ? "Corrected " : "Enrolled ") + e.member.id + " " + e.member.name + ".", "ok");
      memberReset();
      return refresh();
    }).catch(function (err) {
      if (err.status === 409 && err.payload && err.payload.lookAlike) {
        byId("m-lookalike-text").textContent = "Not saved. This looks like a member already enrolled: " + err.payload.lookAlike.join("; ") + ".";
        byId("m-lookalike").hidden = false;
        flash("");
        return;
      }
      fail(err);
    });
  });

  function renderMembers() {
    var box = byId("member-list"); clear(box);
    if (!state.members.length) { box.appendChild(el("p", "empty", "No members enrolled yet.")); return; }
    var alike = {};
    state.lookAlikes.forEach(function (p) { alike[p.a] = (alike[p.a] || []).concat(p.b + " (" + p.why + ")"); alike[p.b] = (alike[p.b] || []).concat(p.a + " (" + p.why + ")"); });
    var list = el("div", "recs");
    state.members.forEach(function (m) {
      var card = el("div", "rec " + (alike[m.id] ? "warn" : "live"));
      add(card, add(el("div", "head"), el("span", "what", m.name), el("span", "id", m.id), el("span", "sp"), m.versions > 1 ? chip("corrected ×" + (m.versions - 1), "warn") : null));
      card.appendChild(el("div", "meta", [m.contact, m.phone, m.place, "joined " + m.joined].filter(Boolean).join(" · ")));
      if (alike[m.id]) card.appendChild(el("div", "meta", "Looks like " + alike[m.id].join("; ")));
      card.appendChild(add(el("div", "acts"), button("Correct details", function () {
        byId("m-id").value = m.id; byId("m-name").value = m.name; byId("m-contact").value = m.contact || "";
        byId("m-phone").value = m.phone || ""; byId("m-place").value = m.place || ""; byId("m-joined").value = m.joined;
        byId("m-title").textContent = "Correct member " + m.id; byId("m-save").textContent = "Save the correction";
        byId("m-reason-field").hidden = false; byId("m-cancelfix").hidden = false;
        byId("m-name").focus();
      })));
      list.appendChild(card);
    });
    box.appendChild(list);
  }

  /* ---------- machines ---------- */

  function machineReset() {
    byId("machine-form").reset();
    byId("e-id").value = "";
    byId("e-title").textContent = "Put a machine in service";
    byId("e-save").textContent = "Put in service";
    byId("e-reason-field").hidden = true;
    byId("e-backdate-field").hidden = true;
    byId("e-cancelfix").hidden = true;
  }
  byId("e-cancelfix").addEventListener("click", machineReset);

  byId("machine-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var days = [];
    document.querySelectorAll("input[name=e-day]:checked").forEach(function (c) { days.push(+c.value); });
    api("POST", "api/equipment", {
      id: byId("e-id").value, name: byId("e-name").value, hours: byId("e-hours").value, weekdays: days, rate: byId("e-rate").value,
      from: byId("e-from").value, note: byId("e-note").value, reason: byId("e-reason").value, confirmBackdate: byId("e-backdate").checked
    }).then(function (e) {
      var q = e.equipment;
      flash(q.name + " (" + q.id + ") version " + q.version + " applies from " + q.from + ": " + hours(q.minutesPerDay) + " a day.", "ok");
      machineReset();
      return refresh();
    }).catch(function (err) {
      if (/changes past days/.test(err.message)) byId("e-backdate-field").hidden = false;
      fail(err);
    });
  });

  var DAYNAMES = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  function versionText(v) {
    return "v" + v.version + " from " + v.from + ": " + hours(v.minutesPerDay) + " a day on " + v.weekdays.map(function (d) { return DAYNAMES[d]; }).join(" ") +
      (v.ratePerHour ? ", " + peso(v.ratePerHour) + " an hour" : ", no hourly rate") + (v.note ? " · " + v.note : "");
  }
  function renderMachines() {
    var box = byId("machine-list"); clear(box);
    if (!state.machines.length) { box.appendChild(el("p", "empty", "No machines yet.")); return; }
    var list = el("div", "recs");
    state.machines.forEach(function (m) {
      var card = el("div", "rec live");
      add(card, add(el("div", "head"), el("span", "what", m.name), el("span", "id", m.id)));
      m.versions.forEach(function (v) { card.appendChild(el("div", "meta", versionText(v))); });
      card.appendChild(add(el("div", "acts"), button("Change capacity or rate", function () {
        machineReset();
        byId("e-id").value = m.id; byId("e-name").value = m.name; byId("e-hours").value = String(m.minutesPerDay / 60);
        byId("e-rate").value = m.ratePerHour ? (m.ratePerHour / 100).toFixed(2) : "";
        document.querySelectorAll("input[name=e-day]").forEach(function (c) { c.checked = m.weekdays.indexOf(+c.value) >= 0; });
        byId("e-note").value = m.note || "";
        byId("e-from").value = "";
        byId("e-title").textContent = "New version of " + m.name + " (" + m.id + ")";
        byId("e-save").textContent = "Save the new version";
        byId("e-reason-field").hidden = false; byId("e-cancelfix").hidden = false;
        byId("e-from").focus();
      })));
      list.appendChild(card);
    });
    box.appendChild(list);
  }

  /* ---------- log check ---------- */

  byId("v-run").addEventListener("click", function () {
    api("GET", "api/verify").then(function (v) {
      var out = byId("v-out"); clear(out);
      out.appendChild(el("div", "verdict " + (v.ok ? "ok" : "bad"), v.ok
        ? "The chain verifies: all " + v.entries + " entries are as they were written."
        : "The chain breaks at entry " + v.break.seq + ": " + v.break.reason + "."));
      var facts = byId("v-facts"); clear(facts);
      add(facts, el("dt", null, "Data file"), el("dd", null, state.dataFile), el("dt", null, "Entries"), el("dd", null, String(v.entries)), el("dt", null, "Head hash"), el("dd", null, v.headHash || "empty log"));
    }).catch(fail);
  });

  /* A page left open overnight must not offer yesterday's date. */
  document.addEventListener("visibilitychange", function () { if (!document.hidden) refresh(); });

  refresh();
})();
