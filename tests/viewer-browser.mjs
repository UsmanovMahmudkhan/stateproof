import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { performance } from "node:perf_hooks";

const {
  STATEPROOF_VIEWER_URL,
  STATEPROOF_CHROMIUM,
  STATEPROOF_PLAYWRIGHT,
  STATEPROOF_COMPARISON_REPORT,
  STATEPROOF_POSTGRES_REPORT,
} = process.env;

const [
  target = STATEPROOF_VIEWER_URL || "http://127.0.0.1:8090",
  executablePath = STATEPROOF_CHROMIUM || "/usr/bin/chromium",
  modulePath = STATEPROOF_PLAYWRIGHT || "playwright-core",
] = process.argv.slice(2);

const url = new URL(target);
assert.equal(url.protocol, "http:", "pass the viewer's HTTP URL");
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(url.hostname), "viewer URL must use loopback");
assert.ok(!url.username && !url.password, "viewer URL must not include credentials");
assert.ok(process.argv.length <= 5, "usage: node tests/viewer-browser.mjs [url] [chromium] [playwright-core path]");

const require = createRequire(import.meta.url);
const { chromium } = require(modulePath.startsWith(".") ? resolve(modulePath) : modulePath);
const browser = await chromium.launch({ executablePath, headless: true });

function report(outcome) {
  return {
    version: 1,
    outcome,
    snapshotSha256: "a".repeat(64),
    baselineImageId: "sha256:" + "b".repeat(64),
    candidateImageId: "sha256:" + "c".repeat(64),
    equivalentInitialState: outcome !== "incomplete",
    comparedSteps: outcome === "incomplete" ? 0 : 1,
    httpDifferences: [],
    databaseDifferences: [],
  };
}

function row(id, note = "Synthetic payment") {
  const fields = { payment_id: id, description: note };
  return {
    table: "public.payments",
    keyColumns: ["payment_id"],
    key: [id],
    before: { ...fields, refunded_cents: 0 },
    baseline: { ...fields, refunded_cents: 300 },
    candidate: { ...fields, refunded_cents: 600 },
    baselineOperation: "update",
    candidateOperation: "update",
  };
}

async function focusWithTab(page, locator) {
  await locator.waitFor({ state: "visible" });
  for (let attempt = 0; attempt < 16; attempt++) {
    await page.keyboard.press("Tab");
    if (await locator.evaluate((element) => element === document.activeElement)) {
      return;
    }
  }
  assert.fail("the requested control was not reachable via Tab");
}

