"use strict";

const form = document.querySelector("#engagement-form");
const submitButton = document.querySelector("#submit-button");
const message = document.querySelector("#form-message");
const refreshButton = document.querySelector("#refresh-button");
const publisherInput = document.querySelector("#publisher-id");
const tokenInput = document.querySelector("#publisher-token");
const rewardsBody = document.querySelector("#rewards-body");
const deliveriesBody = document.querySelector("#deliveries-body");
let refreshInProgress = false;

function setMessage(text, isError = false) {
  message.textContent = text;
  message.classList.toggle("error", isError);
}

async function requestJSON(path, options = {}) {
  const response = await fetch(path, {
    ...options,
    headers: {
      ...(options.headers || {}),
      Authorization: `Bearer ${tokenInput.value.trim()}`,
      Accept: "application/json"
    }
  });
  const body = await response.json().catch(() => ({}));
  if (!response.ok) {
    throw new Error(body.message || `Request failed with HTTP ${response.status}`);
  }
  return body;
}

function reportPath(kind, limit = 10) {
  const publisher = encodeURIComponent(publisherInput.value.trim());
  const pagination = kind === "statistics" ? "" : `?limit=${limit}&offset=0`;
  return `/api/v1/publishers/${publisher}/${kind}${pagination}`;
}

function replaceRows(target, rows, columns, emptyMessage) {
  target.replaceChildren();
  if (rows.length === 0) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.className = "empty-state";
    cell.colSpan = columns;
    cell.textContent = emptyMessage;
    row.append(cell);
    target.append(row);
    return;
  }
  for (const values of rows) {
    const row = document.createElement("tr");
    for (const value of values) {
      const cell = document.createElement("td");
      if (value && typeof value === "object" && value.statusPill) {
        const pill = document.createElement("span");
        pill.className = `status-pill ${value.statusPill}`;
        pill.textContent = value.text;
        cell.append(pill);
      } else {
        cell.textContent = value == null ? "—" : String(value);
      }
      row.append(cell);
    }
    target.append(row);
  }
}

function formatTime(value) {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString();
}

async function refreshReports() {
  if (refreshInProgress || !tokenInput.value.trim() || !publisherInput.value.trim()) return;
  refreshInProgress = true;
  refreshButton.disabled = true;
  try {
    const [statistics, rewards, deliveries] = await Promise.all([
      requestJSON(reportPath("statistics")),
      requestJSON(reportPath("rewards")),
      requestJSON(reportPath("deliveries"))
    ]);
    document.querySelector("#stat-engagements").textContent = statistics.engagement_count;
    document.querySelector("#stat-rewards").textContent = statistics.reward_count;
    const amountSummary = (statistics.reward_amounts || [])
      .map((amount) => `${amount.amount} ${amount.unit}`)
      .join(" · ");
    document.querySelector("#stat-reward-amount").textContent = amountSummary || "no rewards yet";
    const deliveryCounts = statistics.callback_deliveries || {};
    document.querySelector("#stat-callbacks").textContent =
      `${deliveryCounts.succeeded || 0} / ${statistics.callback_delivery_count}`;
    document.querySelector("#stat-callback-foot").textContent =
      `${deliveryCounts.dead || 0} dead-lettered · ${statistics.callback_retry_count} retries`;

    replaceRows(
      rewardsBody,
      (rewards.items || []).map((reward) => [
        reward.reward_id,
        reward.user_id,
        `${reward.amount} ${reward.unit}`,
        formatTime(reward.created_at)
      ]),
      4,
      "No rewards yet. Submit an eligible engagement."
    );
    replaceRows(
      deliveriesBody,
      (deliveries.items || []).map((delivery) => [
        delivery.reward_id,
        { text: delivery.status, statusPill: delivery.status },
        delivery.attempt_count,
        delivery.last_status_code || "—"
      ]),
      4,
      "No callback deliveries yet."
    );
    return { statistics, rewards: rewards.items || [], deliveries: deliveries.items || [] };
  } finally {
    refreshInProgress = false;
    refreshButton.disabled = false;
  }
}

function updateJourney(step, state, statusText) {
  const element = document.querySelector(`[data-step="${step}"]`);
  if (!element) return;
  element.classList.remove("complete", "active", "failed");
  element.classList.add(state);
  element.querySelector(".step-status").textContent = statusText;
}

function resetJourney() {
  for (const step of document.querySelectorAll(".journey-step")) {
    step.classList.remove("complete", "active", "failed");
    step.querySelector(".step-status").textContent = "WAITING";
  }
  document.querySelector("#correlation-id").textContent = "Waiting for event";
}

