const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function setup() {
  const requests = [];
  const elements = new Map();
  const context = vm.createContext({
    Headers,
    URL,
    URLSearchParams,
    document: {
      addEventListener() {},
      getElementById(id) {
        if (!elements.has(id)) {
          elements.set(id, { value: "", textContent: "", disabled: false, className: "", open: false });
        }
        return elements.get(id);
      },
    },
    fetch(url, options) {
      return new Promise((resolve) => requests.push({ url, options, resolve }));
    },
  });
  for (const id of ["batch-node-import-textarea", "batch-node-import-result", "preview-batch-nodes-btn", "apply-batch-nodes-btn"]) {
    elements.set(id, { value: "", textContent: "", disabled: false, className: "", open: false });
  }
  vm.runInContext(fs.readFileSync(path.join(__dirname, "app.js"), "utf8"), context);
  vm.runInContext(`
    state.workspaceId = "workspace-a";
    const toasts = [];
    let renderCount = 0;
    renderInlineManager = () => { renderCount++; };
    updateSubscriptionSummary = () => {};
    closeDialog = () => {};
    showToast = (message, error) => toasts.push({ message, error });
  `, context);
  return { requests, elements, run: (code) => vm.runInContext(code, context) };
}

function respond(request, body, status = 200) {
  request.resolve({ status, headers: new Headers(), json: async () => body });
}

const twoNodesAndOneError = {
  ok: true,
  nodes: [
    { id: "vless-hk", type: "vless", name: "HK-01", server: "hk.example", port: 443 },
    { id: "vless-jp", type: "vless", name: "JP-02", server: "jp.example", port: 8443 },
  ],
  errors: [{ line: 2, kind: "INVALID_URI", message: "missing host" }],
};

const raw = [
  "vless://uuid-hk@hk.example:443?security=tls#HK-01",
  "vless://broken",
  "vless://uuid-jp@jp.example:8443?security=reality#JP-02",
].join("\n");

test("batch VLESS preview imports each valid line and reports invalid line numbers", async () => {
  const app = setup();
  app.elements.get("batch-node-import-textarea").value = raw;
  const pending = app.run("previewBatchNodeImport()");
  assert.equal(app.requests.length, 1);
  assert.equal(app.requests[0].url, "/api/parse");
  assert.equal(JSON.parse(app.requests[0].options.body).content, raw);
  respond(app.requests[0], twoNodesAndOneError);
  assert.equal(await pending, true);
  assert.equal(app.run("state.batchNodeImportPreview.entries.length"), 2);
  assert.deepEqual(Array.from(app.run("state.batchNodeImportPreview.entries.map((item) => item.line)")), [1, 3]);
  assert.equal(app.elements.get("apply-batch-nodes-btn").disabled, false);
  assert.equal(app.elements.get("apply-batch-nodes-btn").textContent, "导入 2 个节点");
  assert.match(app.elements.get("batch-node-import-result").textContent, /2 个有效节点，1 行失败/);

  assert.equal(app.run("importBatchNodeEntries()"), true);
  assert.equal(app.run("state.inlineEntries.length"), 2);
  assert.deepEqual(Array.from(app.run("state.inlineEntries.map((item) => item.name)")), ["HK-01", "JP-02"]);
  assert.deepEqual(Array.from(app.run("state.inlineEntries.map((item) => item.content)")), [raw.split("\n")[0], raw.split("\n")[2]]);
  assert.equal(app.run("state.inlineEntries.every((item) => item.status === 'parsed')"), true);
  assert.equal(app.run("renderCount"), 1);
  assert.match(app.run("toasts[0].message"), /已导入 2 个节点/);
});

test("batch import skips existing and repeated URI lines", async () => {
  const app = setup();
  app.run(`state.inlineEntries = [createInlineEntry({ name: "existing", content: "${raw.split("\n")[0]}" })]`);
  app.elements.get("batch-node-import-textarea").value = [raw.split("\n")[0], raw.split("\n")[2], raw.split("\n")[2]].join("\n");
  const pending = app.run("previewBatchNodeImport()");
  respond(app.requests[0], {
    ok: true,
    nodes: [
      { type: "vless", name: "HK-01" },
      { type: "vless", name: "JP-02" },
      { type: "vless", name: "JP-02" },
    ],
    errors: [],
  });
  await pending;
  assert.equal(app.run("state.batchNodeImportPreview.entries.length"), 1);
  assert.equal(app.run("state.batchNodeImportPreview.duplicateCount"), 2);
  assert.equal(app.run("importBatchNodeEntries()"), true);
  assert.equal(app.run("state.inlineEntries.length"), 2);
  assert.match(app.run("toasts[0].message"), /跳过 2 个重复项/);
});

test("changing batch text invalidates the previous preview", async () => {
  const app = setup();
  app.elements.get("batch-node-import-textarea").value = raw;
  const pending = app.run("previewBatchNodeImport()");
  respond(app.requests[0], twoNodesAndOneError);
  await pending;
  app.elements.get("batch-node-import-textarea").value = `${raw}\nvless://another@new.example:443#new`;
  assert.equal(app.run("importBatchNodeEntries()"), false);
  assert.equal(app.run("state.inlineEntries.length"), 0);
  assert.equal(app.elements.get("apply-batch-nodes-btn").disabled, true);
  assert.match(app.run("toasts[0].message"), /重新解析预览/);
});

test("batch preview with no valid nodes does not allow import", async () => {
  const app = setup();
  app.elements.get("batch-node-import-textarea").value = "vless://broken";
  const pending = app.run("previewBatchNodeImport()");
  respond(app.requests[0], { ok: true, nodes: [], errors: [{ line: 1, message: "missing host" }] });
  await pending;
  assert.equal(app.elements.get("apply-batch-nodes-btn").disabled, true);
  assert.equal(app.run("state.batchNodeImportPreview.entries.length"), 0);
  assert.equal(app.run("importBatchNodeEntries()"), false);
});
