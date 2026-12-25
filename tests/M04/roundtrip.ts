import { createApp, h, nextTick, onMounted } from "vue";
import { Events } from "@wailsio/runtime";
import { LibraryStatus, ReadPrompt } from "../../src/frontend/bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/service";
import type { EntryRef } from "../../src/frontend/bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";
import PromptEditorBody from "../../src/frontend/src/manager/editor/PromptEditorBody.vue";
import PromptEditorToolbar from "../../src/frontend/src/manager/editor/PromptEditorToolbar.vue";
import { usePromptEditor } from "../../src/frontend/src/manager/editor/usePromptEditor";

const root = { libraryId: "m04-probe", path: "" };
const file = { ...root, path: "样例.md" };
const folder = { ...root, path: "子目录" };
const second = { ...root, path: "子目录/第二份.md" };

async function until(predicate: () => boolean) {
  const deadline = Date.now() + 8000;
  while (!predicate()) {
    if (Date.now() > deadline) throw new Error("WebView2 editor did not reach the expected state");
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
}

type FixtureChange =
  | "lock" | "external-edit" | "delete-navigation-target" | "rename-file" | "rename-directory"
  | "touch-relocated" | "update-relocated" | "invalidate-relocated" | "remove-relocated";

async function changeFixture(action: FixtureChange) {
  const done = new Promise<string>((resolve) => {
    Events.Once("m04:fixture-changed", ({ data }) => resolve(data));
  });
  await Events.Emit("m04:fixture-change", action);
  const status = await done;
  if (status !== "ok") throw new Error("Unable to update isolated fixture: " + status);
}

function editLeadParagraph(text: string) {
  const paragraph = document.querySelector<HTMLElement>(".ProseMirror > p");
  if (!paragraph) throw new Error("Could not find the lead paragraph");
  paragraph.focus();
  const selection = window.getSelection()!;
  selection.selectAllChildren(paragraph);
  if (!document.execCommand("insertText", false, text)) {
    throw new Error("WebView2 rejected the text input");
  }
}

function require(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}

createApp({
  setup() {
    const messages: string[] = [];
    const created: EntryRef[] = [];
    const editor = usePromptEditor({
      notify: (message) => messages.push(message),
      onCreated: (entry) => {
        require(editor.document.value?.file.path === entry.path, "create callback ran before the document opened");
        created.push(entry);
      },
    });

    async function open(entry: EntryRef) {
      require(await editor.open(entry), "Opening " + entry.path + " failed");
      await until(() => editor.ready.value);
    }

    let saveButtonLeft: number | undefined;

    async function checkToolbar(expectedStatus: string) {
      await nextTick();
      const header = document.querySelector("header")!;
      const status = header.querySelector(".editor-save-status");
      const buttons = header.querySelectorAll("button");
      const save = buttons[0];
      require(
        status?.textContent?.trim() === expectedStatus,
        "Unexpected toolbar status: " + status?.textContent,
      );
      require(
        buttons.length === 1 && save.textContent?.trim() === "保存" && save.querySelector("svg"),
        "The toolbar must only display the icon and text save button",
      );
      const rect = save.getBoundingClientRect();
      const style = getComputedStyle(save);
      require(
        rect.height === 34 && style.paddingInlineStart === "14px" && style.columnGap === "7px",
        "Save B dimensions differ",
      );
      if (saveButtonLeft === undefined) saveButtonLeft = rect.left;
      require(saveButtonLeft === rect.left, "Save button moved when the status or path changed");
    }

    onMounted(async () => {
      let result = "ok";
      try {
        // AC01: edit, save, switch away and reopen without altering untouched bytes.
        await open(file);
        await checkToolbar("");
        const original = editor.document.value!.markdown;
        const target = original.replace("替换这一段。", "这段已通过真实编辑器修改。");
        require(target !== original, "The editable fixture paragraph was missing");
        const surface = document.querySelector(".prompt-editor")!;
        require(getComputedStyle(surface).animationDuration === "0.16s", "The document fade is not 160 ms");
        const documentArea = document.querySelector<HTMLElement>(".ProseMirror")!;
        const titleOffset = () => documentArea.querySelector("h1")!.getBoundingClientRect().top -
          documentArea.getBoundingClientRect().top;
        const initialOffset = titleOffset();
        documentArea.focus();
        document.querySelector<HTMLElement>(".probe-search")!.focus();
        await until(() => documentArea.firstElementChild?.classList.contains("prosemirror-virtual-cursor") === true);
        require(Math.abs(titleOffset() - initialOffset) < 0.1,
          "The virtual cursor changed the top margin on blur");
        editLeadParagraph("这段已通过真实编辑器修改。");
        await until(() => editor.dirty.value);
        await checkToolbar("未保存");
        require(await editor.save(), "Save failed: " + messages.join(" / "));
        await checkToolbar("");
        require(!messages.length, "Saving unexpectedly notified the user");
        const onDisk = await ReadPrompt(file);
        require(onDisk.value?.markdown === target, "Markdown changed outside the edited paragraph");

        const article = document.querySelector("article")!;
        article.scrollTop = 100;
        require(article.scrollTop > 0, "The test document did not overflow the scrollable article");
        await open(second);
        require(article.scrollTop === 0, "Document switching did not reset scroll");
        await open(file);
        require(
          document.querySelector(".ProseMirror")?.textContent?.includes("这段已通过真实编辑器修改。"),
          "The edited paragraph did not render after reopening",
        );

        // AC04: use the same operations as the sidebar and leave controls.
        editLeadParagraph("这次修改将放弃。");
        await until(() => editor.dirty.value);
        const sameView = document.querySelector(".ProseMirror");
        require(await editor.open(file, "locate-active"), "Locating this file was blocked");
        require(!editor.leaveDialog.value && sameView === document.querySelector(".ProseMirror"),
          "Locating this file rebuilt its unsaved editor");

        const navigate = editor.open(second, "locate-active");
        await editor.chooseLeave("cancel");
        require(!(await navigate) && editor.dirty.value && sameView === document.querySelector(".ProseMirror"),
          "Cancelling location changed the current document or draft");
        for (const reason of ["close-window", "mutate-entry"] as const) {
          const requested = editor.checkCanLeave(reason);
          await editor.chooseLeave("cancel");
          require(!(await requested) && editor.dirty.value, "Cancelling " + reason + " lost the draft");
        }

        for (const reason of ["mutate-entry", "change-library"] as const) {
          const proceed = editor.checkCanLeave(reason);
          await editor.chooseLeave("discard");
          require((await proceed) && editor.dirty.value && sameView === document.querySelector(".ProseMirror"),
            "Preparing " + reason + " discarded the draft before the operation completed");
          require((await ReadPrompt(file)).value?.markdown === target, "Preparing to leave wrote the draft");
        }

        await changeFixture("delete-navigation-target");
        const openMissing = editor.open({ ...folder, path: "子目录/已被删除.md" }, "locate-active");
        await editor.chooseLeave("discard");
        require(!(await openMissing) && editor.dirty.value && sameView === document.querySelector(".ProseMirror") &&
          sameView?.textContent?.includes("这次修改将放弃。"),
          "A missing target discarded or rebuilt the original draft");

        const createThenCancel = editor.beginCreate(folder, "我的提示词 / 子目录");
        await editor.chooseLeave("discard");
        require(await createThenCancel, "Discard did not let the creation dialog open");
        editor.closeCreate();
        require(editor.dirty.value && sameView === document.querySelector(".ProseMirror"),
          "Cancelling the filename dialog discarded the original draft");

        const duplicateThenCancel = editor.beginCreate(folder, "我的提示词 / 子目录");
        await editor.chooseLeave("discard");
        require(await duplicateThenCancel, "Discard did not let the creation dialog reopen");
        editor.createName.value = "第二份.MD";
        require(!(await editor.create()) && editor.createName.value === "第二份.MD",
          "A duplicate create did not retain the attempted name");
        editor.closeCreate();
        require(editor.dirty.value && sameView === document.querySelector(".ProseMirror") &&
          (await ReadPrompt(file)).value?.markdown === target,
          "Cancelling duplicate creation lost the original draft or wrote it to disk");

        const discard = editor.open(second);
        await editor.chooseLeave("discard");
        require(await discard, "Discard did not permit switching documents");
        require((await ReadPrompt(file)).value?.markdown === target, "Discard wrote the draft to disk");
        await open(file);
        require(!editor.dirty.value && document.querySelector(".ProseMirror")?.textContent?.includes("这段已通过真实编辑器修改。"),
          "A successful discard switch restored the unsaved draft later");

        editLeadParagraph("切换文档前保存这段。");
        await until(() => editor.dirty.value);
        const saveAndLeave = editor.open(second);
        await editor.chooseLeave("save");
        require(await saveAndLeave, "Save and switch failed");
        const savedMarkdown = target.replace("这段已通过真实编辑器修改。", "切换文档前保存这段。");
        require((await ReadPrompt(file)).value?.markdown === savedMarkdown, "Switching did not persist the draft");
        await open(file);

        editLeadParagraph("需要保留的草稿。");
        await until(() => editor.dirty.value);
        const cancelCreate = editor.beginCreate(folder, "我的提示词 / 子目录");
        await editor.chooseLeave("cancel");
        require(!(await cancelCreate) && !editor.createDialog.value && editor.dirty.value,
          "Cancelling leave did not preserve the current document before creating");

        // AC06: a real save refusal must keep the file and its dirty editor.
        await changeFixture("lock");
        const refuseLeave = editor.checkCanLeave("change-library");
        await editor.chooseLeave("save");
        require(!(await refuseLeave) && editor.dirty.value &&
          document.querySelector(".ProseMirror")?.textContent?.includes("需要保留的草稿。"),
          "A failed save allowed leaving or lost the draft");
        await checkToolbar("未保存");
        require((await ReadPrompt(file)).value?.markdown === savedMarkdown, "A failed save altered the original");

        // AC05: check before any refresh, then after the clean-only refresh runs.
        await changeFixture("external-edit");
        require(!(await editor.save()) && editor.dirty.value && messages.at(-1)?.includes("其他程序修改"),
          "Saving without refreshing did not report the external edit or lost the draft");
        await editor.refreshCleanDocument();
        require(!(await editor.save()) && editor.dirty.value && messages.at(-1)?.includes("其他程序修改"),
          "Saving after refreshing did not report the external edit or lost the draft");
        require((await ReadPrompt(file)).value?.markdown === "外部内容\n", "The conflict overwrote external content");

        // AC02/03: root and subdirectory creation use real paths and stay silent on success.
        const newPrompt = editor.beginCreate(root, "我的提示词");
        await editor.chooseLeave("discard");
        require((await newPrompt) && editor.dirty.value, "Opening a filename dialog cleared the old draft before creation");
        editor.createName.value = "样例.MD";
        require(!(await editor.create()) && editor.createName.value === "样例.MD" && editor.createDialog.value,
          "A duplicate create altered the input or closed the dialog");

        const noticesBeforeCreating = messages.length;
        editor.createName.value = "新建_示例.MD";
        require(await editor.create(), "Creating a unique root prompt failed");
        await until(() => editor.ready.value);
        await checkToolbar("");
        require(document.querySelector(".ProseMirror h1")?.textContent === "新建_示例",
          "The new document title did not render literally");
        require(await editor.beginCreate(folder, "我的提示词 / 子目录"), "Could not create in a subdirectory");
        editor.createName.value = "新建_示例";
        require(await editor.create(), "Creating the same name in another directory failed");
        await until(() => editor.ready.value);
        await checkToolbar("");
        require(
          created.map((entry) => entry.path).join("|") === "新建_示例.md|子目录/新建_示例.md" &&
          messages.length === noticesBeforeCreating,
          "Creating reported an incorrect path or success notification",
        );
        require((await LibraryStatus()).value?.active.path === file.path, "Creating changed the active file");
        require((await ReadPrompt(file)).value?.markdown === "外部内容\n" && !editor.dirty.value,
          "Successful creation did not discard the old draft or altered its file");

        // File and ancestor changes keep the editor alive and retarget its next save.
        await open(second);
        editLeadParagraph("在改名和移动后保存这份草稿。");
        await until(() => editor.dirty.value);
        article.scrollTop = 100;
        const beforePathChange = article.scrollTop;
        const viewBeforePathChange = document.querySelector(".ProseMirror");
        require(beforePathChange > 0, "The test document could not scroll before relocating");

        await changeFixture("rename-file");
        const renamed = { ...second, path: "子目录/已改名.md" };
        require(editor.relocateEntry(second, renamed), "The renamed file was not retargeted");
        await changeFixture("rename-directory");
        const movedFolder = { ...folder, path: "已移动子目录" };
        const relocated = { ...renamed, path: "已移动子目录/已改名.md" };
        require(editor.relocateEntry(folder, movedFolder), "The moved directory was not retargeted");
        await nextTick();
        require(
          editor.document.value?.file.path === relocated.path && editor.dirty.value &&
          article.scrollTop === beforePathChange && document.querySelector(".ProseMirror") === viewBeforePathChange,
          "Changing the path replaced the existing draft editor or changed its scroll",
        );
        require(await editor.save(), "Saving after file and ancestor relocation failed");
        require(
          (await ReadPrompt(relocated)).value?.markdown.includes("在改名和移动后保存这份草稿。") &&
          (await ReadPrompt(second)).error?.code === "not_found",
          "Saving a relocated draft wrote to the wrong path",
        );

        const savedVersion = editor.document.value!.version;
        await changeFixture("touch-relocated");
        await editor.refreshCleanDocument(root.libraryId);
        require(editor.document.value?.version !== savedVersion &&
          viewBeforePathChange === document.querySelector(".ProseMirror"),
          "A timestamp-only refresh did not update the revision in place");

        await changeFixture("update-relocated");
        await editor.refreshCleanDocument("stale-library");
        require(editor.document.value?.markdown !== "# 外部更新\n", "A refresh from another library changed the document");

        let checks = 0;
        await editor.refreshCleanDocument(root.libraryId, () => ++checks === 1);
        require(checks === 2 && editor.document.value?.markdown !== "# 外部更新\n",
          "A refresh applied a result after its batch became stale");

        await editor.refreshCleanDocument(root.libraryId);
        await until(() => editor.ready.value);
        require(editor.document.value?.markdown === "# 外部更新\n", "The latest clean refresh did not display new content");
        await changeFixture("invalidate-relocated");
        await editor.refreshCleanDocument(root.libraryId);
        require(editor.document.value?.markdown === "# 外部更新\n" && messages.at(-1)?.includes("UTF-8"),
          "A read error cleared the editor or was not reported");
        await changeFixture("remove-relocated");
        await editor.refreshCleanDocument(root.libraryId);
        require(!editor.document.value && messages.at(-1)?.includes("已不存在"),
          "A missing clean document stayed open or was not reported");
      } catch (error) {
        result = String(error);
      }
      await Events.Emit("m04:verified", result);
    });

    return () => [
      h("header", { style: "display:flex;align-items:center;gap:9px" }, [
        h(PromptEditorToolbar, {
          editor,
          directoryLabel: editor.document.value?.file.path.includes("/") ? "我的提示词 / 子目录" : "我的提示词",
        }),
      ]),
      h("input", { class: "probe-search", type: "search", "aria-label": "搜索元提示词" }),
      h("article", { style: "height:220px;overflow:auto" }, [h(PromptEditorBody, { editor })]),
    ];
  },
}).mount("#app");
