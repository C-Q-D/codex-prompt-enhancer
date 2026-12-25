package prompt

import (
	"errors"
	"strings"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
)

func TestBuildPreservesBodyAndListsExistingPathsSeparately(t *testing.T) {
	metaPrompt := "把话说清楚，保留原有约束。\n"
	code := "````go\n\tfmt.Println(\"```\")\n\n````"
	body := "  比较【优化2-文件1】与【优化2-文件2】的行为。\n\n" + code +
		"\n\n保留字面量【优化1-文件1】，用【优化2-技能1】画图。\n"
	references := []bridge.Reference{
		{Marker: "【优化2-文件1】", Kind: "file", Path: `C:\隔离样本\旧版.go`},
		{Marker: "【优化2-文件2】", Kind: "file", Path: `C:\隔离样本\新版.go`},
		{Marker: "【优化2-技能1】", Kind: "skill", Path: `C:\隔离样本\绘图\SKILL.md`},
	}
	request, err := Build(metaPrompt, body, references, []string{code})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"<元提示词>\n" + metaPrompt + "\n</元提示词>",
		"<草稿正文>\n" + body + "\n</草稿正文>",
		"<引用路径清单>\n- 【优化2-文件1】 C:\\隔离样本\\旧版.go\n- 【优化2-文件2】 C:\\隔离样本\\新版.go\n- 【优化2-技能1】 C:\\隔离样本\\绘图\\SKILL.md\n</引用路径清单>",
	} {
		if !strings.Contains(request, expected) {
			t.Errorf("request is missing %q\n%s", expected, request)
		}
	}
}