function sleep(milliseconds) {
  return new Promise((resolve) => window.setTimeout(resolve, milliseconds));
}

async function waitForRewardFlow(eventId, partnerName) {
  const rewardEndpoint = reportPath("rewards", 100);
  const deliveryEndpoint = reportPath("deliveries", 100);
  const deadline = Date.now() + 10000;
  let acceptedOnly = 0;
  while (Date.now() < deadline) {
    await sleep(350);
    const [rewardPage, deliveryPage] = await Promise.all([
      requestJSON(rewardEndpoint),
      requestJSON(deliveryEndpoint)
    ]);
    const reward = (rewardPage.items || []).find((item) => item.event_id === eventId);
    if (!reward) {
      acceptedOnly++;
      if (acceptedOnly === 1) updateJourney("accepted", "complete", "ACCEPTED");
      updateJourney("reward", "active", "PROCESSING");
      continue;
    }
    updateJourney("accepted", "complete", "ACCEPTED");
    updateJourney("reward", "complete", `${reward.amount} ${reward.unit}`);
    const delivery = (deliveryPage.items || []).find((item) => item.reward_id === reward.reward_id);
    if (!delivery) {
      updateJourney("payout", "active", "PROCESSING");
      continue;
    }
    updateJourney("payout", "complete", partnerName.toUpperCase());
    if (delivery.status === "succeeded") {
      updateJourney("callback", "complete", "DELIVERED");
      return "Reward, partner payout, and signed callback completed.";
    }
    if (delivery.status === "dead") {
      updateJourney("callback", "failed", "DEAD-LETTERED");
      return "Reward paid, but callback delivery reached the dead-letter queue.";
    }
    updateJourney("callback", "active", "RETRYING");
  }
  return "Still processing. The dashboard will update when you refresh.";
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  submitButton.disabled = true;
  resetJourney();
  setMessage("Submitting authenticated engagement…");
  const campaignId = document.querySelector("#campaign-id").value;
  const partnerName = campaignId === "CAM-DEMO-MTLS-001" ? "mTLS" : "OAuth2";
  const eventId = `UI-${Date.now()}-${Math.random().toString(16).slice(2, 8)}`;
  const correlationId = `ui-${Date.now()}`;
  document.querySelector("#correlation-id").textContent = correlationId;
  updateJourney("accepted", "active", "SENDING");
  try {
    const result = await requestJSON("/api/v1/engagements", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Correlation-ID": correlationId
      },
      body: JSON.stringify({
        publisher_id: publisherInput.value.trim(),
        user_id: document.querySelector("#user-id").value.trim(),
        campaign_id: campaignId,
        event_type: "GAME_SESSION_COMPLETED",
        duration_seconds: Number(document.querySelector("#duration").value),
        event_id: eventId,
        occurred_at: new Date().toISOString()
      })
    });
    const actualCorrelationId = result.correlation_id || correlationId;
    document.querySelector("#correlation-id").textContent = actualCorrelationId;
    const duration = Number(document.querySelector("#duration").value);
    let summary;
    if (duration < 300) {
      updateJourney("accepted", "complete", "ACCEPTED");
      updateJourney("reward", "complete", "NOT ELIGIBLE");
      updateJourney("payout", "complete", "SKIPPED");
      updateJourney("callback", "complete", "SKIPPED");
      summary = "Accepted, but this activity is below the 300-second minimum reward tier.";
    } else {
      summary = await waitForRewardFlow(eventId, partnerName);
    }
    setMessage(summary);
    try {
      await refreshReports();
    } catch (error) {
      setMessage(`${summary} Reports could not be refreshed: ${error.message}`, true);
    }
  } catch (error) {
    updateJourney("accepted", "failed", "FAILED");
    setMessage(error.message, true);
  } finally {
    submitButton.disabled = false;
  }
});

refreshButton.addEventListener("click", async () => {
  try {
    await refreshReports();
    setMessage("Publisher reports refreshed.");
  } catch (error) {
    setMessage(error.message, true);
  }
});

async function checkService() {
  const state = document.querySelector("#service-state");
  const text = document.querySelector("#service-state-text");
  try {
    const [ready, version] = await Promise.all([
      fetch("/readyz").then((response) => {
        if (!response.ok) throw new Error("Service not ready");
        return response.text();
      }),
      fetch("/version").then((response) => response.json())
    ]);
    if (ready.trim() !== "ready") throw new Error("Service not ready");
    state.classList.add("ready");
    text.textContent = "Service ready";
    document.querySelector("#version-label").textContent = `v${version.version} · ${version.go_version}`;
  } catch {
    state.classList.add("error");
    text.textContent = "Service unavailable";
  }
}

checkService();
