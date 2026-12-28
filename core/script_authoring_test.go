// script_authoring_test.go: 插件在线试跑、历史版本与回滚逻辑测试。
package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDryRunScriptJavaScriptUsesDefaultsAndKeepsScriptsClean(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIYING_RES", dir)
	code := "// [title: 演示]\n// [config: prefix:string:你好:前缀]\nlog('调试 ' + args);\nresult = config.prefix + ' ' + args;\n"
	out, err := DryRunScript("dryrun_demo.js", code, "世界")
	if err != nil {
		t.Fatalf("JS 试跑失败: %v", err)
	}
	if !strings.Contains(out, "调试 世界") || !strings.Contains(out, "你好 世界") {
		t.Fatalf("试跑输出不符: %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "scripts", "dryrun_demo.js")); err == nil {
		t.Fatal("试跑不应写入 scripts 目录")
	}
	if _, err := DryRunScript("bad.txt", "result=1", ""); err == nil {
		t.Fatal("不支持的扩展名应被拒绝")
	}
	if _, err := DryRunScript("../evil.js", "result=1", ""); err == nil {
		t.Fatal("路径穿越文件名应被拒绝")
	}
}

func TestDryRunScriptPythonReadsConfigAndArgs(t *testing.T) {
	requirePython(t)
	dir := t.TempDir()
	t.Setenv("JIYING_RES", dir)
	code := "# [config: prefix:string:Hi:前缀]\nimport os\nprint(os.environ.get('JIYING_CFG_PREFIX', '') + ' ' + os.environ.get('JIYING_ARGS', ''))\n"
	out, err := DryRunScript("dryrun_demo.py", code, "there")
	if err != nil {
		t.Fatalf("Python 试跑失败: %v", err)
	}
	if strings.TrimSpace(out) != "Hi there" {
		t.Fatalf("Python 试跑输出不符: %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "scripts", "dryrun_demo.py")); err == nil {
		t.Fatal("Python 试跑不应写入 scripts 目录")
	}
	if _, err := DryRunScript("dryrun_bad.py", "def broken(:\n", ""); err == nil {
		t.Fatal("Python 语法错误应返回失败")
	}
}

func TestScriptRevisionSaveListRestore(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIYING_RES", dir)
	name := "rev_demo.js"
	v1 := "// [title: 版本演示]\nresult = 'v1';\n"
	v2 := "// [title: 版本演示]\nresult = 'v2';\n"
	if _, err := installScriptAndSyncFeature(name, v1); err != nil {
		t.Fatalf("安装 v1 失败: %v", err)
	}
	if _, err := installScriptAndSyncFeature(name, v2); err != nil {
		t.Fatalf("安装 v2 失败: %v", err)
	}
	revs := ListRevisions("script", name)
	if len(revs) < 1 {
		t.Fatalf("覆盖安装后应保留历史版本，实际 %d 个", len(revs))
	}
	latest := revs[0]
	content, err := ReadRevision("script", name, latest.ID)
	if err != nil || content != v1 {
		t.Fatalf("最新历史版本应为 v1，实际 err=%v content=%q", err, content)
	}
	if _, err := ReadRevision("script", name, "../etc/passwd"); err == nil {
		t.Fatal("非法版本标识应被拒绝")
	}
	if err := RestoreRevision("script", name, latest.ID); err != nil {
		t.Fatalf("恢复历史版本失败: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "scripts", name))
	if err != nil || string(data) != v1 {
		t.Fatalf("恢复后文件内容应为 v1，实际 err=%v content=%q", err, string(data))
	}
	revs = ListRevisions("script", name)
	if len(revs) < 2 {
		t.Fatalf("恢复前应把当前内容另存为历史版本，实际 %d 个", len(revs))
	}
	contentV2, err := ReadRevision("script", name, revs[0].ID)
	if err != nil || contentV2 != v2 {
		t.Fatalf("恢复后最新历史版本应为 v2，实际 err=%v content=%q", err, contentV2)
	}
}

func TestSkillRevisionSaveAndRead(t *testing.T) {
	name := "rev_skill_test.js"
	if err := SaveRevision("skill", name, "module.exports = function(){ return 'a'; };\n"); err != nil {
		t.Fatalf("保存技能历史版本失败: %v", err)
	}
	revs := ListRevisions("skill", name)
	if len(revs) == 0 {
		t.Fatal("技能历史版本列表为空")
	}
	content, err := ReadRevision("skill", name, revs[0].ID)
	if err != nil || !strings.Contains(content, "return 'a'") {
		t.Fatalf("读取技能历史版本失败: %v %q", err, content)
	}
	if SaveRevision("skill", "../evil.js", "x") == nil {
		t.Fatal("非法技能名不应保存历史版本")
	}
}
