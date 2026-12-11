export const maxReportBytes = 64 * 1024 * 1024;

const outcomes = new Set(["equivalent", "regression", "incomplete"]);
const operations = new Set(["insert", "update", "delete", "unchanged"]);

function object(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value) && !JSON.isRawJSON(value);
}

function integer(value) {
  return JSON.isRawJSON(value) && /^(0|[1-9][0-9]*)$/.test(value.rawJSON) ? Number(value.rawJSON) : NaN;
}

function observation(value) {
  if (!object(value)) return false;
  const status = integer(value.status);
  return Number.isInteger(status) && status >= 100 && status <= 599;
}

function httpChange(change) {
  return object(change) && typeof change.stepId === "string" &&
    observation(change.baseline) && observation(change.candidate);
}

function rowChange(change) {
  return object(change) && typeof change.table === "string" &&
    Array.isArray(change.keyColumns) && change.keyColumns.every(column => typeof column === "string") &&
    Array.isArray(change.key) && change.key.length === change.keyColumns.length &&
    [change.before, change.baseline, change.candidate].every(row => row === null || object(row)) &&
    operations.has(change.baselineOperation) && operations.has(change.candidateOperation);
}

export function parseReport(text) {
  if (text.length > maxReportBytes) throw new Error("This report exceeds the 64 MiB limit.");
  if (!text.trim()) throw new Error("This report is empty. Open a JSON file written by stateproof verify.");
  if (typeof JSON.rawJSON !== "function") {
    throw new Error("Use a current browser to display report numbers exactly.");
  }
  let report;
  try {
    report = JSON.parse(text, (_key, value, context) =>
      typeof value === "number" ? JSON.rawJSON(context.source) : value);
  } catch {
    throw new Error("This file is not valid JSON.");
  }
  if (!object(report) || !("version" in report)) {
    throw new Error("Open a version 1 verification report written by stateproof verify.");
  }
  if (integer(report.version) !== 1) throw new Error("This report version is not supported.");
  const comparedSteps = integer(report.comparedSteps);
  if (!outcomes.has(report.outcome) || typeof report.equivalentInitialState !== "boolean" ||
      !Number.isSafeInteger(comparedSteps) || comparedSteps < 0 ||
      !Array.isArray(report.httpDifferences) || !report.httpDifferences.every(httpChange) ||
      !Array.isArray(report.databaseDifferences) || !report.databaseDifferences.every(rowChange) ||
      ["failure", "snapshotSha256", "baselineImageId", "candidateImageId"]
        .some(key => Object.hasOwn(report, key) && typeof report[key] !== "string")) {
    throw new Error("This JSON does not match the StateProof verification report format.");
  }
  return { ...report, comparedSteps };
}

export function formatValue(value, spacing = 2) {
  return JSON.stringify(value, null, spacing);
}
