import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { after, test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";

const frontend = new URL("../../src/frontend/", import.meta.url);
const requireFromFrontend = createRequire(new URL("package.json", frontend));
const { createServer } = await import(pathToFileURL(requireFromFrontend.resolve("vite")));
const { createSSRApp, h, nextTick } = requireFromFrontend("vue");
const { renderToString } = requireFromFrontend("vue/server-renderer");
const server = await createServer({
  root: fileURLToPath(frontend),
  server: { middlewareMode: true, port: 5312, hmr: false, ws: false },
  appType: "custom",
});
after(() => server.close());

const root = "/src/manager/browser/";
const { useLibraryBrowser } = await server.ssrLoadModule(root + "useLibraryBrowser.ts");
const { default: BrowserSidebar } = await server.ssrLoadModule(root + "BrowserSidebar.vue");

const fileA = "开发/前端/Prompt.MD";
const fileB = "写作/Prompt.md";

function scanResult(libraryId = "library", active = fileA) {
  return {
    error: null,
    value: {
      library: { libraryId, root: "F:\\测试提示词", active: { status: "ready", path: active } },
      directories: [
        { path: "写作", name: "写作" },
        { path: "开发/前端", name: "前端" },
        { path: "开发/空目录", name: "空目录" },
        { path: "开发", name: "开发" },
      ],
      prompts: [
        { path: fileB, name: "Prompt", preview: "" },
        { path: fileA, name: "Prompt", preview: "" },
        { path: "开发/Alpha.md", name: "Alpha", preview: "" },
        { path: "开发/zulu.md", name: "zulu", preview: "" },
      ],
    },
  };
}

function createBrowser(options = {}) {
  return useLibraryBrowser({ scanLibrary: async (id) => scanResult(id), notify: () => {}, ...options });
}

function render(browser, selected) {
  return renderToString(createSSRApp({ render: () => h(BrowserSidebar, { browser, selected }) }));
}

function row(html, path) {
  const start = html.lastIndexOf("<button", html.indexOf('data-prompt="' + path + '"'));
  return html.slice(start, html.indexOf("</button>", start));
}

test("M02-AC01 fold entire branches and keep root actions independent", async () => {
  const browser = createBrowser();
  await browser.refresh("library");
  const selected = browser.entryRef(fileA);
  assert.deepEqual([...browser.expanded.value], ["", "开发/前端", "开发"]);
  for (const expected of [false, true, false]) {
    browser.toggleDirectory("开发");
    assert.equal(browser.expanded.value.has("开发"), expected);
  }
  const folded = await render(browser, selected);
  assert.match(folded, /aria-expanded="false"[^>]+data-folder="开发"/);
  assert.match(folded, /id="browser-branch-[^"]+" class="branch" inert/);
  assert.match(folded, /aria-label="在根目录新建元提示词"/);
  assert.match(folded, /aria-label="在根目录新建文件夹"/);
  assert.match(row(folded, fileA), /aria-current="true"/);
  await browser.reveal(fileA);
  assert.match(await render(browser, selected), /aria-expanded="true"[^>]+data-folder="开发"/);
});

test("M02-AC02 name search restores tree scroll, expansion and editing selection", async () => {
  const browser = createBrowser();
  await browser.refresh("library");
  let selected = browser.entryRef(fileA);
  const openBefore = [...browser.expanded.value];
  assert.equal(browser.expanded.value.has("写作"), false);
  const nav = { scrollTop: 260 };
  browser.attachSidebar(nav);
  browser.setQuery("  rOMp  ");
  await nextTick();
  assert.equal(nav.scrollTop, 0);
  assert.deepEqual(new Set(browser.results.value.map((item) => item.path)), new Set([fileA, fileB]));
  const results = await render(browser, selected);
  assert.match(results, /全库搜索 · 2 个结果/);
  assert.match(results, /测试提示词 \/ 写作/);
  assert.match(results, /测试提示词 \/ 开发 \/ 前端/);
  assert.match(row(results, fileA), /aria-current="true"/);
  assert.doesNotMatch(row(results, fileB), /aria-current="true"/);
  nav.scrollTop = 64;

  // The editor has successfully opened the result in the folded branch.
  // This state-only test detaches its mock viewport for DOM-free navigation.
  selected = browser.entryRef(fileB);
  browser.attachSidebar(null);
  assert.equal(await browser.reveal(fileB), true);
  browser.attachSidebar(nav);
  assert.equal(browser.query.value, "  rOMp  ");
  assert.deepEqual([...browser.expanded.value], openBefore);
  assert.match(row(await render(browser, selected), fileB), /aria-current="true"/);

  browser.setQuery("");
  await nextTick();
  assert.equal(nav.scrollTop, 260);
  assert.deepEqual([...browser.expanded.value], openBefore);
  const tree = await render(browser, selected);
  assert.match(row(tree, fileB), /aria-current="true"/);
  assert.doesNotMatch(row(tree, fileA), /aria-current="true"/);
  assert.match(tree, /aria-expanded="true"[^>]+data-folder="开发"/);
  assert.match(tree, /aria-expanded="false"[^>]+data-folder="写作"/);
  browser.attachSidebar(null);
});

test("M02-AC03 mixed tree sorts folders first and keeps Markdown extensions out of labels", async () => {
  const browser = createBrowser();
  await browser.refresh("library");
  const tree = await render(browser);
  assert.ok(tree.indexOf('data-folder="开发/前端"') < tree.indexOf('data-prompt="开发/Alpha.md"'));
  assert.ok(tree.indexOf('data-prompt="开发/Alpha.md"') < tree.indexOf('data-prompt="开发/zulu.md"'));
  assert.match(row(tree, fileA), /title="Prompt"/);
  assert.doesNotMatch(row(tree, fileA), /title="Prompt\.MD"/i);
});

test("M02-AC04 an active change preserves edited file A and marks only B in tree and results", async () => {
  let active = fileA;
  const browser = createBrowser({ scanLibrary: async (id) => scanResult(id, active) });
  await browser.refresh("library");
  const selected = browser.entryRef(fileA);
  active = fileB;
  await browser.refresh("library");
  for (const query of ["", "prompt"]) {
    browser.setQuery(query);
    const html = await render(browser, selected);
    assert.match(row(html, fileA), /aria-current="true"/);
    assert.doesNotMatch(row(html, fileA), /class="active-mark/);
    assert.doesNotMatch(row(html, fileB), /aria-current="true"/);
    assert.match(row(html, fileB), /class="active-mark/);
    assert.equal((html.match(/class="active-mark/g) ?? []).length, 1);
  }
});

test("M02-AC05 expanding an empty folder and querying no results are distinguishable", async () => {
  const browser = createBrowser();
  await browser.refresh("library");
  browser.toggleDirectory("开发/空目录");
  const tree = await render(browser);
  assert.match(tree, /aria-expanded="true"[^>]+data-folder="开发\/空目录"/);
  assert.match(tree, /此文件夹暂无元提示词/);
  browser.setQuery("无结果");
  const results = await render(browser);
  assert.match(results, /没有找到匹配的元提示词/);
  assert.doesNotMatch(results, /此文件夹暂无元提示词/);
});

test("M02-AC06 a read failure is visible and retry restores file results", async () => {
  const messages = [];
  let reply = { value: null, error: { code: "permission_denied", message: "没有权限读取「开发」" } };
  const browser = createBrowser({ scanLibrary: async () => reply, notify: (...args) => messages.push(args) });
  assert.equal(await browser.refresh("library"), false);
  browser.setQuery("prompt");
  const failed = await render(browser);
  assert.match(failed, /没有权限读取「开发」/);
  assert.doesNotMatch(failed, /没有找到匹配的元提示词/);
  assert.deepEqual(messages, [["没有权限读取「开发」", true]]);
  reply = scanResult();
  assert.equal(await browser.refresh("library"), true);
  assert.match(await render(browser), /全库搜索 · 2 个结果/);
});

test("locate clears search and reveals ancestors, new file reveal optionally clears search without marking", async () => {
  const browser = createBrowser();
  await browser.refresh("library");
  browser.setQuery("prompt");
  await browser.reveal(fileB);
  assert.equal(browser.query.value, "prompt");
  assert.equal(await browser.locate(fileA), true);
  assert.equal(browser.query.value, "");
  assert.equal(browser.expanded.value.has("开发/前端"), true);
  assert.equal(browser.locatedPath.value, fileA);

  browser.reset();
  await browser.refresh("library");
  browser.setQuery("prompt");
  await browser.reveal("开发/空目录/新建.md", { clearSearch: true });
  assert.equal(browser.query.value, "");
  assert.equal(browser.expanded.value.has("开发/空目录"), true);
  assert.equal(browser.locatedPath.value, undefined);
  browser.reset();
});

test("discard a completed scan from an older library or request", async () => {
  const waiting = [];
  const browser = createBrowser({ scanLibrary: (id) => new Promise((resolve) => waiting.push(() => resolve(scanResult(id)))) });
  const previous = browser.refresh("old");
  const next = browser.refresh("new");
  waiting[1]();
  assert.equal(await next, true);
  browser.setQuery("prompt");
  waiting[0]();
  assert.equal(await previous, false);
  assert.deepEqual(browser.entryRef(fileA), { libraryId: "new", path: fileA });
  assert.equal(browser.query.value, "prompt");

  const olderRequest = browser.refresh("new");
  const newerRequest = browser.refresh("new");
  waiting[3]();
  assert.equal(await newerRequest, true);
  waiting[2]();
  assert.equal(await olderRequest, false);
});

test("canonical path resolution requires exact spelling where Windows allows both variants", async () => {
  const browser = createBrowser({ scanLibrary: async () => {
    const result = scanResult();
    result.value.prompts.push({ path: "开发/前端/prompt.md", name: "prompt", preview: "" });
    return result;
  }});
  await browser.refresh("library");
  assert.equal(browser.findPrompt(fileA).path, fileA);
  assert.equal(browser.findPrompt("写作/Prompt.MD").path, fileB);
  assert.equal(browser.findPrompt("开发/前端/PROMPT.md"), undefined);
});
test("a committed active selection wins against an in-flight stale scan", async () => {
  let newest = scanResult();
  let resolveScan;
  let delayed = false;
  const browser = createBrowser({
    scanLibrary: () => delayed
      ? new Promise((resolve) => { resolveScan = resolve; })
      : Promise.resolve(newest),
  });
  await browser.refresh("library");
  delayed = true;
  const refresh = browser.refresh("library");
  newest = scanResult("library", fileB);
  browser.applyActiveState(newest.value.library);
  assert.equal(browser.activeCard.value.path, fileB);
  resolveScan(scanResult());
  await refresh;
  assert.equal(browser.activeCard.value.path, fileB);
  browser.applyActiveState(scanResult("old", fileA).value.library);
  assert.equal(browser.activeCard.value.path, fileB);
});

test("a failed refresh retains previously loaded branches and selection", async () => {
  let reply = scanResult();
  const browser = createBrowser({ scanLibrary: async () => reply });
  await browser.refresh("library");
  browser.setQuery("prompt");
  reply = { value: null, error: { code: "permission_denied", message: "无法读取子分类" } };
  assert.equal(await browser.refresh("library"), false);
  const markup = await render(browser, browser.entryRef(fileA));
  assert.match(markup, /无法读取子分类/);
  assert.match(row(markup, fileA), /aria-current="true"/);
  assert.match(row(markup, fileA), /class="active-mark/);
  assert.equal(browser.query.value, "prompt");
});