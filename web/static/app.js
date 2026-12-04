// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer
//
// Oberfläche des Ringbuchs: Register umschalten, Seiten füllen, umblättern.
// Texte kommen aus /api/messages/<sprache>, Datumsangaben über Intl in der
// gewählten Sprache – so funktionieren auch andere Ziffern und Kalendernamen.

(() => {
  "use strict";

  const binder = document.getElementById("binder");
  const pageStart = document.getElementById("page-start");
  const pageEnd = document.getElementById("page-end");
  const tabs = Array.from(document.querySelectorAll(".tab:not(.tab-manage)"));
  const lang = binder.dataset.lang;
  const weekStart = Number(binder.dataset.weekStart || 1);
  const rtl = document.documentElement.dir === "rtl";

  let messages = {};
  let section = "calendar";
  // Aktuelles Register (ID aus der Datenbank, 0 ohne Datenbank).
  let currentReg = 0;
  const regQ = (sep) => (currentReg ? `${sep}register=${currentReg}` : "");
  const regBody = () => (currentReg ? { registerId: currentReg } : {});
  const defaultTab = (kind) => tabs.find((b) => b.dataset.tab === kind && b.hasAttribute("data-default")) || tabs.find((b) => b.dataset.tab === kind);

  // Eigene Registerfarben: Planerfarben zeigen auf die Themenfarben, sonst #rrggbb.
  const paletteVar = { red: "calendar", orange: "todo", green: "addresses", blue: "notes", purple: "planner", brown: "anniversaries" };
  const colorValue = (c) => (paletteVar[c] ? `var(--lo-tab-${paletteVar[c]})` : /^#[0-9a-fA-F]{6}$/.test(c || "") ? c : "");
  tabs.forEach((b) => {
    const v = colorValue(b.dataset.color);
    if (v) b.style.setProperty("--tab-color", v);
  });
  let weekAnchor = startOfWeek(new Date());

  // Auswahl von Sprache und Thema sofort übernehmen.
  document.querySelectorAll("[data-autosubmit]").forEach((el) =>
    el.addEventListener("change", () => el.form.submit())
  );

  const t = (key, vars = {}) =>
    (messages[key] || key).replace(/\{(\w+)\}/g, (_, k) => (k in vars ? vars[k] : `{${k}}`));

  const el = (tag, attrs = {}, ...children) => {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (k === "class") node.className = v;
      else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
      else node.setAttribute(k, v);
    }
    for (const c of children) node.append(c);
    return node;
  };

  const fmt = (opts) => new Intl.DateTimeFormat(lang, opts);
  const fmtNum = new Intl.NumberFormat(lang);

  function startOfWeek(d) {
    const x = new Date(d.getFullYear(), d.getMonth(), d.getDate());
    const diff = (x.getDay() - weekStart + 7) % 7;
    x.setDate(x.getDate() - diff);
    return x;
  }

  function addDays(d, n) {
    const x = new Date(d);
    x.setDate(x.getDate() + n);
    return x;
  }

  // Kalenderwoche nach ISO 8601.
  function isoWeek(d) {
    const x = new Date(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()));
    const day = x.getUTCDay() || 7;
    x.setUTCDate(x.getUTCDate() + 4 - day);
    const yearStart = new Date(Date.UTC(x.getUTCFullYear(), 0, 1));
    return Math.ceil(((x - yearStart) / 86400000 + 1) / 7);
  }

  const sameDay = (a, b) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();

  function setPaper(paper) {
    for (const p of [pageStart, pageEnd]) {
      p.className = p.className.replace(/\bpaper-\S+/g, "").trim();
      p.classList.add(`paper-${paper}`);
    }
  }

  function turn() {
    for (const p of [pageStart, pageEnd]) {
      p.classList.remove("turning");
      void p.offsetWidth; // Animation neu starten
      p.classList.add("turning");
    }
  }

  // ---------- Abschnitte ----------

  // ---------- Termine ----------

  let events = [];
  let eventsLoaded = false;
  const dialog = document.getElementById("event-dialog");
  const form = dialog && dialog.querySelector("form");

  const pad = (n) => String(n).padStart(2, "0");
  const dateKey = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  const utcKey = (d) => `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`;
  const timeValue = (d) => `${pad(d.getHours())}:${pad(d.getMinutes())}`;

  async function api(method, url, body) {
    const opts = { method, headers: { "X-LetsOrganize": "1" } };
    if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(url, opts);
    if (!res.ok) {
      let msg = res.statusText;
      try { const j = await res.json(); msg = j.field ? `${j.field}: ${j.message}` : j.message || msg; } catch (_) {}
      throw new Error(msg);
    }
    return res.status === 204 ? null : res.json();
  }

  async function loadWeek() {
    const from = weekAnchor;
    const to = addDays(weekAnchor, 7);
    try {
      events = await api("GET", `/api/events?from=${encodeURIComponent(from.toISOString())}&to=${encodeURIComponent(to.toISOString())}`);
      eventsLoaded = true;
    } catch (_) {
      events = [];
      eventsLoaded = false;
    }
  }

  // Termine, die den Tag d (lokale Zeit) berühren.
  function eventsOn(d) {
    const key = dateKey(d);
    const dayStart = d;
    const dayEnd = addDays(d, 1);
    return events.filter((e) => {
      const s = new Date(e.start);
      const en = new Date(e.end);
      if (e.allDay) return utcKey(s) <= key && key < utcKey(en);
      return s < dayEnd && (en > dayStart || (+en === +s && s >= dayStart));
    });
  }

  function eventLabel(e, d) {
    if (e.allDay) return e.title;
    const s = new Date(e.start);
    const time = sameDay(s, d) ? fmt({ hour: "2-digit", minute: "2-digit" }).format(s) : "…";
    return `${time}  ${e.title}`;
  }

  // ---------- Kalender ----------

  let calendars = [];
  const calOf = (id) => calendars.find((c) => c.remoteId === (id || "primary")) || null;
  const isHex = (c) => /^#[0-9a-fA-F]{6}$/.test(c || "");

  async function loadCalendars() {
    try {
      calendars = await api("GET", "/api/calendars");
    } catch (_) {
      calendars = [];
    }
  }

  function fillCalendarPick(e) {
    const pick = form.querySelector(".calendar-pick");
    const sel = form.elements.calendarId;
    const cal = e ? calOf(e.calendarId) : null;
    const writable = calendars.filter((c) => c.enabled && c.writable);
    // Ohne Google-Hauptkalender (nur lokale Kalender, z. B. aus dem Import)
    // bleibt der eigene Kalender dieses Rechners die Vorgabe.
    const hasPrimary = calendars.some((c) => c.primary);
    sel.replaceChildren(...writable.map((c) => el("option", { value: c.remoteId }, c.name)));
    if (!hasPrimary) sel.prepend(el("option", { value: "" }, t("tab.calendar")));
    if (cal && !writable.includes(cal)) sel.append(el("option", { value: cal.remoteId }, cal.name));
    pick.hidden = calendars.length === 0;
    sel.value = cal ? cal.remoteId : hasPrimary ? "primary" : "";
    // Bestehende Termine können noch nicht in einen anderen Kalender wechseln.
    sel.disabled = !!e;
    pick.title = e ? t("cal.moveLater") : "";
    const readonly = !!(cal && !cal.writable);
    const hint = form.querySelector(".readonly-hint");
    hint.hidden = !readonly;
    hint.textContent = readonly ? t("cal.readonlyHint", { name: cal.name }) : "";
    form.querySelectorAll("input, textarea, select").forEach((n) => {
      if (n.name !== "calendarId") n.disabled = readonly;
    });
    dialog.querySelector("button[value=save]").hidden = readonly;
    return readonly;
  }

  // ---------- Wiederholung ----------

  const dayCodes = ["MO", "TU", "WE", "TH", "FR", "SA", "SU"]; // Montag = 0
  const weekdayBox = dialog && dialog.querySelector(".weekdays");
  if (weekdayBox) {
    // Anzeige ab dem Wochenbeginn der Sprache, z. B. Samstag im Arabischen.
    const first = (weekStart + 6) % 7;
    for (let i = 0; i < 7; i++) {
      const idx = (first + i) % 7;
      const label = fmt({ weekday: "short" }).format(new Date(2026, 10, 30 + idx)); // 30.11.2026 ist ein Montag
      weekdayBox.append(el("label", {}, el("input", { type: "checkbox", name: "byday", value: dayCodes[idx] }), label));
    }
  }

  function parseRule(rule) {
    const out = { freq: "", interval: 1, byday: [], count: 0, until: "" };
    for (const part of (rule || "").split(";")) {
      const [k, v] = part.split("=");
      if (k === "FREQ") out.freq = v;
      else if (k === "INTERVAL") out.interval = Number(v);
      else if (k === "BYDAY") out.byday = v.split(",");
      else if (k === "COUNT") out.count = Number(v);
      else if (k === "UNTIL") out.until = `${v.slice(0, 4)}-${v.slice(4, 6)}-${v.slice(6, 8)}`;
      else if (k) out.other = true;
    }
    return out;
  }

  function fillRepeat(rule, start) {
    const f = form.elements;
    const custom = f.repeat.querySelector("option[value=custom]");
    custom.hidden = true;
    form.dataset.customRule = "";
    f.repeatEnd.value = "never";
    f.until.value = "";
    f.count.value = "";
    const startCode = dayCodes[(start.getDay() + 6) % 7];
    form.querySelectorAll("input[name=byday]").forEach((c) => (c.checked = c.value === startCode));
    if (!rule) {
      f.repeat.value = "";
      return;
    }
    const r = parseRule(rule);
    const preset = r.freq === "WEEKLY" && r.interval === 2 ? "FREQ=WEEKLY;INTERVAL=2" : r.interval === 1 ? `FREQ=${r.freq}` : "";
    if (!preset || r.other || (r.byday.length && r.freq !== "WEEKLY")) {
      custom.hidden = false;
      f.repeat.value = "custom";
      form.dataset.customRule = rule;
    } else {
      f.repeat.value = preset;
    }
    if (r.byday.length) form.querySelectorAll("input[name=byday]").forEach((c) => (c.checked = r.byday.includes(c.value)));
    if (r.count) { f.repeatEnd.value = "count"; f.count.value = r.count; }
    if (r.until) { f.repeatEnd.value = "until"; f.until.value = r.until; }
  }

  function syncRepeat() {
    const f = form.elements;
    const on = f.repeat.value !== "";
    const editable = on && f.repeat.value !== "custom";
    form.querySelectorAll(".repeat-only").forEach((n) => (n.hidden = !editable));
    form.querySelector(".repeat-weekly").hidden = !(editable && f.repeat.value.startsWith("FREQ=WEEKLY"));
    form.querySelector(".repeat-until").hidden = f.repeatEnd.value !== "until";
    form.querySelector(".repeat-count").hidden = f.repeatEnd.value !== "count";
  }

  function buildRule() {
    const f = form.elements;
    if (!f.repeat.value) return "";
    if (f.repeat.value === "custom") return form.dataset.customRule || "";
    const parts = [f.repeat.value];
    if (f.repeat.value.startsWith("FREQ=WEEKLY")) {
      const days = Array.from(form.querySelectorAll("input[name=byday]:checked")).map((c) => c.value);
      if (days.length) parts.push(`BYDAY=${dayCodes.filter((c) => days.includes(c)).join(",")}`);
    }
    if (f.repeatEnd.value === "count" && Number(f.count.value) > 0) parts.push(`COUNT=${Number(f.count.value)}`);
    if (f.repeatEnd.value === "until" && f.until.value) parts.push(`UNTIL=${f.until.value.replace(/-/g, "")}`);
    return parts.join(";");
  }

  async function openDialog(e, day) {
    if (!dialog) return;
    // Bei einem Vorkommen einer Serie wird die Serie selbst bearbeitet.
    let occurrence = "";
    if (e && e.seriesStart) {
      occurrence = e.start;
      try { e = await api("GET", `/api/events/${e.id}`); } catch (_) {}
    }
    form.reset();
    form.dataset.id = e ? e.id : "";
    form.dataset.occurrence = occurrence;
    form.dataset.calendarId = e ? e.calendarId || "" : "";
    const recurring = !!(e && e.rrule);
    dialog.querySelector(".dialog-title").textContent = t(e ? "event.edit" : "event.new");
    const del = dialog.querySelector("[data-action=delete]");
    del.hidden = !e;
    del.textContent = t(recurring ? "repeat.deleteAll" : "event.delete");
    dialog.querySelector("[data-action=delete-occurrence]").hidden = !occurrence;
    dialog.querySelector(".series-hint").hidden = !recurring;
    dialog.querySelector(".dialog-error").textContent = "";
    const s = e ? new Date(e.start) : new Date(day.getFullYear(), day.getMonth(), day.getDate(), 9, 0);
    const en = e ? new Date(e.end) : new Date(s.getTime() + 3600000);
    form.elements.title.value = e ? e.title : "";
    form.elements.location.value = e ? e.location : "";
    form.elements.notes.value = e ? e.notes : "";
    form.elements.allDay.checked = e ? e.allDay : false;
    if (e && e.allDay) {
      form.elements.date.value = utcKey(s);
      form.elements.endDate.value = utcKey(new Date(en.getTime() - 86400000));
      form.elements.start.value = "09:00";
      form.elements.end.value = "10:00";
    } else {
      form.elements.date.value = dateKey(s);
      form.elements.endDate.value = dateKey(en);
      form.elements.start.value = timeValue(s);
      form.elements.end.value = timeValue(en);
    }
    fillRepeat(e ? e.rrule : "", e && e.allDay ? new Date(s.getUTCFullYear(), s.getUTCMonth(), s.getUTCDate()) : s);
    syncAllDay();
    syncRepeat();
    if (fillCalendarPick(e)) {
      del.hidden = true;
      dialog.querySelector("[data-action=delete-occurrence]").hidden = true;
    }
    dialog.showModal();
    form.elements.title.focus();
  }

  function syncAllDay() {
    const allDay = form.elements.allDay.checked;
    form.querySelectorAll(".time-only").forEach((n) => (n.hidden = allDay));
  }

  function readForm() {
    const [y, m, d] = form.elements.date.value.split("-").map(Number);
    const [y2, m2, d2] = (form.elements.endDate.value || form.elements.date.value).split("-").map(Number);
    let start, end;
    if (form.elements.allDay.checked) {
      start = new Date(Date.UTC(y, m - 1, d));
      end = new Date(Date.UTC(y2, m2 - 1, d2 + 1));
    } else {
      const [sh, sm] = form.elements.start.value.split(":").map(Number);
      const [eh, em] = form.elements.end.value.split(":").map(Number);
      start = new Date(y, m - 1, d, sh, sm);
      end = new Date(y2, m2 - 1, d2, eh, em);
    }
    return {
      title: form.elements.title.value,
      location: form.elements.location.value,
      notes: form.elements.notes.value,
      allDay: form.elements.allDay.checked,
      start: start.toISOString(),
      end: end.toISOString(),
      rrule: buildRule(),
      timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone || "",
      calendarId: calendars.length ? form.elements.calendarId.value : (form.dataset.calendarId || ""),
    };
  }

  if (form) {
    form.elements.allDay.addEventListener("change", syncAllDay);
    form.elements.repeat.addEventListener("change", syncRepeat);
    form.elements.repeatEnd.addEventListener("change", syncRepeat);
    dialog.querySelector("[data-action=delete-occurrence]").addEventListener("click", async () => {
      const id = form.dataset.id;
      const occ = form.dataset.occurrence;
      if (!id || !occ) return;
      try {
        await api("DELETE", `/api/events/${id}?occurrence=${encodeURIComponent(new Date(occ).toISOString().replace(".000Z", "Z"))}`);
        dialog.close();
        await loadWeek();
        render(false);
      } catch (err) {
        dialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
    form.elements.date.addEventListener("change", () => {
      if (!form.elements.endDate.value || form.elements.endDate.value < form.elements.date.value) form.elements.endDate.value = form.elements.date.value;
    });
    form.addEventListener("submit", async (ev) => {
      if (ev.submitter && ev.submitter.value === "cancel") return;
      ev.preventDefault();
      const id = form.dataset.id;
      try {
        await api(id ? "PUT" : "POST", id ? `/api/events/${id}` : "/api/events", readForm());
        dialog.close();
        await loadWeek();
        render(false);
      } catch (err) {
        dialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
    dialog.querySelector("[data-action=delete]").addEventListener("click", async () => {
      const id = form.dataset.id;
      if (!id) return;
      try {
        await api("DELETE", `/api/events/${id}`);
        dialog.close();
        await loadWeek();
        render(false);
      } catch (err) {
        dialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
  }

  // Farbe des Kalenders über eine CSS-Variable (erlaubt unter der CSP, anders als style="…").
  function withColor(node, e) {
    const cal = calOf(e.calendarId);
    if (cal && isHex(cal.color)) node.style.setProperty("--event-color", cal.color);
    return node;
  }

  function dayBlock(d) {
    const today = sameDay(d, new Date());
    const dow = d.getDay();
    const weekend = dow === (weekStart + 5) % 7 || dow === (weekStart + 6) % 7;
    const list = eventsOn(d);
    const items = list.length
      ? list.map((e) =>
          withColor(el("button", { type: "button", class: `event${e.allDay ? " all-day" : ""}${calOf(e.calendarId) && !calOf(e.calendarId).writable ? " readonly" : ""}`,
            title: [e.title, e.location, calOf(e.calendarId) && calendars.length > 1 ? calOf(e.calendarId).name : ""].filter(Boolean).join(" · "),
            onclick: (ev) => { ev.stopPropagation(); openDialog(e); } }, eventLabel(e, d),
            e.rrule ? el("span", { class: "repeat-mark", "aria-label": t("repeat.symbol"), title: t("repeat.symbol") }, "↻") : ""), e))
      : [el("div", { class: "day-empty" }, t("calendar.empty"))];
    const block = el(
      "div",
      { class: `day${today ? " today" : ""}${weekend ? " weekend" : ""}` },
      el(
        "div",
        { class: "day-head" },
        el("span", { class: "day-num" }, fmt({ day: "numeric" }).format(d)),
        el("span", { class: "day-name" }, fmt({ weekday: "long" }).format(d)),
        eventsLoaded
          ? el("button", { type: "button", class: "day-add", "aria-label": t("event.new"), title: t("event.new"),
              onclick: (ev) => { ev.stopPropagation(); openDialog(null, d); } }, "+")
          : ""
      ),
      el("div", { class: "day-events" }, ...items)
    );
    if (eventsLoaded) block.addEventListener("dblclick", () => openDialog(null, d));
    return block;
  }

  function renderCalendar() {
    const days = Array.from({ length: 7 }, (_, i) => addDays(weekAnchor, i));
    const monthTitle = fmt({ month: "long", year: "numeric" }).format(days[0]);
    const week = t("calendar.week", { n: fmtNum.format(isoWeek(days[3])) });

    const nav = el(
      "div",
      { class: "nav" },
      el("button", { type: "button", "aria-label": t("calendar.prev"), title: t("calendar.prev"),
        onclick: () => goWeek(-7) }, rtl ? "›" : "‹"),
      el("button", { type: "button", onclick: () => goWeek(0) }, t("calendar.today")),
      el("button", { type: "button", "aria-label": t("calendar.next"), title: t("calendar.next"),
        onclick: () => goWeek(7) }, rtl ? "‹" : "›")
    );

    pageStart.replaceChildren(
      el("header", { class: "page-head" }, el("h1", {}, monthTitle), el("span", { class: "meta" }, week)),
      el("div", { class: "days" }, ...days.slice(0, 3).map(dayBlock))
    );
    pageEnd.replaceChildren(
      el("header", { class: "page-head" }, el("h2", {}, t("tab.calendar")), nav),
      el("div", { class: "days" }, ...days.slice(3).map(dayBlock))
    );
  }

  async function goWeek(delta) {
    weekAnchor = delta === 0 ? startOfWeek(new Date()) : addDays(weekAnchor, delta);
    await loadWeek();
    render(true);
  }

  // ---------- Aufgaben ----------

  let tasksOpen = [];
  let tasksDone = [];
  let tasksLoaded = false;
  const taskDialog = document.getElementById("task-dialog");
  const taskForm = taskDialog && taskDialog.querySelector("form");

  async function loadTasks() {
    try {
      [tasksOpen, tasksDone] = await Promise.all([
        api("GET", `/api/tasks?status=open${regQ("&")}`),
        api("GET", `/api/tasks?status=done&limit=30${regQ("&")}`),
      ]);
      tasksLoaded = true;
    } catch (_) {
      tasksOpen = [];
      tasksDone = [];
      tasksLoaded = false;
    }
  }

  async function refreshTasks() {
    await loadTasks();
    if (section === "todo") render(false);
  }

  function dueInfo(due) {
    if (!due) return null;
    const [y, m, d] = due.split("-").map(Number);
    const date = new Date(y, m - 1, d);
    const today = new Date();
    const t0 = new Date(today.getFullYear(), today.getMonth(), today.getDate());
    const days = Math.round((date - t0) / 86400000);
    let cls = "";
    if (days < 0) cls = "overdue";
    else if (days === 0) cls = "due-today";
    const text = days === 0 ? t("calendar.today") : fmt({ day: "numeric", month: "short" }).format(date);
    return { cls, text, title: fmt({ dateStyle: "full" }).format(date) };
  }

  function taskRow(task) {
    const box = el("input", { type: "checkbox", "aria-label": t(task.done ? "task.reopen" : "task.complete") });
    box.checked = task.done;
    box.addEventListener("change", async () => {
      box.disabled = true;
      try {
        await api("PUT", `/api/tasks/${task.id}/done`, { done: box.checked });
      } catch (_) {
        box.checked = !box.checked;
      }
      refreshTasks();
    });
    const due = dueInfo(task.due);
    return el(
      "li",
      { class: `task${task.done ? " done" : ""} prio-${task.priority}` },
      box,
      el("button", { type: "button", class: "task-title", title: task.notes || task.title, onclick: () => openTaskDialog(task) },
        task.priority > 0 ? el("span", { class: "prio", "aria-label": t(`task.priority${task.priority}`) }, "!".repeat(task.priority)) : "",
        task.title),
      due ? el("span", { class: `due ${due.cls}`, title: due.title }, due.text) : ""
    );
  }

  function renderTodo() {
    const add = el("input", { class: "task-add", type: "text", maxlength: "500", placeholder: t("task.addPlaceholder"), "aria-label": t("task.new") });
    add.addEventListener("keydown", async (ev) => {
      if (ev.key !== "Enter" || !add.value.trim()) return;
      ev.preventDefault();
      const title = add.value;
      add.value = "";
      try {
        await api("POST", "/api/tasks", { title, ...regBody() });
      } catch (_) {
        add.value = title;
      }
      await refreshTasks();
      const again = pageStart.querySelector(".task-add");
      if (again) again.focus();
    });
    const openList = tasksOpen.length
      ? el("ul", { class: "tasks" }, ...tasksOpen.map(taskRow))
      : el("p", { class: "soon" }, t(tasksLoaded ? "task.noneOpen" : "section.soon"));
    pageStart.replaceChildren(
      el("header", { class: "page-head" }, el("h1", {}, tabTitle()),
        el("span", { class: "meta" }, t("task.openCount", { n: fmtNum.format(tasksOpen.length) }))),
      tasksLoaded ? add : "",
      openList
    );
    pageEnd.replaceChildren(
      el("header", { class: "page-head" }, el("h2", {}, t("task.done"))),
      tasksDone.length ? el("ul", { class: "tasks" }, ...tasksDone.map(taskRow)) : el("p", { class: "soon" }, t("task.noneDone"))
    );
  }

  function openTaskDialog(task) {
    if (!taskDialog) return;
    taskForm.reset();
    taskForm.dataset.id = task ? task.id : "";
    taskDialog.querySelector(".dialog-title").textContent = t(task ? "task.edit" : "task.new");
    taskDialog.querySelector("[data-action=delete]").hidden = !task;
    taskDialog.querySelector(".dialog-error").textContent = "";
    const f = taskForm.elements;
    f.title.value = task ? task.title : "";
    f.due.value = task && task.due ? task.due : "";
    f.priority.value = String(task ? task.priority : 0);
    f.notes.value = task ? task.notes : "";
    f.done.checked = task ? task.done : false;
    taskForm._task = task;
    taskDialog.showModal();
    f.title.focus();
  }

  if (taskForm) {
    taskForm.addEventListener("submit", async (ev) => {
      if (ev.submitter && ev.submitter.value === "cancel") return;
      ev.preventDefault();
      const f = taskForm.elements;
      const id = taskForm.dataset.id;
      const old = taskForm._task;
      const body = {
        title: f.title.value,
        notes: f.notes.value,
        due: f.due.value || null,
        priority: Number(f.priority.value),
        done: f.done.checked,
        position: old ? old.position : 0,
      };
      try {
        await api(id ? "PUT" : "POST", id ? `/api/tasks/${id}` : "/api/tasks", { ...body, ...regBody() });
        taskDialog.close();
        refreshTasks();
      } catch (err) {
        taskDialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
    taskDialog.querySelector("[data-action=delete]").addEventListener("click", async () => {
      const id = taskForm.dataset.id;
      if (!id) return;
      try {
        await api("DELETE", `/api/tasks/${id}`);
        taskDialog.close();
        refreshTasks();
      } catch (err) {
        taskDialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
  }

  // ---------- Planer ----------

  let plannerYear = new Date().getFullYear();
  let plannerEntries = [];
  let plannerLoaded = false;
  const plannerDialog = document.getElementById("planner-dialog");
  const plannerForm = plannerDialog && plannerDialog.querySelector("form");

  async function loadPlanner() {
    try {
      plannerEntries = await api("GET", `/api/planner?year=${plannerYear}${regQ("&")}`);
      plannerLoaded = true;
    } catch (_) {
      plannerEntries = [];
      plannerLoaded = false;
    }
  }

  async function refreshPlanner() {
    await loadPlanner();
    if (section === "planner") render(false);
  }

  const isoDay = (y, m, d) => `${y}-${pad(m + 1)}-${pad(d)}`;
  const entryOn = (key) => plannerEntries.find((e) => e.firstDay <= key && key <= e.lastDay);

  function formatDay(key) {
    const [y, m, d] = key.split("-").map(Number);
    return fmt({ day: "numeric", month: "short" }).format(new Date(y, m - 1, d));
  }

  function renderPlanner() {
    const year = plannerYear;
    const grid = (from, to) => {
      const g = el("div", { class: "planner" }, el("span"));
      for (let d = 1; d <= 31; d++) g.append(el("span", { class: "h" }, d % 5 === 0 || d === 1 ? fmtNum.format(d) : ""));
      for (let m = from; m < to; m++) {
        g.append(el("span", { class: "m" }, fmt({ month: "short" }).format(new Date(year, m, 1))));
        const len = new Date(year, m + 1, 0).getDate();
        for (let d = 1; d <= 31; d++) {
          if (d > len) { g.append(el("span", { class: "d x" })); continue; }
          const date = new Date(year, m, d);
          const dow = date.getDay();
          const we = dow === (weekStart + 5) % 7 || dow === (weekStart + 6) % 7;
          const key = isoDay(year, m, d);
          const entry = entryOn(key);
          const title = fmt({ dateStyle: "full" }).format(date) + (entry ? ` – ${entry.title}` : "");
          const cell = el("button", {
            type: "button",
            class: `d${we ? " we" : ""}${entry ? ` mark c-${entry.color}` : ""}${sameDay(date, new Date()) ? " today" : ""}`,
            title, "aria-label": title,
          });
          if (plannerLoaded) cell.addEventListener("click", () => openPlannerDialog(entry || null, key));
          else cell.disabled = true;
          g.append(cell);
        }
      }
      return g;
    };
    const legend = (from, to) => {
      const half = plannerEntries.filter((e) => {
        const a = e.firstDay.slice(0, 7), b = e.lastDay.slice(0, 7);
        return a <= `${year}-${pad(to)}` && b >= `${year}-${pad(from + 1)}`;
      });
      return el("ul", { class: "planner-legend" }, ...half.map((e) =>
        el("li", {}, el("button", { type: "button", onclick: () => openPlannerDialog(e) },
          el("span", { class: `swatch c-${e.color}` }),
          el("span", { class: "legend-title" }, e.title),
          el("span", { class: "legend-dates" }, e.firstDay === e.lastDay ? formatDay(e.firstDay) : `${formatDay(e.firstDay)} – ${formatDay(e.lastDay)}`)))));
    };
    const yearText = fmt({ year: "numeric" }).format(new Date(year, 0, 1));
    const nav = el("div", { class: "nav" },
      el("button", { type: "button", "aria-label": t("planner.prevYear"), title: t("planner.prevYear"), onclick: () => { plannerYear--; refreshPlanner(); } }, rtl ? "›" : "‹"),
      el("button", { type: "button", onclick: () => { plannerYear = new Date().getFullYear(); refreshPlanner(); } }, t("calendar.today")),
      el("button", { type: "button", "aria-label": t("planner.nextYear"), title: t("planner.nextYear"), onclick: () => { plannerYear++; refreshPlanner(); } }, rtl ? "‹" : "›"));
    pageStart.replaceChildren(
      el("header", { class: "page-head" }, el("h1", {}, tabTitle()), el("span", { class: "meta" }, yearText)),
      grid(0, 6), legend(0, 6)
    );
    pageEnd.replaceChildren(
      el("header", { class: "page-head" }, el("h2", {}, yearText), nav),
      grid(6, 12), legend(6, 12)
    );
  }

  function openPlannerDialog(entry, day) {
    if (!plannerDialog) return;
    plannerForm.reset();
    plannerForm.dataset.id = entry ? entry.id : "";
    plannerDialog.querySelector(".dialog-title").textContent = t(entry ? "planner.edit" : "planner.new");
    plannerDialog.querySelector("[data-action=delete]").hidden = !entry;
    plannerDialog.querySelector(".dialog-error").textContent = "";
    const f = plannerForm.elements;
    f.title.value = entry ? entry.title : "";
    f.firstDay.value = entry ? entry.firstDay : day;
    f.lastDay.value = entry ? entry.lastDay : day;
    const color = entry ? entry.color : "blue";
    plannerForm.querySelectorAll("input[name=color]").forEach((r) => (r.checked = r.value === color));
    plannerDialog.showModal();
    f.title.focus();
  }

  // ---------- Notizen ----------

  let notes = [];
  let notesLoaded = false;
  let noteSelected = null;
  let noteTimer = 0;
  let noteSaving = Promise.resolve();

  async function loadNotes() {
    try {
      notes = await api("GET", `/api/notes${regQ("?")}`);
      notesLoaded = true;
    } catch (_) {
      notes = [];
      notesLoaded = false;
    }
    if (noteSelected) noteSelected = notes.find((n) => n.id === noteSelected.id) || null;
  }

  const noteLabel = (n) => n.title || (n.body.split("\n").find((l) => l.trim()) || "").slice(0, 80) || t("note.untitled");

  function saveNoteSoon(n, status) {
    clearTimeout(noteTimer);
    status.textContent = t("note.saving");
    noteTimer = setTimeout(() => {
      noteSaving = noteSaving.then(async () => {
        try {
          const saved = await api("PUT", `/api/notes/${n.id}`, { title: n.title, body: n.body, position: n.position });
          Object.assign(n, saved);
          status.textContent = t("note.saved");
          const row = pageStart.querySelector(`[data-note="${n.id}"] .note-title`);
          if (row) row.textContent = noteLabel(n);
        } catch (err) {
          status.textContent = `${t("event.error")} ${err.message}`;
        }
      });
    }, 700);
  }

  function renderNotes() {
    const list = notes.length
      ? el("ul", { class: "note-list" }, ...notes.map((n) =>
          el("li", { "data-note": n.id }, el("button", {
            type: "button", class: `note-row${noteSelected && noteSelected.id === n.id ? " selected" : ""}`,
            onclick: async () => { await noteSaving; noteSelected = n; render(false); },
          }, el("span", { class: "note-title" }, noteLabel(n)),
             el("span", { class: "note-date" }, fmt({ day: "numeric", month: "short" }).format(new Date(n.updatedAt)))))))
      : el("p", { class: "soon" }, t(notesLoaded ? "note.none" : "section.soon"));
    pageStart.replaceChildren(
      el("header", { class: "page-head" }, el("h1", {}, tabTitle()),
        notesLoaded ? el("div", { class: "nav" }, el("button", { type: "button", onclick: newNote }, `+ ${t("note.new")}`)) : ""),
      list
    );
    if (!noteSelected) {
      pageEnd.replaceChildren(el("p", { class: "soon" }, t(notes.length ? "note.pick" : "note.none")));
      return;
    }
    const n = noteSelected;
    const status = el("span", { class: "meta note-status" }, "");
    const title = el("input", { class: "note-title-input", maxlength: "500", placeholder: t("note.titlePlaceholder"), "aria-label": t("note.titlePlaceholder") });
    title.value = n.title;
    const body = el("textarea", { class: "note-body", maxlength: "200000", "aria-label": t("tab.notes") });
    body.value = n.body;
    const onInput = () => {
      n.title = title.value;
      n.body = body.value;
      if (!n.title.trim() && !n.body.trim()) return;
      saveNoteSoon(n, status);
    };
    title.addEventListener("input", onInput);
    body.addEventListener("input", onInput);
    pageEnd.replaceChildren(
      el("header", { class: "page-head note-head" }, title,
        el("div", { class: "nav" }, status,
          el("button", { type: "button", class: "danger", onclick: async () => {
            clearTimeout(noteTimer);
            await noteSaving;
            try { await api("DELETE", `/api/notes/${n.id}`); } catch (_) {}
            noteSelected = null;
            await loadNotes();
            render(false);
          } }, t("event.delete")))),
      body
    );
  }

  async function newNote() {
    try {
      const n = await api("POST", "/api/notes", { title: t("note.untitled"), body: "", ...regBody() });
      await loadNotes();
      noteSelected = notes.find((x) => x.id === n.id) || n;
      render(false);
      const input = pageEnd.querySelector(".note-title-input");
      if (input) { input.focus(); input.select(); }
    } catch (_) {}
  }

  // ---------- Jahrestage ----------

  let anniversaries = [];
  let anniversariesLoaded = false;
  const annDialog = document.getElementById("anniversary-dialog");
  const annForm = annDialog && annDialog.querySelector("form");

  async function loadAnniversaries() {
    try {
      anniversaries = await api("GET", `/api/anniversaries${regQ("?")}`);
      anniversariesLoaded = true;
    } catch (_) {
      anniversaries = [];
      anniversariesLoaded = false;
    }
  }

  async function refreshAnniversaries() {
    await loadAnniversaries();
    if (section === "anniversaries") render(false);
  }

  function renderAnniversaries() {
    const thisYear = new Date().getFullYear();
    const today = new Date();
    const months = (from, to) => el("div", { class: "ann-months" }, ...Array.from({ length: to - from }, (_, i) => {
      const m = from + i + 1;
      const items = anniversaries.filter((a) => a.month === m);
      return el("section", { class: "ann-month" },
        el("h3", {}, fmt({ month: "long" }).format(new Date(2000, m - 1, 1)),
          anniversariesLoaded ? el("button", { type: "button", class: "day-add", "aria-label": t("ann.new"), title: t("ann.new"), onclick: () => openAnnDialog(null, m) }, "+") : ""),
        el("ul", {}, ...items.map((a) => {
          const age = a.year ? thisYear - a.year : null;
          const isToday = a.month === today.getMonth() + 1 && a.day === today.getDate();
          return el("li", { class: isToday ? "today" : "" },
            el("button", { type: "button", class: `ann-item ${a.kind}`, onclick: () => a.kind === "custom" ? openAnnDialog(a) : showContact(a.contactId) },
              el("span", { class: "ann-day" }, fmtNum.format(a.day)),
              el("span", { class: "ann-title" }, a.title),
              a.kind === "birthday" ? el("span", { class: "ann-kind" }, t("contact.birthday")) : "",
              age !== null && age > 0 ? el("span", { class: "ann-age" }, t("ann.age", { n: fmtNum.format(age) })) : ""));
        })));
    }));
    pageStart.replaceChildren(
      el("header", { class: "page-head" }, el("h1", {}, tabTitle()),
        el("span", { class: "meta" }, fmt({ year: "numeric" }).format(new Date(thisYear, 0, 1)))),
      months(0, 6)
    );
    pageEnd.replaceChildren(
      el("header", { class: "page-head" }, el("h2", {}, "\u00a0")),
      months(6, 12)
    );
  }

  async function showContact(id) {
    await loadContacts();
    const c = contacts.find((x) => x.id === id);
    if (!c) return;
    contactSelected = c;
    contactSearch = "";
    contactLetter = registerOf(c);
    section = "addresses";
    currentReg = Number((defaultTab("addresses") || {}).dataset?.register || 0);
    await loadContacts();
    contactSelected = contacts.find((x) => x.id === id) || contactSelected;
    render(true);
  }

  function openAnnDialog(a, month) {
    if (!annDialog) return;
    annForm.reset();
    annForm.dataset.id = a ? a.id : "";
    annDialog.querySelector(".dialog-title").textContent = t(a ? "ann.edit" : "ann.new");
    annDialog.querySelector("[data-action=delete]").hidden = !a;
    annDialog.querySelector(".dialog-error").textContent = "";
    const f = annForm.elements;
    f.title.value = a ? a.title : "";
    const sel = f.month;
    if (!sel.options.length) {
      for (let m = 1; m <= 12; m++) sel.append(el("option", { value: String(m) }, fmt({ month: "long" }).format(new Date(2000, m - 1, 1))));
    }
    sel.value = String(a ? a.month : month || new Date().getMonth() + 1);
    f.day.value = a ? a.day : "";
    f.year.value = a && a.year ? a.year : "";
    annDialog.showModal();
    f.title.focus();
  }

  // ---------- Google ----------

  const gButton = document.getElementById("google-button");
  const gDialog = document.getElementById("google-dialog");
  let gStatus = null;
  let gDisconnectArmed = false;

  async function loadGoogle() {
    try {
      gStatus = await api("GET", "/api/google/status");
    } catch (_) {
      gStatus = null; // ohne Datenbank oder ohne Google-Modul
    }
    if (!gButton) return;
    gButton.hidden = !gStatus;
    if (!gStatus) return;
    gButton.dataset.state = gStatus.running ? "running" : gStatus.lastError ? "error" : gStatus.connected ? "connected" : "off";
    gButton.title = gStatus.connected ? t("google.connectedAs", { email: gStatus.email }) : t("google.title");
    if (gDialog && gDialog.open) renderGoogle();
  }

  function renderGoogle(message, error) {
    const st = gStatus || {};
    const q = (sel) => gDialog.querySelector(sel);
    q(".google-state").textContent = message || (!st.configured ? t("google.notConfigured")
      : st.connected ? t("google.connectedAs", { email: st.email }) : t("google.notConnected"));
    let detail = "";
    if (st.connected) {
      detail = st.lastSync && !st.lastSync.startsWith("0001")
        ? t("google.lastSync", { time: fmt({ dateStyle: "medium", timeStyle: "short" }).format(new Date(st.lastSync)) })
        : `${t("google.never")} ${t("google.firstSync")}`;
      if (st.report) {
        detail += " " + t("google.report", {
          pulled: fmtNum.format(st.report.pulled),
          pushed: fmtNum.format(st.report.pushed),
          deleted: fmtNum.format(st.report.deleted + st.report.removed),
        });
      }
    } else if (st.configured) {
      detail = t("google.firstSync");
    }
    q(".google-detail").textContent = st.running ? t("google.syncing") : detail;
    const box = q(".google-calendars");
    box.hidden = !st.connected || calendars.length === 0;
    box.querySelector("ul").replaceChildren(...calendars.map((c) => {
      const check = el("input", { type: "checkbox" });
      check.checked = c.enabled;
      check.addEventListener("change", async () => {
        check.disabled = true;
        try {
          await api("PUT", `/api/calendars/${c.id}`, { enabled: check.checked });
          c.enabled = check.checked;
          if (check.checked) api("POST", "/api/google/sync", {}).then(reloadAll, () => {});
          await loadWeek();
          render(false);
        } catch (_) {
          check.checked = !check.checked;
        }
        check.disabled = false;
      });
      const swatch = el("span", { class: "swatch" });
      if (isHex(c.color)) swatch.style.setProperty("--cal-color", c.color);
      return el("li", {}, el("label", {}, check, swatch, el("span", {}, c.name),
        c.writable ? "" : el("span", { class: "role" }, `(${t("cal.readonly")})`)));
    }));
    q(".google-problems").replaceChildren(...((st.report && st.report.problems) || []).map((p) => el("li", {}, p)));
    q(".dialog-error").textContent = error || (st.lastError ? `${t("google.error")} ${st.lastError}` : "");
    q("[data-action=connect]").hidden = !st.configured || st.connected;
    q("[data-action=sync]").hidden = !st.connected;
    q("[data-action=sync]").disabled = !!st.running;
    const dis = q("[data-action=disconnect]");
    dis.hidden = !st.connected;
    dis.textContent = t(gDisconnectArmed ? "google.disconnectSure" : "google.disconnect");
  }

  async function reloadAll() {
    await loadCalendars();
    if (loaders[section]) await loaders[section]();
    render(false);
  }

  if (gButton && gDialog) {
    gButton.addEventListener("click", async () => {
      gDisconnectArmed = false;
      await Promise.all([loadGoogle(), loadCalendars()]);
      renderGoogle();
      gDialog.showModal();
    });
    gDialog.querySelector("[data-action=connect]").addEventListener("click", async () => {
      try {
        const res = await api("POST", "/api/google/connect", {});
        window.location.assign(res.url);
      } catch (err) {
        renderGoogle(null, err.message);
      }
    });
    gDialog.querySelector("[data-action=sync]").addEventListener("click", async () => {
      gStatus = Object.assign({}, gStatus, { running: true });
      renderGoogle();
      gButton.dataset.state = "running";
      try {
        await api("POST", "/api/google/sync", {});
      } catch (_) {}
      await loadGoogle();
      renderGoogle();
      reloadAll();
    });
    gDialog.querySelector("[data-action=disconnect]").addEventListener("click", async () => {
      if (!gDisconnectArmed) {
        gDisconnectArmed = true;
        renderGoogle();
        return;
      }
      gDisconnectArmed = false;
      try {
        await api("DELETE", "/api/google");
      } catch (err) {
        renderGoogle(null, err.message);
        return;
      }
      await loadGoogle();
      renderGoogle();
    });
  }

  // Rückkehr von der Google-Anmeldung: Ergebnis zeigen, Adresse aufräumen.
  async function handleGoogleReturn() {
    const params = new URLSearchParams(window.location.search);
    const result = params.get("google");
    if (!result || !gDialog) return;
    history.replaceState(null, "", window.location.pathname);
    await loadGoogle();
    if (result === "connected") {
      renderGoogle(t("google.connected"));
      gDialog.showModal();
      // Gleich den ersten Abgleich anstoßen.
      gDialog.querySelector("[data-action=sync]").click();
    } else {
      renderGoogle(null, `${t("google.failed")} ${params.get("message") || ""}`);
      gDialog.showModal();
    }
  }

  // Status regelmäßig auffrischen, damit der automatische Abgleich sichtbar ist.
  setInterval(() => { if (!document.hidden) loadGoogle(); }, 60000);

  // ---------- Anrufe ----------

  let calls = [];
  let callsLoaded = false;
  const callDialog = document.getElementById("call-dialog");
  const callForm = callDialog && callDialog.querySelector("form");

  async function loadCalls() {
    try {
      calls = await api("GET", `/api/calls${regQ("?")}`);
      callsLoaded = true;
    } catch (_) {
      calls = [];
      callsLoaded = false;
    }
  }

  async function refreshCalls() {
    await loadCalls();
    if (section === "calls") render(false);
  }

  function callRow(c) {
    const d = new Date(c.at);
    const box = el("input", { type: "checkbox", "aria-label": t(c.status === "done" ? "task.reopen" : "task.complete") });
    box.checked = c.status === "done";
    box.addEventListener("change", async () => {
      box.disabled = true;
      try {
        await api("PUT", `/api/calls/${c.id}`, { ...c, status: box.checked ? "done" : "planned" });
      } catch (_) {
        box.checked = !box.checked;
      }
      refreshCalls();
    });
    const tel = c.phone ? el("a", { class: "call-phone", href: `tel:${c.phone.replace(/[^+0-9]/g, "")}`, title: t("call.dial") }, c.phone) : "";
    return el("li", { class: `task call status-${c.status}` }, box,
      el("button", { type: "button", class: "task-title", title: c.notes || c.person, onclick: () => openCallDialog(c) },
        c.status === "callback" ? el("span", { class: "prio" }, "↩") : "",
        c.person || c.notes.split("\n")[0]),
      tel,
      el("span", { class: "due" }, fmt({ day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(d)));
  }

  function renderCalls() {
    const open = calls.filter((c) => c.status !== "done");
    const done = calls.filter((c) => c.status === "done");
    const tab = currentTab();
    pageStart.replaceChildren(
      el("header", { class: "page-head" }, el("h1", {}, tabTitle()),
        callsLoaded ? el("div", { class: "nav" }, el("button", { type: "button", onclick: () => openCallDialog(null) }, `+ ${t("call.new")}`)) : ""),
      open.length ? el("ul", { class: "tasks" }, ...open.map(callRow)) : el("p", { class: "soon" }, t(callsLoaded ? "call.none" : "section.soon"))
    );
    pageEnd.replaceChildren(
      el("header", { class: "page-head" }, el("h2", {}, t("call.done"))),
      done.length ? el("ul", { class: "tasks" }, ...done.map(callRow)) : el("p", { class: "soon" }, t("call.noneDone"))
    );
  }

  async function openCallDialog(c) {
    if (!callDialog) return;
    callForm.reset();
    callForm.dataset.id = c ? c.id : "";
    callForm.dataset.contactId = c && c.contactId ? c.contactId : "";
    callDialog.querySelector(".dialog-title").textContent = t(c ? "call.edit" : "call.new");
    callDialog.querySelector("[data-action=delete]").hidden = !c;
    callDialog.querySelector(".dialog-error").textContent = "";
    // Vorschläge aus dem Adressbuch (Standardregister).
    try {
      const people = await api("GET", "/api/contacts");
      const list = callDialog.querySelector("#call-people");
      list.replaceChildren(...people.map((p) => el("option", { value: p.organization && p.organization !== p.displayName ? `${p.displayName}, ${p.organization}` : p.displayName })));
      callForm._people = people;
    } catch (_) {
      callForm._people = [];
    }
    const d = c ? new Date(c.at) : new Date();
    const f = callForm.elements;
    f.person.value = c ? c.person : "";
    f.phone.value = c ? c.phone : "";
    f.date.value = dateKey(d);
    f.time.value = timeValue(d);
    f.status.value = c ? c.status : "planned";
    f.notes.value = c ? c.notes : "";
    callDialog.showModal();
    f.person.focus();
  }

  if (callForm) {
    // Kontakt aus dem Adressbuch gewählt: verknüpfen und Telefon übernehmen.
    callForm.elements.person.addEventListener("change", () => {
      const f = callForm.elements;
      const p = (callForm._people || []).find((x) => f.person.value === x.displayName || f.person.value === `${x.displayName}, ${x.organization}`);
      callForm.dataset.contactId = p ? p.id : "";
      if (p && !f.phone.value) {
        const tel = p.fields.find((x) => x.kind === "phone");
        if (tel) f.phone.value = tel.value;
      }
    });
  }
  wireDialog(callDialog, callForm, "/api/calls", (f) => {
    const [y, m, d] = f.date.value.split("-").map(Number);
    const [h, mi] = (f.time.value || "09:00").split(":").map(Number);
    return {
      at: new Date(y, m - 1, d, h, mi).toISOString(),
      person: f.person.value,
      phone: f.phone.value,
      status: f.status.value,
      notes: f.notes.value,
      contactId: callForm.dataset.contactId ? Number(callForm.dataset.contactId) : null,
      ...regBody(),
    };
  }, refreshCalls);

  // ---------- Register verwalten ----------

  const regDialog = document.getElementById("register-dialog");
  const kindNames = ["calendar", "todo", "addresses", "notes", "planner", "anniversaries", "calls"];

  async function renderRegisterDialog(error) {
    let regs = [];
    try { regs = await api("GET", "/api/registers"); } catch (err) { error = err.message; }
    const list = regDialog.querySelector(".register-list");
    const move = async (i, dir) => {
      const ids = regs.map((r) => r.id);
      const j = i + dir;
      if (j < 0 || j >= ids.length) return;
      [ids[i], ids[j]] = [ids[j], ids[i]];
      try { await api("PUT", "/api/registers/order", { ids }); } catch (err) { error = err.message; }
      renderRegisterDialog(error);
    };
    list.replaceChildren(...regs.map((r, i) => {
      const name = el("input", { value: r.name, placeholder: t(`tab.${r.kind}`), maxlength: "60", "aria-label": t("reg.name") });
      const color = el("select", { "aria-label": t("reg.color") },
        el("option", { value: "" }, t("reg.themeColor")),
        ...["red", "orange", "green", "blue", "purple", "brown"].map((c) => el("option", { value: c }, c)));
      color.value = ["red", "orange", "green", "blue", "purple", "brown"].includes(r.color) ? r.color : "";
      const save = async () => {
        try { await api("PUT", `/api/registers/${r.id}`, { name: name.value, color: color.value, kind: r.kind }); }
        catch (err) { regDialog.querySelector(".dialog-error").textContent = err.message; }
      };
      name.addEventListener("change", save);
      color.addEventListener("change", save);
      const del = el("button", { type: "button", class: "danger" }, t("reg.delete"));
      if (r.default) del.hidden = true;
      del.addEventListener("click", async () => {
        if (del.dataset.armed !== "1") { del.dataset.armed = "1"; del.textContent = t("reg.deleteSure"); return; }
        try { await api("DELETE", `/api/registers/${r.id}`); } catch (err) { error = err.message; }
        renderRegisterDialog(error);
      });
      return el("li", { class: "register-row" },
        el("span", { class: "register-kind" }, t(`kind.${r.kind}`), r.default ? el("small", {}, ` · ${t("reg.default")}`) : ""),
        name, color,
        el("button", { type: "button", title: t("reg.up"), "aria-label": t("reg.up"), onclick: () => move(i, -1) }, "↑"),
        el("button", { type: "button", title: t("reg.down"), "aria-label": t("reg.down"), onclick: () => move(i, 1) }, "↓"),
        del);
    }));
    regDialog.querySelector(".dialog-error").textContent = error || "";
  }

  if (regDialog) {
    const manage = document.getElementById("manage-registers");
    if (manage) manage.addEventListener("click", () => { renderRegisterDialog(); regDialog.showModal(); });
    const kindSel = regDialog.querySelector("select[name=kind]");
    kindSel.replaceChildren(...kindNames.filter((k) => k !== "calendar").map((k) => el("option", { value: k }, t(`kind.${k}`))));
    regDialog.querySelector("[data-action=add]").addEventListener("click", async () => {
      const f = regDialog.querySelector("form").elements;
      try {
        await api("POST", "/api/registers", { kind: f.kind.value, name: f.newName.value, color: f.newColor.value });
        f.newName.value = "";
        renderRegisterDialog();
      } catch (err) {
        regDialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
    // Nach dem Schließen neu laden, damit die Laschen stimmen.
    regDialog.addEventListener("close", () => window.location.reload());
  }

  // ---------- Import aus Lotus Organizer ----------

  const impDialog = document.getElementById("import-dialog");
  if (impDialog) {
    const f = impDialog.querySelector("form");
    const status = impDialog.querySelector(".import-status");
    const table = impDialog.querySelector(".import-areas");
    const keep = impDialog.querySelector(".import-keep");
    const warn = impDialog.querySelector(".import-warn");
    const runBtn = impDialog.querySelector("[data-action=run]");
    const error = impDialog.querySelector(".dialog-error");
    let token = "";
    let imported = false;
    const fmt = new Intl.NumberFormat(binder.dataset.lang);

    const reset = () => {
      token = "";
      table.hidden = keep.hidden = warn.hidden = runBtn.hidden = true;
      status.textContent = error.textContent = "";
      f.elements.file.value = "";
      f.elements.file.disabled = false;
    };

    function renderPreview(pv) {
      const total = pv.areas.reduce((n, a) => n + a.count, 0);
      status.textContent = t("imp.read", { file: pv.file || "", n: fmt.format(total) });
      const rows = pv.areas.map((a) => {
        const sel = el("select", { name: `target-${a.kind}`, "aria-label": `${t("imp.target")}: ${t(`kind.${a.kind}`)}` });
        const newLabel = a.kind === "calendar" ? "imp.toNewCal" : a.newExists ? "imp.toExisting" : "imp.toNew";
        sel.append(
          el("option", { value: "new" }, t(newLabel, { name: pv.names[a.kind] })),
          el("option", { value: "default" }, t(a.synced ? "imp.toDefaultSynced" : "imp.toDefault")),
          el("option", { value: "skip" }, t("imp.skip")));
        const dup = el("td", { class: "num" });
        const update = () => {
          const n = sel.value === "new" ? a.duplicatesNew : sel.value === "default" ? a.duplicatesDefault : 0;
          dup.textContent = n ? fmt.format(n) : "–";
          warn.hidden = !pv.areas.some((x) => x.synced && x.count && f.elements[`target-${x.kind}`]?.value === "default");
        };
        if (!a.count) { sel.value = "skip"; sel.disabled = true; }
        sel.addEventListener("change", update);
        const tr = el("tr", { class: a.count ? "" : "empty" },
          el("th", { scope: "row", title: a.samples.join("\n") }, t(`kind.${a.kind}`)),
          el("td", { class: "num" }, fmt.format(a.count)),
          el("td", {}, sel), dup);
        tr.update = update;
        return tr;
      });
      table.querySelector("tbody").replaceChildren(...rows);
      rows.forEach((r) => r.update());
      table.hidden = keep.hidden = runBtn.hidden = false;
    }

    f.elements.file.addEventListener("change", async () => {
      const file = f.elements.file.files[0];
      if (!file) return;
      error.textContent = "";
      table.hidden = runBtn.hidden = true;
      status.textContent = t("imp.reading");
      try {
        const res = await fetch(`/api/import/or6?name=${encodeURIComponent(file.name)}`, {
          method: "POST",
          headers: { "X-LetsOrganize": "1", "Content-Type": "application/octet-stream" },
          body: file,
        });
        const j = await res.json();
        if (!res.ok) throw new Error(j.message || res.statusText);
        token = j.token;
        renderPreview(j);
      } catch (err) {
        status.textContent = "";
        error.textContent = `${t("event.error")} ${err.message}`;
      }
    });

    runBtn.addEventListener("click", async () => {
      if (!token) return;
      const targets = {};
      table.querySelectorAll("select").forEach((s) => { targets[s.name.replace("target-", "")] = s.value; });
      runBtn.disabled = f.elements.file.disabled = true;
      error.textContent = "";
      status.textContent = t("imp.running");
      try {
        const j = await api("POST", `/api/import/or6/${token}`, { targets, keepDuplicates: f.elements.keepDuplicates.checked });
        imported = true;
        token = "";
        const byKind = Object.fromEntries(j.results.map((r) => [r.kind, r]));
        table.querySelectorAll("tbody tr").forEach((tr) => {
          const kind = tr.querySelector("select").name.replace("target-", "");
          const r = byKind[kind];
          const cell = tr.lastElementChild;
          cell.textContent = r && r.target !== "skip" && (r.created || r.duplicates || r.failed)
            ? t("imp.result", { created: fmt.format(r.created), dups: fmt.format(r.duplicates), failed: fmt.format(r.failed) }) : "–";
          if (r && r.errors) cell.title = r.errors.join("\n");
          tr.querySelector("select").disabled = true;
        });
        table.querySelector("thead th:last-child").textContent = t("imp.resultHead");
        runBtn.hidden = keep.hidden = true;
        status.textContent = t("imp.done");
      } catch (err) {
        status.textContent = "";
        error.textContent = `${t("event.error")} ${err.message}`;
      } finally {
        runBtn.disabled = false;
      }
    });

    const open = document.getElementById("import-button");
    if (open) open.addEventListener("click", () => { reset(); impDialog.showModal(); });
    impDialog.addEventListener("close", () => { if (imported) window.location.reload(); });
  }

  // Gemeinsamer Ablauf für einfache Dialoge: Speichern, Löschen, Fehler zeigen.
  function wireDialog(dlg, form, base, readBody, after) {
    if (!form) return;
    const error = dlg.querySelector(".dialog-error");
    form.addEventListener("submit", async (ev) => {
      if (ev.submitter && ev.submitter.value === "cancel") return;
      ev.preventDefault();
      const id = form.dataset.id;
      try {
        await api(id ? "PUT" : "POST", id ? `${base}/${id}` : base, readBody(form.elements));
        dlg.close();
        after();
      } catch (err) {
        error.textContent = `${t("event.error")} ${err.message}`;
      }
    });
    dlg.querySelector("[data-action=delete]").addEventListener("click", async () => {
      const id = form.dataset.id;
      if (!id) return;
      try {
        await api("DELETE", `${base}/${id}`);
        dlg.close();
        after();
      } catch (err) {
        error.textContent = `${t("event.error")} ${err.message}`;
      }
    });
  }

  wireDialog(plannerDialog, plannerForm, "/api/planner", (f) => ({
    title: f.title.value,
    firstDay: f.firstDay.value,
    lastDay: f.lastDay.value || f.firstDay.value,
    color: (plannerForm.querySelector("input[name=color]:checked") || { value: "blue" }).value,
    ...regBody(),
  }), refreshPlanner);
  if (plannerForm) {
    plannerForm.elements.firstDay.addEventListener("change", () => {
      const f = plannerForm.elements;
      if (!f.lastDay.value || f.lastDay.value < f.firstDay.value) f.lastDay.value = f.firstDay.value;
    });
  }

  wireDialog(annDialog, annForm, "/api/anniversaries", (f) => ({
    title: f.title.value,
    month: Number(f.month.value),
    day: Number(f.day.value),
    year: f.year.value ? Number(f.year.value) : null,
    ...regBody(),
  }), refreshAnniversaries);

  // ---------- Adressen ----------

  const alphabet = Array.from(binder.dataset.alphabet || "ABCDEFGHIJKLMNOPQRSTUVWXYZ");
  let contacts = [];
  let contactsLoaded = false;
  let contactLetter = null;
  let contactSearch = "";
  let contactSelected = null;
  let searchTimer = 0;
  const contactDialog = document.getElementById("contact-dialog");
  const contactForm = contactDialog && contactDialog.querySelector("form");

  // Varianten wie أ, إ, آ stehen im Register unter ا.
  const letterAliases = { "أ": "ا", "إ": "ا", "آ": "ا", "ٱ": "ا", "ة": "ه", "ى": "ي", "ؤ": "و", "ئ": "ي" };
  const registerOf = (c) => {
    const l = letterAliases[c.letter] || c.letter;
    return alphabet.includes(l) ? l : "#";
  };

  async function loadContacts() {
    try {
      const q = contactSearch ? `?q=${encodeURIComponent(contactSearch)}` : "";
      const params = [q.slice(1), regQ("")].filter(Boolean).join("&");
      contacts = await api("GET", `/api/contacts${params ? `?${params}` : ""}`);
      contactsLoaded = true;
    } catch (_) {
      contacts = [];
      contactsLoaded = false;
    }
    if (contactSelected) contactSelected = contacts.find((c) => c.id === contactSelected.id) || null;
  }

  async function refreshContacts(keepFocus) {
    await loadContacts();
    if (section !== "addresses") return;
    render(false);
    if (keepFocus) {
      const box = pageStart.querySelector(".contact-search");
      if (box) { box.focus(); box.setSelectionRange(box.value.length, box.value.length); }
    }
  }

  // Bezeichnungen von Google (work, home, mobile, other) in der Sprache anzeigen.
  const labelText = (label) => {
    const key = `contact.label.${label}`;
    return label && messages[key] ? messages[key] : label;
  };
  const fieldText = (f) => {
    const kind = t(`contact.kind.${f.kind}`);
    return f.label ? `${kind} (${labelText(f.label)})` : kind;
  };

  function fieldValue(f) {
    if (f.kind === "phone") return el("a", { href: `tel:${f.value.replace(/[^+0-9]/g, "")}` }, f.value);
    if (f.kind === "email") return el("a", { href: `mailto:${f.value}` }, f.value);
    if (f.kind === "url" && /^https?:\/\//i.test(f.value)) return el("a", { href: f.value, target: "_blank", rel: "noopener noreferrer" }, f.value);
    return el("span", { class: f.kind === "address" ? "multiline" : "" }, f.value);
  }

  function formatBirthday(b) {
    if (!b) return "";
    if (b.startsWith("--")) {
      const [m, d] = b.slice(2).split("-").map(Number);
      return fmt({ day: "numeric", month: "long" }).format(new Date(2000, m - 1, d));
    }
    const [y, m, d] = b.split("-").map(Number);
    return fmt({ dateStyle: "long" }).format(new Date(y, m - 1, d));
  }

  function contactCard(c) {
    const sub = [c.jobTitle, c.organization].filter(Boolean).join(", ");
    const rows = c.fields.map((f) => el("div", { class: "card-row" }, el("dt", {}, fieldText(f)), el("dd", {}, fieldValue(f))));
    if (c.birthday) rows.push(el("div", { class: "card-row" }, el("dt", {}, t("contact.birthday")), el("dd", {}, formatBirthday(c.birthday))));
    return el(
      "article",
      { class: "contact-card" },
      el("header", { class: "page-head" },
        el("h2", {}, c.displayName),
        el("div", { class: "nav" },
          el("button", { type: "button", onclick: () => openContactDialog(c) }, t("contact.editButton")),
          el("button", { type: "button", onclick: () => openContactDialog(null) }, "+"))),
      sub ? el("p", { class: "card-sub" }, sub) : "",
      el("dl", {}, ...rows),
      c.notes ? el("p", { class: "card-notes multiline" }, c.notes) : ""
    );
  }

  function renderAddresses() {
    const used = new Set(contacts.map(registerOf));
    if (!contactLetter || (!contactSearch && !used.has(contactLetter) && used.size)) {
      contactLetter = alphabet.find((l) => used.has(l)) || (used.has("#") ? "#" : alphabet[0]);
    }
    const letters = [...alphabet, "#"];
    // Buchstaben als Laschen am äußeren Rand der rechten Seite, wie im Original.
    const strip = el("nav", { class: "az-tabs", "aria-label": t("contact.letters") }, ...letters.map((l) =>
      el("button", {
        type: "button",
        class: `${used.has(l) ? "has" : ""}${!contactSearch && l === contactLetter ? " current" : ""}`,
        "aria-pressed": String(!contactSearch && l === contactLetter),
        onclick: () => { contactLetter = l; contactSearch = ""; refreshContacts(false); },
      }, l)));

    const search = el("input", { class: "contact-search", type: "search", maxlength: "200", placeholder: t("contact.search"), "aria-label": t("contact.search") });
    search.value = contactSearch;
    search.addEventListener("input", () => {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(() => { contactSearch = search.value.trim(); refreshContacts(true); }, 250);
    });

    const shown = contactSearch ? contacts : contacts.filter((c) => registerOf(c) === contactLetter);
    const list = shown.length
      ? el("ul", { class: "contacts" }, ...shown.map((c) => {
          const phone = c.fields.find((f) => f.kind === "phone");
          return el("li", {},
            el("button", { type: "button", class: `contact-row${contactSelected && contactSelected.id === c.id ? " selected" : ""}`,
              onclick: () => { contactSelected = c; render(false); } },
              el("span", { class: "contact-name" }, c.displayName),
              el("span", { class: "contact-hint" }, c.organization && c.organization !== c.displayName ? c.organization : phone ? phone.value : "")));
        }))
      : el("p", { class: "soon" }, t(!contactsLoaded ? "section.soon" : contactSearch ? "contact.noResults" : "contact.none"));

    pageStart.replaceChildren(
      el("header", { class: "page-head" }, el("h1", {}, tabTitle()),
        el("span", { class: "meta" }, t("contact.count", { n: fmtNum.format(contacts.length) }))),
      contactsLoaded ? search : "",
      list
    );
    pageEnd.replaceChildren(
      strip,
      contactSelected
        ? contactCard(contactSelected)
        : el("div", { class: "contact-empty" },
            el("p", { class: "soon" }, t("contact.pick")),
            contactsLoaded ? el("div", { class: "nav" }, el("button", { type: "button", onclick: () => openContactDialog(null) }, `+ ${t("contact.new")}`)) : "")
    );
  }

  function fieldRow(f) {
    const kind = el("select", { name: "fieldKind", "aria-label": t("contact.fields") },
      ...["phone", "email", "address", "url"].map((k) => el("option", { value: k }, t(`contact.kind.${k}`))));
    kind.value = f.kind;
    const label = el("input", { name: "fieldLabel", list: "contact-labels", maxlength: "100", placeholder: t("contact.label"), "aria-label": t("contact.label") });
    label.value = labelText(f.label || "");
    const value = el(f.kind === "address" ? "textarea" : "input", { name: "fieldValue", maxlength: "2000", rows: "2", placeholder: t("contact.value"), "aria-label": t("contact.value") });
    value.value = f.value || "";
    const row = el("div", { class: "field-row" }, kind, label, value,
      el("button", { type: "button", class: "remove", "aria-label": t("contact.remove"), title: t("contact.remove"), onclick: () => row.remove() }, "×"));
    kind.addEventListener("change", () => {
      const next = fieldRow({ kind: kind.value, label: label.value, value: row.querySelector("[name=fieldValue]").value });
      row.replaceWith(next);
    });
    return row;
  }

  function openContactDialog(c) {
    if (!contactDialog) return;
    contactForm.reset();
    contactForm.dataset.id = c ? c.id : "";
    contactDialog.querySelector(".dialog-title").textContent = t(c ? "contact.edit" : "contact.new");
    contactDialog.querySelector("[data-action=delete]").hidden = !c;
    contactDialog.querySelector(".dialog-error").textContent = "";
    const f = contactForm.elements;
    f.givenName.value = c ? c.givenName : "";
    f.familyName.value = c ? c.familyName : "";
    f.organization.value = c ? c.organization : "";
    f.jobTitle.value = c ? c.jobTitle : "";
    f.notes.value = c ? c.notes : "";
    const b = c && c.birthday;
    f.noYear.checked = !!(b && b.startsWith("--"));
    f.birthday.value = b ? (b.startsWith("--") ? `2000${b.slice(1)}` : b) : "";
    const box = contactDialog.querySelector(".fields");
    const fields = c && c.fields.length ? c.fields : [{ kind: "phone", label: "" }, { kind: "email", label: "" }];
    box.replaceChildren(...fields.map(fieldRow));
    contactDialog.showModal();
    f.givenName.focus();
  }

  if (contactForm) {
    contactDialog.querySelectorAll("[data-add-field]").forEach((btn) =>
      btn.addEventListener("click", () => {
        const row = fieldRow({ kind: btn.dataset.addField, label: "" });
        contactDialog.querySelector(".fields").append(row);
        row.querySelector("[name=fieldValue]").focus();
      }));
    contactForm.addEventListener("submit", async (ev) => {
      if (ev.submitter && ev.submitter.value === "cancel") return;
      ev.preventDefault();
      const f = contactForm.elements;
      let birthday = f.birthday.value || null;
      if (birthday && f.noYear.checked) birthday = `--${birthday.slice(5)}`;
      const fields = Array.from(contactDialog.querySelectorAll(".field-row")).map((row) => ({
        kind: row.querySelector("[name=fieldKind]").value,
        label: row.querySelector("[name=fieldLabel]").value,
        value: row.querySelector("[name=fieldValue]").value,
      }));
      const body = {
        givenName: f.givenName.value, familyName: f.familyName.value,
        organization: f.organization.value, jobTitle: f.jobTitle.value,
        birthday, notes: f.notes.value, fields,
      };
      const id = contactForm.dataset.id;
      try {
        const saved = await api(id ? "PUT" : "POST", id ? `/api/contacts/${id}` : "/api/contacts", { ...body, ...regBody() });
        contactDialog.close();
        contactSelected = saved;
        contactLetter = registerOf(saved);
        contactSearch = "";
        refreshContacts(false);
        loadAnniversaries();
      } catch (err) {
        contactDialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
    contactDialog.querySelector("[data-action=delete]").addEventListener("click", async () => {
      const id = contactForm.dataset.id;
      if (!id) return;
      try {
        await api("DELETE", `/api/contacts/${id}`);
        contactDialog.close();
        contactSelected = null;
        refreshContacts(false);
      } catch (err) {
        contactDialog.querySelector(".dialog-error").textContent = `${t("event.error")} ${err.message}`;
      }
    });
  }

  // Überschrift: Name des Registers, wie er auf der Lasche steht.
  function tabTitle() {
    const tab = currentTab();
    return tab ? tab.textContent.trim() : t(`tab.${section}`);
  }

  function currentTab() {
    return tabs.find((b) => b.dataset.tab === section && Number(b.dataset.register || 0) === currentReg) || defaultTab(section);
  }

  // Wie im Original: Register bis einschließlich des aufgeschlagenen stehen am
  // linken Rand, die folgenden rechts. Auf schmalen Bildschirmen bleiben alle
  // in einer Reihe.
  const tabsStart = document.getElementById("tabs-start");
  const tabsEnd = document.getElementById("tabs-end");
  const manageTab = document.getElementById("manage-registers");
  const narrow = window.matchMedia("(max-width: 820px)");
  function placeTabs(current) {
    if (!tabsStart || !tabsEnd) return;
    const i = tabs.indexOf(current);
    const focused = document.activeElement;
    tabs.forEach((b, k) => {
      const nav = !narrow.matches && k <= i ? tabsStart : tabsEnd;
      nav.insertBefore(b, nav === tabsEnd ? manageTab : null);
    });
    if (focused && tabs.includes(focused)) focused.focus(); // Umhängen nimmt sonst den Fokus weg
  }
  narrow.addEventListener("change", () => placeTabs(currentTab()));

  function render(animate) {
    binder.dataset.section = section;
    const tab = currentTab();
    tabs.forEach((b) => b.setAttribute("aria-current", String(b === tab)));
    placeTabs(tab);
    setPaper(tab ? tab.dataset.paper : "lined");
    // Eigene Farbe des Registers für Überschriften und Linien der Seite.
    const v = tab ? colorValue(tab.dataset.color) : "";
    if (v) binder.style.setProperty("--section-color", v);
    else binder.style.removeProperty("--section-color");
    ({ calendar: renderCalendar, todo: renderTodo, addresses: renderAddresses, notes: renderNotes, planner: renderPlanner,
       anniversaries: renderAnniversaries, calls: renderCalls }[section] || renderCalendar)();
    renderSidebar();
    if (animate) turn();
  }

  // Daten des Registers laden, das gerade aufgeschlagen ist.
  const loaders = {
    todo: () => loadTasks(), addresses: () => { contactSelected = null; contactLetter = null; contactSearch = ""; return loadContacts(); },
    notes: () => { noteSelected = null; return loadNotes(); }, planner: () => loadPlanner(),
    anniversaries: () => loadAnniversaries(), calls: () => loadCalls(), calendar: () => loadWeek(),
  };

  tabs.forEach((b) =>
    b.addEventListener("click", async () => {
      const reg = Number(b.dataset.register || 0);
      if (section === b.dataset.tab && currentReg === reg) return;
      await noteSaving;
      section = b.dataset.tab;
      currentReg = reg;
      if (loaders[section]) await loaders[section]();
      render(true);
    })
  );

  // ---------- Seitenleiste: Monatskalender und heutiger Tag ----------

  const miniCal = document.getElementById("mini-cal");
  const todayBox = document.getElementById("today-box");
  let miniMonth = new Date(new Date().getFullYear(), new Date().getMonth(), 1);

  // Kalender in der Woche des Tages d aufschlagen.
  async function openDay(d) {
    await noteSaving;
    const tab = defaultTab("calendar");
    section = "calendar";
    currentReg = Number((tab && tab.dataset.register) || 0);
    weekAnchor = startOfWeek(d);
    await loadWeek();
    render(true);
  }

  function renderMiniCal() {
    if (!miniCal) return;
    const y = miniMonth.getFullYear();
    const m = miniMonth.getMonth();
    const today = new Date();
    const shownFrom = section === "calendar" ? weekAnchor : null;
    const shownTo = shownFrom && addDays(shownFrom, 7);
    const step = (n) => { miniMonth = new Date(y, m + n, 1); renderMiniCal(); };
    const head = el("div", { class: "mini-head" },
      el("button", { type: "button", "aria-label": t("calendar.prevMonth"), title: t("calendar.prevMonth"), onclick: () => step(-1) }, rtl ? "›" : "‹"),
      el("button", { type: "button", class: "mini-title", title: t("calendar.today"),
        onclick: () => { miniMonth = new Date(today.getFullYear(), today.getMonth(), 1); renderMiniCal(); } },
        fmt({ month: "long", year: "numeric" }).format(miniMonth)),
      el("button", { type: "button", "aria-label": t("calendar.nextMonth"), title: t("calendar.nextMonth"), onclick: () => step(1) }, rtl ? "‹" : "›"));
    const first = startOfWeek(miniMonth);
    const wd = fmt({ weekday: "narrow" });
    const grid = el("div", { class: "mini-grid", role: "grid" },
      ...Array.from({ length: 7 }, (_, i) => el("span", { class: "mini-wd", "aria-hidden": "true" }, wd.format(addDays(first, i)))));
    const long = fmt({ weekday: "long", day: "numeric", month: "long", year: "numeric" });
    for (let i = 0; i < 42; i++) {
      const d = addDays(first, i);
      if (i >= 35 && d.getMonth() !== m) break;
      const cls = ["mini-day"];
      if (d.getMonth() !== m) cls.push("other");
      if (sameDay(d, today)) cls.push("today");
      if (shownFrom && d >= shownFrom && d < shownTo) cls.push("shown");
      grid.append(el("button", { type: "button", class: cls.join(" "), "aria-label": long.format(d), onclick: () => openDay(d) }, fmtNum.format(d.getDate())));
    }
    miniCal.replaceChildren(head, grid);
  }

  function renderToday() {
    if (!todayBox) return;
    const now = new Date();
    todayBox.replaceChildren(
      el("button", { type: "button", class: "today-day", title: t("calendar.today"), onclick: () => { miniMonth = new Date(now.getFullYear(), now.getMonth(), 1); openDay(now); } },
        fmtNum.format(now.getDate())),
      el("div", { class: "today-text" },
        el("strong", {}, fmt({ weekday: "long" }).format(now)),
        el("span", {}, fmt({ day: "numeric", month: "short", year: "numeric" }).format(now)),
        el("span", { class: "today-time" }, fmt({ hour: "2-digit", minute: "2-digit" }).format(now))));
  }

  let miniAnchor = null;
  function renderSidebar() {
    // Blättert der Kalender in einen anderen Monat, folgt die Monatsübersicht.
    if (section === "calendar" && +weekAnchor !== +miniAnchor) {
      miniAnchor = weekAnchor;
      const mid = addDays(weekAnchor, 3);
      miniMonth = new Date(mid.getFullYear(), mid.getMonth(), 1);
    }
    renderMiniCal();
    renderToday();
  }
  setInterval(() => {
    const before = todayBox && todayBox.querySelector(".today-day")?.textContent;
    renderToday();
    if (before !== fmtNum.format(new Date().getDate())) renderMiniCal(); // Tageswechsel
  }, 30_000);

  // ---------- Papierkorb ----------

  const trashDialog = document.getElementById("trash-dialog");
  if (trashDialog) {
    const list = trashDialog.querySelector(".trash-list");
    const error = trashDialog.querySelector(".dialog-error");
    const emptyBtn = trashDialog.querySelector("[data-action=empty]");
    let changed = false;
    let reloadPage = false;

    const dateOnly = fmt({ day: "numeric", month: "short", year: "numeric" });
    const dateTime = fmt({ day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });
    const monthDay = fmt({ day: "numeric", month: "long" });
    function detail(it) {
      if (!it.detail) return "";
      switch (it.kind) {
        case "calendar": case "calls": return dateTime.format(new Date(it.detail));
        case "todo": case "planner": return dateOnly.format(new Date(`${it.detail}T12:00:00`));
        case "anniversaries": { const [m, d] = it.detail.split("-").map(Number); return monthDay.format(new Date(2000, m - 1, d)); }
        case "register": return t("trash.items", { n: fmtNum.format(Number(it.detail)) });
        default: return it.detail;
      }
    }

    // Löschen und Leeren brauchen einen zweiten Klick.
    function armed(btn, sureText, action) {
      btn.addEventListener("click", async () => {
        if (btn.dataset.armed !== "1") { btn.dataset.armed = "1"; btn.dataset.text = btn.textContent; btn.textContent = sureText; return; }
        await action();
      });
    }

    async function loadTrash() {
      error.textContent = "";
      let items = [];
      try { items = await api("GET", "/api/trash"); } catch (err) { error.textContent = `${t("event.error")} ${err.message}`; }
      emptyBtn.hidden = items.length === 0;
      delete emptyBtn.dataset.armed;
      emptyBtn.textContent = t("trash.emptyAll");
      if (!items.length) { list.replaceChildren(el("li", { class: "soon" }, t("trash.none"))); return; }
      list.replaceChildren(...items.map((it) => {
        const run = async (fn) => {
          try {
            await fn();
            changed = true;
            if (it.kind === "register") reloadPage = true;
          } catch (err) { error.textContent = `${t("event.error")} ${err.message}`; }
          loadTrash();
        };
        const restore = el("button", { type: "button", title: it.synced ? t("trash.synced") : "",
          onclick: () => run(() => api("POST", `/api/trash/${it.kind}/${it.id}/restore`, {})) }, t("trash.restore"));
        const del = el("button", { type: "button", class: "danger" }, t("trash.delete"));
        armed(del, t("trash.sure"), () => run(() => api("DELETE", `/api/trash/${it.kind}/${it.id}`)));
        const where = it.registerName ? t("trash.inRegister", { name: it.registerName }) : "";
        const meta = [detail(it), where, t("trash.deleted", { when: dateTime.format(new Date(it.deletedAt)) })].filter(Boolean).join(" · ");
        return el("li", { class: "trash-row" },
          el("span", { class: "trash-kind" }, it.kind === "register" ? t("trash.register") : t(`kind.${it.kind}`)),
          el("span", { class: "trash-title" }, el("strong", {}, it.title || "–"), el("small", {}, meta)),
          restore, del);
      }));
    }

    armed(emptyBtn, t("trash.emptySure"), async () => {
      try {
        await api("DELETE", "/api/trash");
        changed = true;
        reloadPage = true; // gelöschte Register sind jetzt fort
      } catch (err) { error.textContent = `${t("event.error")} ${err.message}`; }
      loadTrash();
    });

    const openBtn = document.getElementById("trash-button");
    if (openBtn) openBtn.addEventListener("click", async () => {
      changed = reloadPage = false;
      list.replaceChildren();
      trashDialog.showModal();
      await loadTrash();
    });
    trashDialog.addEventListener("close", async () => {
      if (reloadPage) { window.location.reload(); return; }
      if (!changed) return;
      if (loaders[section]) await loaders[section]();
      render(false);
    });
  }

  // Bild-auf/-ab blättert in der Kalenderwoche.
  document.addEventListener("keydown", (e) => {
    if (section !== "calendar" || e.target.closest("input, textarea, select")) return;
    if (document.querySelector("dialog[open]")) return;
    if (e.key === "PageDown") goWeek(7);
    if (e.key === "PageUp") goWeek(-7);
  });

  fetch(`/api/messages/${encodeURIComponent(lang)}`)
    .then((r) => r.json())
    .then((data) => { messages = data.messages || {}; })
    .catch(() => {})
    .then(() => {
      currentReg = Number((defaultTab("calendar") || {}).dataset?.register || 0);
      return Promise.all([loadCalendars(), loadWeek(), loadGoogle()]);
    })
    .finally(() => { render(false); handleGoogleReturn(); });
})();
