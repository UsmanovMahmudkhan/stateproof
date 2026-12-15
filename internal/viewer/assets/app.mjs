import { formatValue, maxReportBytes, parseReport } from "/report.mjs";

const get = id => document.getElementById(id);
const pageSize = 50;
const previewLimit = 80000;

const outcomeDetails = {
  equivalent: ["Equivalent", "The compared HTTP responses and PostgreSQL rows matched."],
  regression: ["Regression", "The candidate differs from the baseline in the evidence below."],
  incomplete: ["Incomplete", "This run ended before a complete comparison was available."],
};

const groups = {
  http: { field: "httpDifferences", heading: "Changed steps", empty: "No HTTP differences were reported." },
  database: { field: "databaseDifferences", heading: "Changed rows", empty: "No PostgreSQL differences were reported." },
  ids: { field: "idEvidence", heading: "ID evidence", empty: "No generated ID matches or reference mismatches were reported." },
};

const metadata = [
  ["snapshotSha256", "Snapshot SHA-256"],
  ["baselineImageId", "Baseline image ID"],
  ["candidateImageId", "Candidate image ID"],
];

let report = null;
let group = "database";
let page = 0;
let selected = 0;
let loadID = 0;

function element(tag, content, className) {
  const node = document.createElement(tag);
  if (content !== undefined) node.textContent = content;
  if (className) node.className = className;
  return node;
}

function compactLabel(value) {
  return value.length > 240 ? value.slice(0, 239) + "…" : value;
}

function put(id, value) {
  get(id).textContent = value;
}

function count(amount) {
  return amount.toLocaleString("en-US");
}

function clearError() {
  put("report-error", "");
  get("report-error").hidden = true;
}

async function load(source, read, focus) {
  const id = ++loadID;
  clearError();
  put("load-status", "Opening report");
  try {
    const next = parseReport(await read());
    if (id !== loadID) return;
    report = next;
    if (report.idEvidence[0]?.mismatch) group = "ids";
    else if (report.databaseDifferences.length) group = "database";
    else if (report.httpDifferences.length || !report.idEvidence.length) group = "http";
    else group = "ids";
    page = selected = 0;
    renderReport(source);
    put("load-status", "Opened " + source);
    if (focus) get("report-outcome").focus();
  } catch (error) {
    if (id !== loadID) return;
    put("load-status", "");
    put("report-error", error.message);
    get("report-error").hidden = false;
  }
}

function loadExample(focus) {
  return load("Synthetic refund example", async () => {
    try {
      const result = await fetch("/example.json", { credentials: "omit" });
      if (!result.ok) throw new Error();
      return await result.text();
    } catch {
      throw new Error("The example could not be loaded. Open a report file or try again.");
    }
  }, focus);
}

function renderReport(source) {
  const [label, summary] = outcomeDetails[report.outcome];
  get("empty").hidden = true;
  get("report").hidden = false;
  get("outcome-badge").dataset.outcome = report.outcome;
  put("report-outcome", label);
  put("outcome-summary", summary);
  put("report-failure", report.failure ?? "");
  get("report-failure").hidden = !report.failure;
  put("report-source", source);
  get("report-source").title = source;
  put("step-count", count(report.comparedSteps));
  put("http-count", count(report.httpDifferences.length));
  put("row-count", count(report.databaseDifferences.length));
  put("http-tab-count", count(report.httpDifferences.length));
  put("db-tab-count", count(report.databaseDifferences.length));
  put("id-tab-count", count(report.idEvidence.length));
  get("show-ids").hidden = !report.comparison;
  put("initial-state", report.equivalentInitialState ? "Equivalent" : "Unconfirmed");
  const fields = get("provenance-fields");
  fields.replaceChildren();
  for (const [key, name] of metadata) {
    if (!report[key]) continue;
    fields.append(field(name, report[key]));
  }
  if (report.comparison) fields.append(field("HTTP comparison policy SHA-256", report.comparison.sha256));
  get("provenance").hidden = !fields.childElementCount;
  get("provenance").open = false;
  renderEvidence();
}