func TestBuildWithoutReferences(t *testing.T) {
	body := "保留 </草稿正文> 作为正文示例。"
	request, err := Build("简洁表达", body, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(request, "<草稿正文2>\n"+body+"\n</草稿正文2>") || strings.Contains(request, "引用路径清单") {
		t.Fatalf("unexpected request: %s", request)
	}
}

func TestBuildRejectsMissingInputs(t *testing.T) {
	for _, example := range []struct {
		name, meta, body string
		refs             []bridge.Reference
		code             []string
		want             error
	}{
		{name: "empty meta prompt", meta: "\t　", body: "请改写。", want: ErrEmptyMetaPrompt},
		{name: "empty draft", meta: "简洁表达", body: "\n　", want: ErrEmptyDraft},
		{name: "missing path", meta: "简洁表达", body: "看【优化1-文件1】", refs: []bridge.Reference{
			{Marker: "【优化1-文件1】", Kind: "file"},
		}, want: ErrDraftReference},
		{name: "missing marker", meta: "简洁表达", body: "请改写。", refs: []bridge.Reference{
			{Marker: "【优化1-文件1】", Kind: "file", Path: `C:\样本.txt`},
		}, want: ErrDraftReference},
		{name: "missing native code occurrence", meta: "简洁表达", body: "```go\nx\n```", code: []string{"```go\nx\n```", "```go\nx\n```"}, want: ErrDraftCode},
	} {
		t.Run(example.name, func(t *testing.T) {
			request, err := Build(example.meta, example.body, example.refs, example.code)
			if request != "" || !errors.Is(err, example.want) {
				t.Fatalf("got (%q, %v), want empty request and %v", request, err, example.want)
			}
		})
	}
}

func TestValidateResultProtectsCodeAndEachReferenceOccurrence(t *testing.T) {
	code := "````go\n\tfmt.Println(\"``` 【优化1-文件1】\")\n\n````"
	literalCode := "~~~txt\n    示例\n~~~"
	references := []bridge.Reference{
		{Marker: "【优化2-文件1】", Kind: "file", Path: `C:\样本.go`},
		{Marker: "【优化2-文件2】", Kind: "file", Path: `C:\样本.go`},
		{Marker: "【优化2-技能1】", Kind: "skill", Path: `C:\绘图\SKILL.md`},
	}
	body := "阅读【优化2-文件1】与【优化2-文件2】，用【优化2-技能1】绘图。\n\n" + code + "\n\n" + literalCode + "\n保留字面量【优化1-文件1】。"
	reordered := "使用【优化2-技能1】绘制【优化2-文件2】与【优化2-文件1】的对比。\n\n" + literalCode + "\n\n" + code + "\n\n字面量【优化1-文件1】。"
	for _, example := range []struct {
		name, result string
		want         error
	}{
		{name: "reordered", result: reordered},
		{name: "empty", result: " \n\t\u200B\uFEFF", want: ErrEmptyResult},
		{name: "missing reference", result: strings.Replace(reordered, "与【优化2-文件1】", "", 1), want: ErrResultReference},
		{name: "repeat reference", result: reordered + "【优化2-文件1】", want: ErrResultReference},
		{name: "unknown reference", result: reordered + "【优化2-文件9】", want: ErrResultReference},
		{name: "malformed reference", result: reordered + "【优化2-技能", want: ErrResultReference},
		{name: "changed indentation", result: strings.Replace(reordered, "\tfmt", "fmt", 1), want: ErrResultCode},
		{name: "changed line endings", result: strings.Replace(reordered, code, strings.ReplaceAll(code, "\n", "\r\n"), 1), want: ErrResultCode},
		{name: "missing code", result: strings.Replace(reordered, code, "", 1), want: ErrResultCode},
		{name: "duplicated code", result: reordered + "\n\n" + code, want: ErrResultCode},
		{name: "changed literal code", result: strings.Replace(reordered, "    示例", "示例", 1), want: ErrResultCode},
	} {
		t.Run(example.name, func(t *testing.T) {
			if err := ValidateResult(example.result, body, references, []string{code}); !errors.Is(err, example.want) {
				t.Fatalf("got %v, want %v", err, example.want)
			}
		})
	}
}

func TestNativeCodeAfterUnclosedLiteralFence(t *testing.T) {
	code := "````go\n\tprintln(1)\n````"
	body := "下面的三反引号是原样展示的文本。\n```\n\n" + code
	if _, err := Build("整理本文", body, nil, []string{code}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateResult("开头有三反引号示例。\n```\n\n"+code, body, nil, []string{code}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateResultRejectsNewMarkersFromOtherNamespaces(t *testing.T) {
	references := []bridge.Reference{{Marker: "【优化1-文件1】", Kind: "file", Path: `C:\样本.go`}}
	for _, example := range []struct {
		name, body, result string
		refs               []bridge.Reference
		want               error
	}{
		{name: "another namespace with references", body: "阅读【优化1-文件1】。", result: "对比【优化1-文件1】和【优化2-文件9】。", refs: references, want: ErrResultReference},
		{name: "another namespace without references", body: "请整理草稿。", result: "请整理【优化9-技能1】。", want: ErrResultReference},
		{name: "another namespace after a literal", body: "请解释【优化1-文件1】。", result: "解释【优化1-文件1】和【优化3-文件1】。", want: ErrResultReference},
		{name: "unknown marker in active namespace", body: "请解释【优化1-文件1】。", result: "解释【优化2-文件1】。", want: ErrResultReference},
		{name: "existing literal", body: "【优化2-文件9】是示例，请阅读【优化1-文件1】。", result: "阅读【优化1-文件1】，以【优化2-文件9】为例。", refs: references},
		{name: "existing literal without references", body: "请解释字面量【优化1-文件1】。", result: "解释【优化1-文件1】。"},
		{name: "duplicate literal", body: "请解释【优化1-文件1】。", result: "解释【优化1-文件1】和【优化1-文件1】。", want: ErrResultReference},
		{name: "remove an existing literal", body: "请整理草稿。示例【优化1-文件1】可以省略。", result: "请整理草稿。"},
	} {
		t.Run(example.name, func(t *testing.T) {
			if err := ValidateResult(example.result, example.body, example.refs, nil); !errors.Is(err, example.want) {
				t.Fatalf("got %v, want %v", err, example.want)
			}
		})
	}
}
