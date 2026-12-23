package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"xflyupdater/internal/repository"
)

func TestSplitCLIArgsPreservesWindowsPathsAndQuotes(t *testing.T) {
	got, err := splitCLIArgs(`publish --repo D:\releases --dir "D:\my build\xvoice" --notes 'hello world'`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"publish", "--repo", `D:\releases`, "--dir", `D:\my build\xvoice`, "--notes", "hello world"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
	got, err = splitCLIArgs(`publish --notes "say \"hi\"" --name XVoice`)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"publish", "--notes", `say "hi"`, "--name", "XVoice"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("escaped quote: got %#v want %#v", got, want)
	}
	if _, err := splitCLIArgs(`publish --dir "unterminated`); err == nil {
		t.Fatal("unterminated quote should be rejected")
	}
}

func TestInteractiveSessionIsPersistentUntilExit(t *testing.T) {
	input := "help\nversion\n\npwd\nexit\n"
	var out, errOut bytes.Buffer
	code := runInteractive(strings.NewReader(input), &out, &errOut)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
	text := out.String()
	for _, want := range []string{"XFlyUpdater CLI", "XFlyUpdater> ", "1. 初始化发布仓库", "2. 发布一个版本", "6. 退出", "高级命令", "publish --repo", "XFlyUpdaterCLI " + cliVersion, "已退出"} {
		if !strings.Contains(text, want) {
			t.Errorf("interactive output missing %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "XFlyUpdater> ") < 5 {
		t.Fatalf("prompt should reappear after each command, output:\n%s", text)
	}
	if strings.Contains(errOut.String(), "panic") {
		t.Fatal(errOut.String())
	}
}

func TestGuidedMenuCanInitPublishListVerifyAndExit(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "my releases")
	payload := filepath.Join(root, "payload")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "app.txt"), []byte("first version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		"1", repo, "", // initialize, then Enter to return to menu
		"2", "1.0.0", `"` + payload + `"`, "first guided release", "", // publish XVoice, Enter to return
		"3", "", // list, Enter to return
		"4", "", // deep verify, Enter to return
		"6", // exit
	}
	var out, errOut bytes.Buffer
	code := runInteractive(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s\nstdout=%s", code, errOut.String(), out.String())
	}
	text := out.String()
	for _, want := range []string{"发布仓库创建成功", "发布成功：XVoice 1.0.0", "校验通过", "1.0.0", "已退出"} {
		if !strings.Contains(text, want) {
			t.Errorf("guided output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(errOut.String(), "失败") || strings.Contains(text, "命令未完成") {
		t.Fatalf("guided flow produced an error: stderr=%q", errOut.String())
	}
	opened, err := repository.Open(repo)
	if err != nil {
		t.Fatalf("guided init did not create a repository: %v", err)
	}
	if len(opened.Catalog.Products) != 1 || len(opened.Catalog.Products[0].Releases) != 1 {
		t.Fatalf("guided publish did not commit release: %+v", opened.Catalog)
	}
	if opened.Catalog.Products[0].Releases[0].Version != "1.0.0" {
		t.Fatalf("wrong published version: %+v", opened.Catalog.Products[0].Releases[0])
	}
}