function field(name, value) {
  const entry = element("div");
  entry.append(element("dt", name), element("dd", compactLabel(value)));
  return entry;
}

function renderEvidence() {
  const settings = groups[group];
  const rows = report[settings.field];
  const list = get("evidence-list");
  const detail = get("evidence-detail");
  for (const category of Object.keys(groups)) {
    get("show-" + category).setAttribute("aria-pressed", String(group === category));
  }
  get("evidence-empty").hidden = rows.length > 0;
  get("evidence-browser").hidden = !rows.length;
  put("evidence-empty", settings.empty);
  list.replaceChildren();
  detail.replaceChildren();
  if (!rows.length) return;

  const start = page * pageSize;
  const end = Math.min(rows.length, start + pageSize);
  put("entry-heading", settings.heading);
  put("page-position", count(start + 1) + "–" + count(end) + " of " + count(rows.length));
  for (let index = start; index < end; index++) {
    const row = rows[index];
    const button = element("button", undefined, "entry-button");
    button.type = "button";
    button.dataset.evidenceIndex = String(index);
    if (group === "http") {
      button.append(
        element("span", compactLabel(row.stepId), "entry-name"),
        element("span", formatValue(row.baseline.status) + " → " + formatValue(row.candidate.status), "entry-detail"),
      );
    } else if (group === "ids") {
      button.append(
        element("span", compactLabel(row.stepId), "entry-name"),
        element("span", row.mismatch ? "Wrong reference" : "Matched ID", "entry-detail"),
      );
    } else {
      const key = formatValue(row.key, 0);
      const label = row.idCorrespondenceColumns?.length ? "Reference mismatch · " + key : key;
      button.append(
        element("span", compactLabel(row.table), "entry-name"),
        element("span", compactLabel(label), "entry-detail"),
      );
    }
    const item = element("li");
    item.append(button);
    list.append(item);
  }
  get("pagination").hidden = rows.length <= pageSize;
  get("previous-page").disabled = !page;
  get("next-page").disabled = end === rows.length;
  renderSelected();
}

function renderSelected() {
  for (const button of get("evidence-list").querySelectorAll("button")) {
    if (Number(button.dataset.evidenceIndex) === selected) button.setAttribute("aria-current", "true");
    else button.removeAttribute("aria-current");
  }
  const row = report[groups[group].field][selected];
  const detail = get("evidence-detail");
  const heading = element("h3", compactLabel(group === "database" ? row.table : row.stepId), "detail-heading");
  heading.id = "detail-heading";
  const pair = element("div", undefined, "comparison");

  if (group === "http") {
    pair.append(
      lane("Baseline", "HTTP " + formatValue(row.baseline.status), row.baseline.body, "No response body"),
      lane("Candidate", "HTTP " + formatValue(row.candidate.status), row.candidate.body, "No response body"),
    );
    detail.replaceChildren(heading, pair);
    return;
  }

  if (group === "ids") {
    const location = element("p", compactLabel(row.output + " · " + (row.pointer || "response body")), "detail-context");
    if (row.mismatch) {
      pair.append(
        lane("Expected", "Candidate ID", row.expected, "ID absent"),
        lane("Actual", "Candidate value", row.actual, "Reference missing"),
      );
    } else {
      pair.append(
        lane("Baseline", "Generated ID", row.baseline, "ID absent"),
        lane("Candidate", "Generated ID", row.candidate, "ID absent"),
      );
    }
    detail.replaceChildren(heading, location, pair);
    return;
  }

  const differentKeys = row.candidateKey !== undefined;
  const columns = row.keyColumns.join(", ");
  const keyContext = differentKeys ? "Primary key columns · " + columns : columns + " = " + formatValue(row.key, 0);
  const context = element("p", compactLabel(keyContext), "detail-context");
  pair.append(
    lane("Baseline", row.baselineOperation, row.baseline ?? undefined, "Row absent",
      differentKeys ? primaryKey(row.key) : undefined),
    lane("Candidate", row.candidateOperation, row.candidate ?? undefined, "Row absent",
      differentKeys ? primaryKey(row.candidateKey) : undefined),
  );
  const before = element("details", undefined, "before");
  before.append(element("summary", "Before replay"), payload(row.before ?? undefined, "Row absent"));
  detail.replaceChildren(heading, context);
  if (row.idCorrespondenceColumns?.length) detail.append(referenceMismatch(row.idCorrespondenceColumns));
  detail.append(pair, before);
}

