const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const { test } = require("node:test");
const vm = require("node:vm");

// Load the viewer with isolated storage and no interactive page.
function viewer(localStorage) {
  const context = {localStorage, document: {querySelector: () => null}};
  vm.runInNewContext(readFileSync(join(__dirname, "web/review.js"), "utf8"), context);
  return context;
}

// Create a test file with one closed fold and one open fold.
function file(key, diff) {
  return {key, node: {open: true, dataset: {diff}}, folders: [], folds: [
    {range: "1:4", open: false}, {range: "5:2", open: true},
  ]};
}

// Supply a native folder disclosure without a browser.
function folder(review, ...files) {
  const node = {open: true};
  return review.connectFolder(node, files);
}

// Keep each test's saved choices across simulated page loads.
function memoryStorage() {
  const values = new Map();
  return {
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => values.set(key, value),
    removeItem: key => values.delete(key),
  };
}

test("a changed file resets without losing another closed file's open folds", () => {
  const storage = memoryStorage();
  const {saveFileState} = viewer(storage);
  for (const key of ["a", "b"]) {
    const entry = file(key, "original");
    entry.node.open = false;
    saveFileState(entry);
  }

  const next = viewer(storage);
  const changed = file("a", "revised");
  assert.equal(next.restoreFileState(changed).size, 0);
  assert.equal(changed.node.open, true);
  assert.equal(next.restoreFileState(file("a", "original")).size, 0);

  const unchanged = file("b", "original");
  assert.deepEqual([...next.restoreFileState(unchanged)], ["5:2"]);
  assert.equal(unchanged.node.open, false);

  const parent = folder(next, changed, unchanged);
  const child = folder(next, unchanged);
  next.syncFolders([parent, child]);
  assert.equal(parent.node.open, true);
  assert.equal(child.node.open, false);
});

test("a nested folder starts closed only when all its files were closed", () => {
  const review = viewer();
  const main = file("main", "v1");
  const testFile = file("test", "v1");
  const sibling = file("other", "v1");
  const parent = folder(review, main, testFile, sibling);
  const child = folder(review, main, testFile);
  const other = folder(review, sibling);
  const folders = [parent, child, other];

  main.node.open = false;
  testFile.node.open = false;
  review.syncFolders(folders);
  assert.equal(child.node.open, false);
  assert.equal(parent.node.open, true);

  review.revealFile(main);
  assert.equal(parent.node.open, true);
  assert.equal(child.node.open, true);
  assert.equal(main.node.open, true);
  assert.equal(testFile.node.open, false);
  assert.equal(other.node.open, true);
});

test("malformed or unavailable storage leaves the viewer usable", () => {
  for (const localStorage of [undefined, {getItem: () => "{"}, {getItem: () => '{"expanded":{}}'}]) {
    const {restoreFileState, saveFileState} = viewer(localStorage);
    const entry = file("a", "original");
    assert.equal(restoreFileState(entry).size, 0);
    assert.equal(entry.node.open, true);
    entry.node.open = false;
    saveFileState(entry);
    assert.equal(entry.node.open, false);
  }
});

test("filtering paths reveals collapsed branches without changing saved files or folds", () => {
  const review = viewer();
  const files = ["ui/Search.tsx", "ui/Search.test.tsx", "lib/ui.ts"].map(path => {
    const entry = file(path, "diff");
    entry.path = {text: path};
    entry.link = {parentElement: {}};
    entry.node.open = false;
    return entry;
  });
  const ui = folder(review, files[0], files[1]);
  const lib = folder(review, files[2]);
  const folders = [ui, lib];
  for (const {node} of folders) node.parentElement = {};
  review.syncFolders(folders);
  assert.equal(ui.node.open, false);

  assert.equal(review.filterFiles(files, folders, "UI/search."), 2);
  assert.equal(ui.node.open, true);
  assert.equal(lib.node.parentElement.hidden, true);
  assert.equal(review.filterFiles(files, folders, "search.tsx"), 1);
  assert.deepEqual(files.map(f => f.link.parentElement.hidden), [false, true, true]);
  assert.equal(review.filterFiles(files, folders, ".*"), 0);
  assert.equal(ui.node.parentElement.hidden, true);

  assert.equal(review.filterFiles(files, folders, ""), 3);
  assert.equal(ui.node.open, true);
  assert.equal(lib.node.open, false);
  for (const {node} of folders) {
    assert.equal(node.parentElement.hidden, false);
  }
  for (const entry of files) {
    assert.equal(entry.node.open, false);
    assert.deepEqual(entry.folds.map(f => f.open), [false, true]);
    assert.equal(entry.link.parentElement.hidden, false);
  }
});

test("clearing a search immediately updates its results and restores input focus", () => {
  const review = viewer();
  let focused = false;
  const input = {value: "needle", focus() { focused = true; }};
  let query;
  review.clearSearch(input, () => { query = input.value; });
  assert.equal(query, "");
  assert.equal(focused, true);
});

test("fold ranges count originals and cover every chunk through the last hidden row", () => {
  const {groupRows} = viewer();
  const entry = {};
  const rows = Array.from({length: 130}, () => ({text: "line"}));
  rows[0].count = 2;
  rows[63].count = 65;
  groupRows(entry, rows, new Set(["62:65"]));

  const [first, second] = entry.folds;
  assert.equal(first.open, false);
  assert.equal(second.open, true);
  assert.deepEqual(Array.from(entry.chunks, chunk => chunk.rows.length), [64, 64, 2]);
  assert.deepEqual(second.chunks, entry.chunks);
  assert.equal(rows[64].parent, second);
  assert.equal(rows[128].parent, second);
  assert.equal(rows[129].parent, undefined);
});

test("literal search counts paths, previews and folded originals in patch order", () => {
  const {groupRows, searchRows, highlights} = viewer();
  const a = {path: {text: "a.b"}};
  const b = {path: {text: "axb"}};
  const preview = {text: "A.B", count: 1};
  const original = {text: "🍞a.b A.B"};
  groupRows(a, [preview, original], new Set());
  groupRows(b, [{text: "a.b"}], new Set());

  const search = searchRows([a, b], "a.b");
  assert.equal(search.total, 5);
  assert.equal(search.results.length, 4);
  assert.deepEqual([a.hits, b.hits], [4, 1]);
  assert.equal(preview.open, false);
  search.active = 3;
  const hits = [...highlights(original, search)];
  assert.deepEqual(hits.map(hit => [hit.index, hit.current]), [[2, false], [6, true]]);
  assert.equal(searchRows([a, b], "").total, 0);
  assert.equal(original.hits, 0);
});

test("a dense row highlights only the selected occurrence and keeps the full count", () => {
  const {groupRows, searchRows, highlights} = viewer();
  const entry = {path: {text: "file"}};
  const row = {text: "+".repeat(1000)};
  groupRows(entry, [row], new Set());
  const search = searchRows([entry], "+");
  assert.equal(search.total, 1000);
  assert.deepEqual([...highlights(row, search)], []);
  search.active = 921;
  const hits = [...highlights(row, search)];
  assert.equal(hits.length, 1);
  assert.equal(hits[0].index, 921);
  assert.equal(hits[0].current, true);
});
