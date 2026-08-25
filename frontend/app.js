"use strict";

const state = {
  devices: [],
  configurations: [],
  rollouts: [],
  drift: [],
  audit: [],
  activeView: "overview",
};

async function api(path, options = {}) {
  const headers = new Headers(options.headers || {});
  headers.set("Accept", "application/json");
  headers.set("X-Actor", "web-operator");
  if (options.body) headers.set("Content-Type", "application/json");
  if (options.method && options.method !== "GET") {
    headers.set("Idempotency-Key", makeKey());
  }
  const response = await fetch(path, { ...options, headers });
  let payload;
  try {
    payload = await response.json();
  } catch {
    throw new Error(`Server returned ${response.status} without JSON`);
  }
  if (!response.ok) {
    const error = new Error(payload.error?.message || `Request failed (${response.status})`);
    error.code = payload.error?.code || "request_failed";
    error.fields = payload.error?.fields || {};
    throw error;
  }
  return payload.data;
}

function makeKey() {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID();
  return `web-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

async function loadAll({ quiet = false } = {}) {
  setConnection("pending", "Refreshing");
  try {
    const includeGrace = document.querySelector("#include-grace")?.checked ? "true" : "false";
    const category = document.querySelector("#audit-category")?.value || "";
    const [devices, configurations, rollouts, drift, audit] = await Promise.all([
      api("/api/devices?limit=500"),
      api("/api/configs?limit=200"),
      api("/api/rollouts?limit=200"),
      api(`/api/drift?include_grace=${includeGrace}`),
      api(`/api/audit?limit=100&category=${encodeURIComponent(category)}`),
    ]);
    Object.assign(state, { devices, configurations, rollouts, drift, audit });
    renderAll();
    setConnection("ok", "Control plane ready");
    if (!quiet) toast("Fleet data refreshed");
  } catch (error) {
    setConnection("error", "Connection failed");
    toast(error.message, true);
  }
}

function renderAll() {
  renderMetrics();
  renderDevices();
  renderConfigurations();
  renderRollouts();
  renderDrift();
  renderAudit();
  fillConfigurationSelect();
}

function renderMetrics() {
  const activeDevices = state.devices.filter((item) => item.status === "active");
  const reporting = activeDevices.filter((item) => item.last_seen_at);
  const running = state.rollouts.filter((item) => item.state === "running");
  const paused = state.rollouts.filter((item) => item.state === "paused");
  const published = state.configurations.filter((item) => item.state === "published");
  const drafts = state.configurations.filter((item) => item.state === "draft");
  setText("metric-devices", activeDevices.length);
  setText("metric-online", `${reporting.length} reporting`);
  setText("metric-rollouts", running.length);
  setText("metric-paused", `${paused.length} paused`);
  setText("metric-drift", state.drift.filter((item) => !item.within_grace).length);
  setText("metric-configs", published.length);
  setText("metric-drafts", `${drafts.length} drafts`);

  const active = state.rollouts.filter((item) => ["running", "paused", "rolling_back"].includes(item.state)).slice(0, 6);
  document.querySelector("#overview-rollouts").innerHTML = active.length
    ? active.map((item) => `<tr><td class="primary-cell">${escapeHTML(item.name)}<small>${escapeHTML(item.id)}</small></td><td>${badge(item.state)}</td><td>${item.current_wave >= 0 ? item.current_wave + 1 : "-"} / ${item.wave_percentages.length}</td><td>${formatTime(item.updated_at)}</td></tr>`).join("")
    : emptyRow(4, "No active rollouts");

  const overviewAudit = document.querySelector("#overview-audit");
  overviewAudit.innerHTML = state.audit.length
    ? state.audit.slice(0, 7).map(activityItem).join("")
    : '<li class="empty-activity">No activity recorded</li>';
}

function renderDevices() {
  const filter = document.querySelector("#device-status-filter")?.value || "";
  const items = state.devices.filter((item) => !filter || item.status === filter);
  setText("device-count", `${items.length} device${items.length === 1 ? "" : "s"}`);
  document.querySelector("#devices-table").innerHTML = items.length
    ? items.map((item) => {
        const labels = Object.entries(item.labels || {}).map(([key, value]) => `${escapeHTML(key)}=${escapeHTML(value)}`).join(", ");
        return `<tr>
          <td class="primary-cell">${escapeHTML(item.name)}<small>${escapeHTML(item.id)}</small></td>
          <td><span class="mono truncate" title="${labels}">${labels || "-"}</span></td>
          <td class="mono">${escapeHTML(item.reported_revision || "Not reported")}</td>
          <td>${badge(item.health)}</td>
          <td>${formatTime(item.last_seen_at)}</td>
          <td class="actions"><button class="small-button" type="button" data-report-device="${escapeHTML(item.id)}">Report</button></td>
        </tr>`;
      }).join("")
    : emptyRow(6, "No devices match this view");
}

function renderConfigurations() {
  const filter = document.querySelector("#config-state-filter")?.value || "";
  const items = state.configurations.filter((item) => !filter || item.state === filter);
  setText("config-count", `${items.length} revision${items.length === 1 ? "" : "s"}`);
  document.querySelector("#configs-table").innerHTML = items.length
    ? items.map((item) => `<tr>
        <td class="primary-cell">${escapeHTML(item.channel)} @ ${item.revision}<small>${escapeHTML(item.id)}</small></td>
        <td><span class="truncate" title="${escapeHTML(item.description)}">${escapeHTML(item.description || "No description")}</span></td>
        <td><span class="mono truncate" title="${escapeHTML(item.digest)}">${escapeHTML(item.digest)}</span></td>
        <td>${badge(item.state)}</td>
        <td>${formatTime(item.created_at)}</td>
        <td class="actions">${item.state === "draft" ? `<button class="small-button" type="button" data-publish-config="${escapeHTML(item.id)}">Publish</button>` : ""}</td>
      </tr>`).join("")
    : emptyRow(6, "No configuration revisions match this view");
}

function renderRollouts() {
  const filter = document.querySelector("#rollout-state-filter")?.value || "";
  const items = state.rollouts.filter((item) => !filter || item.state === filter);
  setText("rollout-count", `${items.length} rollout${items.length === 1 ? "" : "s"}`);
  document.querySelector("#rollouts-table").innerHTML = items.length
    ? items.map((item) => `<tr>
        <td class="primary-cell">${escapeHTML(item.name)}<small>${escapeHTML(item.id)}</small></td>
        <td><span class="mono truncate">${escapeHTML(selectorText(item.selector))}</span></td>
        <td>${escapeHTML(item.wave_percentages.join(" / "))}${item.current_wave >= 0 ? `<small class="block">Active ${item.current_wave + 1}</small>` : ""}</td>
        <td>${badge(item.state)}${item.pause_reason ? `<small class="block warning-text">${escapeHTML(item.pause_reason)}</small>` : ""}</td>
        <td>${formatTime(item.updated_at)}</td>
        <td class="actions">${rolloutActions(item)}</td>
      </tr>`).join("")
    : emptyRow(6, "No rollouts match this view");
}

function rolloutActions(item) {
  if (item.state === "draft" || item.state === "scheduled") {
    return `<button class="small-button" type="button" data-rollout-action="start" data-rollout-id="${escapeHTML(item.id)}">Start</button><button class="small-button" type="button" data-rollout-action="cancel" data-rollout-id="${escapeHTML(item.id)}">Cancel</button>`;
  }
  if (item.state === "running") {
    return `<button class="small-button" type="button" data-rollout-action="pause" data-rollout-id="${escapeHTML(item.id)}">Pause</button><button class="small-button" type="button" data-rollout-action="rollback" data-rollout-id="${escapeHTML(item.id)}">Rollback</button>`;
  }
  if (item.state === "paused") {
    return `<button class="small-button" type="button" data-rollout-action="resume" data-rollout-id="${escapeHTML(item.id)}">Resume</button><button class="small-button" type="button" data-rollout-action="rollback" data-rollout-id="${escapeHTML(item.id)}">Rollback</button>`;
  }
  if (item.state === "completed" || item.state === "failed") {
    return `<button class="small-button" type="button" data-rollout-action="rollback" data-rollout-id="${escapeHTML(item.id)}">Rollback</button>`;
  }
  return "";
}

function renderDrift() {
  document.querySelector("#drift-table").innerHTML = state.drift.length
    ? state.drift.map((item) => `<tr>
        <td class="primary-cell">${escapeHTML(item.device_name)}<small>${escapeHTML(item.device_id)}</small></td>
        <td class="mono">${escapeHTML(item.desired_revision)}</td>
        <td class="mono">${escapeHTML(item.reported_revision || "None")}</td>
        <td>${formatDuration(item.drift_age)}</td>
        <td>${item.within_grace ? badge("grace") : item.offline ? badge("offline") : badge(item.health)}</td>
      </tr>`).join("")
    : emptyRow(5, "No configuration drift detected");
}

function renderAudit() {
  document.querySelector("#audit-list").innerHTML = state.audit.length
    ? state.audit.map(activityItem).join("")
    : '<li class="empty-activity">No audit events match this view</li>';
}

function activityItem(item) {
  const label = `${humanize(item.category)} ${humanize(item.action)}`;
  return `<li class="activity-item"><strong>${escapeHTML(label)}</strong><span>${escapeHTML(item.actor)} · ${formatTime(item.created_at)}</span><span class="mono">${escapeHTML(item.subject_id)}</span></li>`;
}

function fillConfigurationSelect() {
  const select = document.querySelector("#rollout-config-select");
  const current = select.value;
  const published = state.configurations.filter((item) => item.state === "published");
  select.innerHTML = published.length
    ? published.map((item) => `<option value="${escapeHTML(item.id)}">${escapeHTML(item.channel)} @ ${item.revision} — ${escapeHTML(item.description || "Published revision")}</option>`).join("")
    : '<option value="">No published configurations</option>';
  if (published.some((item) => item.id === current)) select.value = current;
}

function switchView(name) {
  state.activeView = name;
  document.querySelectorAll(".tab").forEach((button) => button.classList.toggle("active", button.dataset.view === name));
  document.querySelectorAll(".view").forEach((view) => view.classList.toggle("active", view.id === `view-${name}`));
  window.scrollTo({ top: 0, behavior: "smooth" });
}

function bindNavigation() {
  document.querySelectorAll(".tab").forEach((button) => button.addEventListener("click", () => switchView(button.dataset.view)));
  document.querySelectorAll("[data-show-view]").forEach((button) => button.addEventListener("click", () => switchView(button.dataset.showView)));
  document.querySelectorAll("[data-open-dialog]").forEach((button) => button.addEventListener("click", () => openDialog(button.dataset.openDialog)));
  document.querySelectorAll("[data-close-dialog]").forEach((button) => button.addEventListener("click", () => button.closest("dialog").close()));
  document.querySelectorAll("dialog").forEach((dialog) => dialog.addEventListener("click", (event) => {
    if (event.target === dialog) dialog.close();
  }));
}

function bindFilters() {
  document.querySelector("#device-status-filter").addEventListener("change", renderDevices);
  document.querySelector("#config-state-filter").addEventListener("change", renderConfigurations);
  document.querySelector("#rollout-state-filter").addEventListener("change", renderRollouts);
  document.querySelector("#include-grace").addEventListener("change", () => loadAll({ quiet: true }));
  document.querySelector("#audit-category").addEventListener("change", () => loadAll({ quiet: true }));
  document.querySelector("#refresh-button").addEventListener("click", () => loadAll());
}

function bindForms() {
  document.querySelector("#device-form").addEventListener("submit", submitDevice);
  document.querySelector("#report-form").addEventListener("submit", submitReport);
  document.querySelector("#config-form").addEventListener("submit", submitConfiguration);
  document.querySelector("#rollout-form").addEventListener("submit", submitRollout);
  document.body.addEventListener("click", handleTableAction);
}

async function submitDevice(event) {
  event.preventDefault();
  const form = event.currentTarget;
  await submitForm(form, async (values) => {
    await api("/api/devices", {
      method: "POST",
      body: JSON.stringify({ id: values.id, name: values.name, labels: { [values.label_key]: values.label_value } }),
    });
    form.reset();
    form.elements.label_key.value = "site";
    toast("Device registered");
  });
}

async function submitReport(event) {
  event.preventDefault();
  const form = event.currentTarget;
  await submitForm(form, async (values) => {
    await api(`/api/devices/${encodeURIComponent(values.device_id)}/reports`, {
      method: "POST",
      body: JSON.stringify({
        sequence: Number(values.sequence),
        reported_revision: values.reported_revision,
        health: values.health,
        message: values.message,
      }),
    });
    toast("Device report accepted");
  });
}

async function submitConfiguration(event) {
  event.preventDefault();
  const form = event.currentTarget;
  await submitForm(form, async (values) => {
    let document;
    try {
      document = JSON.parse(values.document);
    } catch (error) {
      throw new Error(`Document JSON is invalid: ${error.message}`);
    }
    await api("/api/configs", {
      method: "POST",
      body: JSON.stringify({ channel: values.channel, description: values.description, document }),
    });
    toast("Configuration draft created");
  });
}

async function submitRollout(event) {
  event.preventDefault();
  const form = event.currentTarget;
  await submitForm(form, async (values) => {
    const waves = values.waves.split(",").map((value) => Number(value.trim()));
    if (waves.some((value) => !Number.isInteger(value))) throw new Error("Wave percentages must be whole numbers");
    await api("/api/rollouts", {
      method: "POST",
      body: JSON.stringify({
        name: values.name,
        configuration_id: values.configuration_id,
        selector: { [values.selector_key]: values.selector_value },
        wave_percentages: waves,
        policy: {
          minimum_healthy_percent: Number(values.healthy_percent),
          minimum_report_percent: Number(values.report_percent),
          observation_window: values.observation,
          wave_timeout: values.timeout,
          drift_grace_period: values.grace,
        },
      }),
    });
    toast("Rollout draft created");
  });
}

async function submitForm(form, operation) {
  const errorElement = form.querySelector("[data-form-error]");
  const submit = form.querySelector('[type="submit"]');
  errorElement.textContent = "";
  submit.disabled = true;
  const values = Object.fromEntries(new FormData(form));
  try {
    await operation(values);
    form.closest("dialog").close();
    await loadAll({ quiet: true });
  } catch (error) {
    errorElement.textContent = error.message;
  } finally {
    submit.disabled = false;
  }
}

async function handleTableAction(event) {
  const reportButton = event.target.closest("[data-report-device]");
  if (reportButton) {
    const device = state.devices.find((item) => item.id === reportButton.dataset.reportDevice);
    const form = document.querySelector("#report-form");
    form.elements.device_id.value = device.id;
    form.elements.sequence.value = device.last_sequence + 1;
    form.elements.reported_revision.value = device.reported_revision || "";
    openDialog("report-dialog");
    return;
  }
  const publishButton = event.target.closest("[data-publish-config]");
  if (publishButton) {
    await runAction(publishButton, `/api/configs/${encodeURIComponent(publishButton.dataset.publishConfig)}/publish`, {}, "Configuration published");
    return;
  }
  const rolloutButton = event.target.closest("[data-rollout-action]");
  if (rolloutButton) {
    const action = rolloutButton.dataset.rolloutAction;
    const body = action === "pause" ? { reason: "Paused by web operator" } : {};
    await runAction(rolloutButton, `/api/rollouts/${encodeURIComponent(rolloutButton.dataset.rolloutId)}/${action}`, body, `Rollout ${humanize(action)}`);
  }
}

async function runAction(button, path, body, message) {
  button.disabled = true;
  try {
    await api(path, { method: "POST", body: JSON.stringify(body) });
    toast(message);
    await loadAll({ quiet: true });
  } catch (error) {
    toast(error.message, true);
  } finally {
    button.disabled = false;
  }
}

function openDialog(id) {
  const dialog = document.getElementById(id);
  const error = dialog.querySelector("[data-form-error]");
  if (error) error.textContent = "";
  dialog.showModal();
}

function selectorText(selector) {
  return Object.entries(selector?.match || {}).map(([key, value]) => `${key}=${value}`).join(", ");
}

function badge(value) {
  const normalized = String(value || "unknown").replaceAll("_", " ");
  return `<span class="badge ${escapeHTML(String(value || "unknown"))}">${escapeHTML(normalized)}</span>`;
}

function emptyRow(columns, message) {
  return `<tr class="empty-row"><td colspan="${columns}">${escapeHTML(message)}</td></tr>`;
}

function formatTime(value) {
  if (!value) return "Never";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "Unknown";
  return new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" }).format(date);
}

function formatDuration(nanoseconds) {
  const seconds = Math.max(0, Number(nanoseconds || 0) / 1e9);
  if (seconds < 60) return `${Math.round(seconds)}s`;
  if (seconds < 3600) return `${Math.round(seconds / 60)}m`;
  if (seconds < 86400) return `${Math.round(seconds / 3600)}h`;
  return `${Math.round(seconds / 86400)}d`;
}

function humanize(value) {
  const text = String(value || "").replaceAll("_", " ");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

function escapeHTML(value) {
  return String(value ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#039;");
}

function setText(id, value) {
  document.getElementById(id).textContent = String(value);
}

function setConnection(status, label) {
  const dot = document.querySelector("#connection-dot");
  dot.className = `status-dot ${status === "ok" ? "" : status}`;
  setText("connection-label", label);
}

function toast(message, error = false) {
  const element = document.createElement("div");
  element.className = `toast${error ? " error" : ""}`;
  element.textContent = message;
  document.querySelector("#toast-region").append(element);
  window.setTimeout(() => element.remove(), 4200);
}

async function initialize() {
  bindNavigation();
  bindFilters();
  bindForms();
  await loadAll({ quiet: true });
  window.setInterval(() => loadAll({ quiet: true }), 30000);
}

if (typeof document !== "undefined") {
  document.addEventListener("DOMContentLoaded", initialize);
}

