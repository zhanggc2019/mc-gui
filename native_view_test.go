package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestBucketCreateAndExpiryForms verifies the private default and the visible impact of an expiry example.
func TestBucketCreateAndExpiryForms(t *testing.T) {
	logo, err := ui.DecodeBitmap(logoPNG)
	if err != nil {
		t.Fatal(err)
	}
	app := &nativeApp{ctx: t.Context(), logo: logo, connection: &Connection{Buckets: []Bucket{{Name: "media-test"}}}}
	view := ui.NewTester(app.view, 1000, 660)
	if err := view.Click("新建 Bucket"); err != nil || app.newBucket.access != privateAccess || !view.HasText("访问策略") {
		t.Fatalf("new Bucket did not start with private access: %v", err)
	}
	app.openBucketTools("media-test")
	app.editLifecycleRule(nil)
	view.Frame()
	if app.bucketOps.form.scope != expireByPrefix || view.HasText("启用后，整个 Bucket 中存放满 30 天的当前对象将由 MinIO 清理。") {
		t.Fatal("blank prefix would affect the entire Bucket")
	}
	if err := view.Click("临时文件 · 30 天"); err != nil || app.bucketOps.form.prefix != "tmp/" || !view.HasText(`启用后，路径以 "tmp/" 开头且存放满 30 天的当前对象将由 MinIO 清理。`) {
		t.Fatalf("expiry example did not fill the rule and explain its effect: %v, %q", err, view.Texts())
	}
}

// TestBucketNavigation checks whole-row double click and substring lookup in the native picker.
func TestBucketNavigation(t *testing.T) {
	logo, err := ui.DecodeBitmap(logoPNG)
	if err != nil {
		t.Fatal(err)
	}
	// The canceled context keeps the test on the native input path without making a network request.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	app := &nativeApp{
		ctx: ctx, logo: logo,
		connection: &Connection{Buckets: []Bucket{
			{Name: "app-assets-old"}, {Name: "prod-articles-archive"}, {Name: "client-files"},
		}},
	}
	view := ui.NewTester(app.view, 1100, 740)
	name, ok := view.Find("app-assets-old")
	if !ok {
		t.Fatal("missing Bucket row")
	}
	x, y := name.X+name.W+65, name.Y+name.H/2
	view.ClickAt(x, y)
	if app.objectsView || app.bucketRow < 0 {
		t.Fatal("a single click should select the Bucket row")
	}
	view.ClickAt(x, y)
	if !app.objectsView || app.bucket != "app-assets-old" || app.prefix != "" {
		t.Fatalf("a double click should open the selected Bucket root, got %q", app.bucket)
	}
	if err := view.Click("搜索并切换 Bucket"); err != nil {
		t.Fatal(err)
	}
	app.prefix, app.cursors = "previous/", []string{"", "old-page"}
	view.Type("TIC")
	if !view.HasText("prod-articles-archive") || view.HasText("client-files") {
		t.Fatalf("substring search did not narrow the options: %q", view.Texts())
	}
	if app.bucket != "app-assets-old" {
		t.Fatal("typing a query should leave the current Bucket active")
	}
	view.Key(0, ui.KeyEnter)
	if app.bucket != "prod-articles-archive" || app.prefix != "" || len(app.cursors) != 1 || app.cursors[0] != "" {
		t.Fatalf("Enter should switch to the matching Bucket root, got %q", app.bucket)
	}
}