function primaryKey(key) {
  const fields = element("dl", undefined, "lane-key");
  const value = element("dd");
  value.append(payload(key, "", 0));
  fields.append(element("dt", "Primary key"), value);
  return fields;
}

function referenceMismatch(columns) {
  const panel = element("section", undefined, "row-reference");
  const list = element("ul", undefined, "reference-columns");
  list.setAttribute("role", "list");
  for (const column of columns) {
    const item = element("li");
    item.append(element("code", compactLabel(column)));
    list.append(item);
  }
  panel.append(
    element("h4", "Generated ID reference mismatch"),
    element("p", "These columns matched the generated ID in only one lane."),
    list,
  );
  return panel;
}

function lane(name, extra, value, emptyMessage, context) {
  const box = element("section", undefined, "lane lane-" + name.toLowerCase());
  const heading = element("div", undefined, "lane-heading");
  heading.append(element("h4", name), element("span", extra));
  box.append(heading);
  if (context) box.append(context);
  box.append(payload(value, emptyMessage));
  return box;
}

function payload(value, emptyMessage, spacing = 2) {
  const box = element("div", undefined, "payload");
  if (value === undefined) {
    box.append(element("p", emptyMessage, "payload-empty"));
    return box;
  }
  const text = formatValue(value, spacing);
  const pre = element("pre");
  pre.tabIndex = 0;
  pre.append(element("code", text.slice(0, previewLimit)));
  box.append(pre);
  if (text.length > previewLimit) {
    box.append(element("p", "Showing " + count(previewLimit) + " of " + count(text.length) + " characters. Open the original JSON for the full value.", "clip-notice"));
  }
  return box;
}

function chooseGroup(next) {
  if (!report || next === group) return;
  group = next;
  page = selected = 0;
  renderEvidence();
}

function changePage(direction) {
  page += direction;
  selected = page * pageSize;
  renderEvidence();
  get("evidence-list").querySelector("button").focus();
}

function clearReport() {
  loadID++;
  report = null;
  get("report").hidden = true;
  get("empty").hidden = false;
  for (const id of [
    "report-outcome", "report-failure", "report-source", "outcome-summary", "step-count",
    "http-count", "row-count", "http-tab-count", "db-tab-count", "id-tab-count", "initial-state", "provenance-fields",
    "evidence-list", "evidence-detail", "page-position",
  ]) put(id, "");
  get("report-source").removeAttribute("title");
  clearError();
  get("open-report").focus();
  put("load-status", "Report cleared");
}

get("example-report").addEventListener("click", () => loadExample(true));
get("open-report").addEventListener("click", () => get("report-file").click());
get("clear-report").addEventListener("click", clearReport);
get("show-http").addEventListener("click", () => chooseGroup("http"));
get("show-database").addEventListener("click", () => chooseGroup("database"));
get("show-ids").addEventListener("click", () => chooseGroup("ids"));
get("report-file").addEventListener("change", event => {
  const input = event.currentTarget;
  const file = input.files[0];
  input.value = "";
  if (!file) return;
  load(file.name, async () => {
    if (file.size > maxReportBytes) throw new Error("This report exceeds the 64 MiB limit.");
    try {
      return await file.text();
    } catch {
      throw new Error("This report could not be read.");
    }
  }, true);
});
get("evidence-list").addEventListener("click", event => {
  const button = event.target.closest("button[data-evidence-index]");
  if (!button) return;
  selected = Number(button.dataset.evidenceIndex);
  renderSelected();
});
get("previous-page").addEventListener("click", () => changePage(-1));
get("next-page").addEventListener("click", () => changePage(1));
loadExample(false);