function luminance(cssColor) {
  const channels = cssColor.match(/\d+(?:\.\d+)?/g).slice(0, 3).map(Number);
  const [red, green, blue] = channels.map((channel) => {
    const value = channel / 255;
    return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
}

function contrast(foreground, background) {
  const a = luminance(foreground);
  const b = luminance(background);
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

async function textContrast(locator) {
  const colors = await locator.evaluate((element) => {
    const style = getComputedStyle(element);
    return { text: style.color, background: style.backgroundColor };
  });
  return contrast(colors.text, colors.background);
}

async function assertNoPageOverflow(page) {
  const { width, contentWidth } = await page.evaluate(() => ({
    width: document.documentElement.clientWidth,
    contentWidth: document.documentElement.scrollWidth,
  }));
  assert.ok(contentWidth <= width, "page overflows its mobile viewport");
}

try {
  const context = await browser.newContext({ viewport: { width: 1440, height: 950 } });
  const requests = [];
  const unexpectedRequests = [];
  await context.route("**/*", (route) => {
    const request = route.request();
    if (new URL(request.url()).origin !== url.origin) {
      unexpectedRequests.push(request.url());
      return route.abort();
    }
    requests.push(request.url());
    return route.continue();
  });

  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto(url.href);

  const input = page.locator("#report-file");
  const source = page.locator("#report-source");
  const error = page.locator("#report-error");
  const outcome = page.locator("#report-outcome");
  const entries = page.locator("#evidence-list [data-evidence-index]");
  const detail = page.locator("#evidence-detail");
  const referenceWarning = detail.locator(".row-reference");
  const referenceColumns = referenceWarning.locator(".reference-columns code");
  const example = page.locator("#example-report");
  const clear = page.locator("#clear-report");
  const generatedIDs = page.locator("#show-ids");

  const expectOutcome = (label) => outcome.filter({ hasText: new RegExp(label, "i") }).waitFor();
  const expectSource = (filename) => source.filter({ hasText: filename }).waitFor();

  const upload = (name, data) => input.setInputFiles({
    name,
    mimeType: "application/json",
    buffer: Buffer.from(typeof data === "string" ? data : JSON.stringify(data)),
  });

  await expectOutcome("regression");
  await entries.filter({ hasText: "payment-1042" }).waitFor();
  assert.equal(await entries.count(), 1, "synthetic database evidence count");
  assert.ok(await generatedIDs.isHidden(), "the example has no comparison policy");
  assert.ok(await referenceWarning.isHidden(), "legacy rows have no reference warning");
  assert.equal(await detail.locator(".lane-key").count(), 0, "legacy rows use a common key");
  await detail.locator(".detail-context").filter({ hasText: "payment-1042" }).waitFor();
  for (const value of ["refunded_cents", "300", "600"]) {
    await detail.filter({ hasText: value }).waitFor();
  }
  const badgeContrast = await textContrast(page.locator("#outcome-badge"));
  const buttonContrast = await textContrast(page.locator("#open-report"));
  assert.ok(badgeContrast >= 4.5 && buttonContrast >= 4.5, "verdict and open button need readable text contrast");

  await page.locator("#show-http").focus();
  await page.keyboard.press("Enter");
  await entries.first().waitFor();
  assert.equal(await entries.count(), 1, "synthetic HTTP evidence count");

  await clear.click();
  await entries.first().waitFor({ state: "hidden" });
  await focusWithTab(page, example);
  const outline = await example.evaluate((element) => {
    const style = getComputedStyle(element);
    return {
      visible: element.matches(":focus-visible") && style.outlineStyle !== "none" &&
        Number.parseFloat(style.outlineWidth) >= 2,
      color: style.outlineColor,
      background: getComputedStyle(element.closest("header")).backgroundColor,
    };
  });
  assert.ok(outline.visible && contrast(outline.color, outline.background) >= 3, "example needs a visible focus outline");
  await page.keyboard.press("Enter");
  await expectOutcome("regression");
  await entries.filter({ hasText: "payment-1042" }).waitFor();

  const beforeImport = requests.length;
  await upload("equivalent.json", report("equivalent"));
  await expectSource("equivalent.json");
  await expectOutcome("equivalent");
  await entries.first().waitFor({ state: "hidden" });
  assert.equal(requests.length, beforeImport, "local report import made a network request");

  const hostile = '<img id="viewer-smoke-probe" src="/viewer-smoke-missing" onerror="document.body.dataset.viewerSmoke = 1">';
  const regression = report("regression");
  regression.databaseDifferences = [row("hostile-payment", hostile)];
  regression.databaseDifferences[0].candidate.ledger_sequence = "large-integer-placeholder";
  const regressionPayload = JSON.stringify(regression).replace('"large-integer-placeholder"', "9007199254740993");
  await upload("regression.json", regressionPayload);
  await expectSource("regression.json");
  await expectOutcome("regression");
  await page.locator("#show-database").click();
  await entries.filter({ hasText: "hostile-payment" }).click();
  await detail.filter({ hasText: /<img.*viewer-smoke-probe/ }).waitFor();
  await detail.filter({ hasText: "9007199254740993" }).waitFor();
  assert.equal(await page.locator("#viewer-smoke-probe").count(), 0, "report string became an HTML element");
  assert.equal(await page.locator("body").getAttribute("data-viewer-smoke"), null, "report string executed");

  await page.setViewportSize({ width: 390, height: 844 });
  await assertNoPageOverflow(page);
  await page.emulateMedia({ reducedMotion: "reduce" });

  if (STATEPROOF_COMPARISON_REPORT) {
    const cliReport = await readFile(STATEPROOF_COMPARISON_REPORT, "utf8");
    await upload("commerce-comparison.json", cliReport);
    await expectSource("commerce-comparison.json");
    await expectOutcome("regression");
    assert.equal(await page.locator("#http-count").innerText(), "0");
    assert.equal(await page.locator("#row-count").innerText(), "2");
    await generatedIDs.click();
    await entries.filter({ hasText: "find-order" }).click();
    for (const value of ["baseline-order-1", "candidate-order-1", "/id", "orderId"]) {
      await detail.filter({ hasText: value }).waitFor();
    }
  }

  const beforePostgresImport = requests.length;
  if (STATEPROOF_POSTGRES_REPORT) {
    const cliReport = await readFile(STATEPROOF_POSTGRES_REPORT, "utf8");
    await upload("postgres-comparison.json", cliReport);
    await expectSource("postgres-comparison.json");
    await expectOutcome("regression");
    assert.equal(await page.locator("#http-count").innerText(), "0");
    assert.equal(await page.locator("#row-count").innerText(), "1");
    await entries.filter({ hasText: "public.order_links" }).click();
    await referenceWarning.getByRole("heading", { name: "Generated ID reference mismatch", exact: true }).waitFor();
    assert.deepEqual(await referenceColumns.allTextContents(), ["order_id"]);
    const expectedRow = { link_key: "latest-order", order_id: "baseline-order-1" };
    for (const side of ["baseline", "candidate"]) {
      const payload = detail.locator(".lane-" + side + " .payload code");
      assert.deepEqual(JSON.parse(await payload.textContent()), expectedRow, "raw " + side + " row changed");
    }
    await detail.locator(".detail-context").filter({ hasText: "latest-order" }).waitFor();
    assert.equal(await detail.locator(".lane-key").count(), 0, "a common key needs no duplicate lane keys");
  }

  const baselineInteger = "9007199254740993";
  const candidateInteger = "9007199254740995";
  const longColumn = "reference_" + "x".repeat(52);
  const baselineText = "baseline-" + "x".repeat(250) + hostile;
  const candidateText = "candidate-" + "x".repeat(250) + hostile;
  const alignedRow = {
    table: "public.order_links",
    keyColumns: ["tenant", "link_id"],
    key: [baselineText, "baseline-key-integer"],
    candidateKey: [candidateText, "candidate-key-integer"],
    before: null,
    baseline: { tenant: baselineText, link_id: "baseline-key-integer", order_id: "baseline-order", [longColumn]: "baseline-order" },
    candidate: { tenant: candidateText, link_id: "candidate-key-integer", order_id: "baseline-order", [longColumn]: "baseline-order" },
    baselineOperation: "insert",
    candidateOperation: "insert",
    idCorrespondenceColumns: ["order_id", longColumn],
  };
  const alignedReport = { ...report("regression"), databaseDifferences: [alignedRow] };
  const alignedPayload = JSON.stringify(alignedReport)
    .replaceAll('"baseline-key-integer"', baselineInteger)
    .replaceAll('"candidate-key-integer"', candidateInteger);
  await upload("aligned-postgres.json", alignedPayload);
  await expectSource("aligned-postgres.json");
  const alignedEntry = entries.filter({ hasText: "public.order_links" });
  await focusWithTab(page, alignedEntry);
  assert.equal(await alignedEntry.evaluate(element => element.matches(":focus-visible")), true);
  await alignedEntry.getByText(/Reference mismatch/).waitFor();
  await page.keyboard.press("Enter");
  await referenceWarning.getByRole("heading", { name: "Generated ID reference mismatch", exact: true }).waitFor();
  assert.deepEqual(await referenceColumns.allTextContents(), ["order_id", longColumn]);

  for (const [side, integer, value] of [
    ["baseline", baselineInteger, baselineText],
    ["candidate", candidateInteger, candidateText],
  ]) {
    const laneKey = detail.locator(".lane-" + side + " .lane-key");
    assert.match(await laneKey.innerText(), /Primary key/);
    const key = await laneKey.locator("code").textContent();
    assert.deepEqual(JSON.parse(key.replace(integer, JSON.stringify(integer))), [value, integer]);
  }
  assert.equal(await page.locator("#viewer-smoke-probe").count(), 0, "key text became an HTML element");
  assert.ok(await textContrast(referenceWarning) >= 4.5, "the mismatch warning needs readable contrast");
  await assertNoPageOverflow(page);
  assert.equal(requests.length, beforePostgresImport, "PostgreSQL comparison import made a network request");

  for (const [name, metadata] of [
    ["short-key.json", { candidateKey: ["candidate"] }],
    ["non-string-column.json", { idCorrespondenceColumns: [1] }],
    ["duplicate-column.json", { idCorrespondenceColumns: ["order_id", "order_id"] }],
  ]) {
    await error.waitFor({ state: "hidden" });
    await upload(name, { ...alignedReport, databaseDifferences: [{ ...alignedRow, ...metadata }] });
    await error.waitFor();
    await expectSource("aligned-postgres.json");
    await expectOutcome("regression");
    await referenceWarning.waitFor();
    await upload("aligned-postgres.json", alignedPayload);
  }

  const digest = "d".repeat(64);
  const baselineID = "large-id-placeholder";
  const match = { stepId: "create-order", output: "orderId", pointer: "/id", baseline: baselineID, candidate: 7 };
  const reference = { output: "orderId", pointer: "/id", expected: 7 };
  const idRegression = report("regression");
  idRegression.comparison = {
    sha256: digest,
    generatedIDMatches: [match],
    referenceMismatches: [
      { ...reference, stepId: "find-order", actual: hostile },
      { ...reference, stepId: "list-orders", actual: null },
      { ...reference, stepId: "get-order" },
    ],
  };

  const beforeIDImport = requests.length;
  const idPayload = JSON.stringify(idRegression).replace('"large-id-placeholder"', "9007199254740993");
  await upload("wrong-reference.json", idPayload);
  await expectSource("wrong-reference.json");
  await entries.filter({ hasText: "find-order" }).waitFor();
  assert.equal(await generatedIDs.getAttribute("aria-pressed"), "true");
  assert.equal(await entries.count(), 4);
  await detail.getByRole("heading", { name: "Expected", exact: true }).waitFor();
  await detail.getByRole("heading", { name: "Actual", exact: true }).waitFor();
  await detail.filter({ hasText: /<img.*viewer-smoke-probe/ }).waitFor();
  assert.equal(await page.locator("#viewer-smoke-probe").count(), 0);

  await entries.filter({ hasText: "list-orders" }).click();
  await detail.locator(".lane-actual code").filter({ hasText: /^null$/ }).waitFor();
  await entries.filter({ hasText: "get-order" }).click();
  await detail.getByText("Reference missing", { exact: true }).waitFor();

  await focusWithTab(page, generatedIDs);
  assert.equal(await generatedIDs.evaluate(element => element.matches(":focus-visible")), true);
  assert.equal(await generatedIDs.evaluate(element => getComputedStyle(element).transitionDuration), "0s");
  await page.keyboard.press("Enter");
  await entries.filter({ hasText: "create-order" }).click();
  await detail.filter({ hasText: "9007199254740993" }).waitFor();
  assert.ok(await textContrast(generatedIDs) >= 4.5);
  await page.locator("#provenance summary").click();
  await page.locator("#provenance-fields").getByText(digest, { exact: true }).waitFor();
  await assertNoPageOverflow(page);
  assert.equal(requests.length, beforeIDImport, "ID comparison import made a network request");

  await upload("invalid-comparison.json", {
    ...report("equivalent"),
    comparison: { sha256: digest, generatedIDMatches: [{ ...match, candidate: {} }] },
  });
  await error.waitFor();
  await expectSource("wrong-reference.json");
  await expectOutcome("regression");

  await upload("incomplete.json", {
    ...report("incomplete"),
    failure: "Synthetic snapshot restore did not complete",
  });
  await expectSource("incomplete.json");
  await expectOutcome("incomplete");
  assert.ok(await generatedIDs.isHidden(), "ordinary reports hide the generated ID category");
  await page.getByText("Synthetic snapshot restore did not complete", { exact: true }).waitFor();

  for (const [name, data] of [["malformed.json", "{"], ["empty.json", ""]]) {
    await error.waitFor({ state: "hidden" });
    await upload(name, data);
    await error.waitFor();
    assert.notEqual((await error.innerText()).trim(), "", "invalid upload must explain the failure");
    await expectSource("incomplete.json");
    await expectOutcome("incomplete");

    await upload("incomplete.json", {
      ...report("incomplete"),
      failure: "Synthetic snapshot restore did not complete",
    });
    await error.waitFor({ state: "hidden" });
  }

  const maximum = report("regression");
  maximum.databaseDifferences = Array.from({ length: 10_000 }, (_, index) =>
    row("scale-row-" + String(index + 1).padStart(5, "0")),
  );
  const maximumPayload = JSON.stringify(maximum);
  const started = performance.now();
  await upload("large-report.json", maximumPayload);
  await expectSource("large-report.json");
  await expectOutcome("regression");
  await entries.filter({ hasText: "scale-row-00001" }).waitFor();
  const elapsed = performance.now() - started;

  assert.equal(await entries.count(), 50, "first page renders at most 50 of 10,000 rows");
  const firstPage = await page.locator("#page-position").innerText();
  await page.locator("#next-page").click();
  await entries.filter({ hasText: "scale-row-00051" }).waitFor();
  assert.equal(await entries.count(), 50, "second page renders at most 50 rows");
  assert.equal(await entries.filter({ hasText: "scale-row-00001" }).count(), 0, "previous page remained mounted");
  assert.notEqual(await page.locator("#page-position").innerText(), firstPage);
  await page.locator("#previous-page").click();
  await entries.filter({ hasText: "scale-row-00001" }).waitFor();
  await assertNoPageOverflow(page);

  await clear.click();
  await entries.first().waitFor({ state: "hidden" });
  assert.deepEqual(errors, [], "viewer raised uncaught page errors");
  assert.deepEqual(unexpectedRequests, [], "viewer attempted requests outside its own origin");
  assert.ok(!requests.some((request) => request.endsWith("/viewer-smoke-missing")), "hostile markup loaded a resource");

  console.log("Verified the example, report uploads, HTTP and PostgreSQL ID evidence, text rendering, keyboard access, and narrow viewport.");
  console.log("Contrast ratios for verdict, open button, and keyboard outline: " +
    [badgeContrast, buttonContrast, contrast(outline.color, outline.background)].map(value => value.toFixed(2)).join(", ") + ".");
  console.log("10,000 rows (" + Buffer.byteLength(maximumPayload) + " bytes), 50 per page, first page ready in " +
    elapsed.toFixed(1) + " ms on headless Chromium " + browser.version() + ".");
} finally {
  await browser.close();
}