// TestNativeWorkspace exercises the login form, Bucket table sorting and object rows.
func TestNativeWorkspace(t *testing.T) {
	logo, err := ui.DecodeBitmap(logoPNG)
	if err != nil {
		t.Fatal(err)
	}
	app := &nativeApp{
		logo: logo, remember: true, profile: "test-profile",
		sort: ui.SortOrder{Column: "size", Descending: true},
	}
	view := ui.NewTester(app.view, 1100, 740)
	for _, label := range []string{"连接到 MinIO", "记住登录并自动连接", "连接服务器"} {
		if !view.HasText(label) {
			t.Errorf("login view is missing %q", label)
		}
	}
	if err := view.Click("记住登录并自动连接"); err != nil || app.remember {
		t.Fatalf("native checkbox did not change the save preference: %v", err)
	}
	app.profiles.remember("", "生产环境", Login{Endpoint: "https://minio.example.com:9000"})
	app.profiles.remember("", "开发环境", Login{Endpoint: "http://127.0.0.1:9000"})
	view.Frame()
	if err := view.Click("开发环境"); err != nil || app.form.Endpoint != "http://127.0.0.1:9000" || !view.HasText("编辑连接") {
		t.Fatalf("native sidebar did not load the selected saved connection: %v", err)
	}
	app.showLogin = false
	app.connection = &Connection{
		Endpoint: "https://minio.example.com:9000", Buckets: []Bucket{{Name: "small-bucket"}, {Name: "large-bucket"}},
	}
	app.usage = map[string]usageResult{
		"small-bucket": {Usage: Usage{Size: 4, Objects: 1}},
		"large-bucket": {Usage: Usage{Size: 8192, Objects: 2}, server: true},
	}
	view.Frame()
	text := strings.Join(view.Texts(), "\n")
	large, small := strings.LastIndex(text, "large-bucket"), strings.LastIndex(text, "small-bucket")
	if large < 0 || small < 0 || large >= small || !view.HasText("8 KiB") {
		t.Fatalf("native overview did not sort by size descending: %q", view.Texts())
	}
	if err := view.Click("对象大小"); err != nil {
		t.Fatal(err)
	}
	text = strings.Join(view.Texts(), "\n")
	large, small = strings.LastIndex(text, "large-bucket"), strings.LastIndex(text, "small-bucket")
	if app.sort.Descending || small >= large {
		t.Fatalf("native header did not reverse the sort: %+v, texts %q", app.sort, view.Texts())
	}
	if err := view.Click("管理"); err != nil || !view.HasText("查看 Policy") || !view.HasText("生命周期规则") {
		t.Fatalf("Bucket management actions were not visible: %v", err)
	}
	if err := view.Click("移动全部对象"); err != nil || !view.HasText("开始移动") || !app.bucketOps.move {
		t.Fatalf("move did not open the target picker: %v", err)
	}
	if err := view.Click("搜索并选择目标 Bucket"); err != nil {
		t.Fatal(err)
	}
	view.Type("BUCKET")
	view.Key(0, ui.KeyEnter)
	if app.bucketOps.target == "" || app.bucketOps.target == app.bucketOps.source {
		t.Fatalf("target picker selected an invalid Bucket: %q", app.bucketOps.target)
	}
	app.modal = false
	app.bucket, app.objectsView, app.cursors = "large-bucket", true, []string{""}
	app.page = ObjectPage{Items: []Object{
		{Key: "测试.txt", Size: 25}, {Key: "nested/", Folder: true}, {Key: "empty/", Folder: true}, {Key: "pending/", Folder: true},
		{Key: "报价.DOCX"}, {Key: "maquette.PDF"}, {Key: "thumb.avif"}, {Key: "abf7412", Type: "video/mp4"},
	}}
	app.folderScan = &nativeTask{}
	app.folderUsage = map[string]usageResult{
		"nested/": {Usage: Usage{Size: 4096, Objects: 77}}, "empty/": {},
	}
	view.Frame()
	for _, label := range []string{"测试.txt", "25 B", "预览", "复制路径", "下载", "删除", "对象数", "4 KiB", "77", "0 B", "统计中…", "Word", "PDF", "图片", "视频"} {
		if !view.HasText(label) {
			t.Errorf("native object table is missing %q", label)
		}
	}
	app.focusedObject = app.page.Items[0]
	app.preview = objectPreview{text: "本地对象预览", note: "只读预览"}
	app.modal, app.modalKind = true, "preview"
	view.Frame()
	for _, text := range []string{"对象预览", "只读预览", "复制完整路径", "大小 25 B  ·  —", "文本"} {
		if !view.HasText(text) {
			t.Errorf("native preview dialog is missing %q", text)
		}
	}
	app.modal, app.objectsView, app.monitorView = false, false, true
	app.monitorAt = time.Now()
	app.monitor = serverMonitor{Mode: "online", Nodes: []monitorNode{{Endpoint: "localhost:9000", State: "online", Version: "test-version"}}}
	view.Frame()
	for _, text := range []string{"服务端监控", "报告用量", "S3 流量", "接收速率（上传方向）", "发送速率（下载方向）", "localhost:9000", "test-version"} {
		if !view.HasText(text) {
			t.Errorf("native monitor panel is missing %q", text)
		}
	}
}
