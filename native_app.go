package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type usageResult struct {
	Usage
	server bool
	err    error
}

type usageRun struct {
	cancel  context.CancelFunc
	reading bool
	names   map[string]bool
	target  string
}

type nativeTask struct {
	cancel context.CancelFunc
	label  string
}

type nativeApp struct {
	ctx     context.Context
	store   *Storage
	window  *mygo.Window
	logo    ui.ImageSource
	profile string

	form        Login
	formName    string
	formID      string
	connectedID string
	profiles    connectionBook
	remember    bool
	loginBusy   string
	showSecret  bool
	showLogin   bool
	connection  *Connection
	notice      string
	failed      bool

	objectsView bool
	bucketQuery string
	bucketTable ui.ListState
	bucketRow   int
	sort        ui.SortOrder
	usage       map[string]usageResult
	dirty       map[string]bool
	scan        *usageRun

	monitorView  bool
	monitor      serverMonitor
	monitorAt    time.Time
	monitorError string
	monitorRead  *nativeTask
	monitorTable ui.ListState
	trafficWatch *nativeTask
	traffic      trafficSample
	trafficIn    *float64
	trafficOut   *float64
	trafficError string

	bucket      string
	prefix      string
	cursors     []string
	page        ObjectPage
	objectTable ui.ListState
	listing     *nativeTask
	objectError string
	task        *nativeTask
	folderScan  *nativeTask
	folderUsage map[string]usageResult

	modal         bool
	modalKind     string
	newBucket     newBucketForm
	bucketOps     bucketOperations
	focusedObject Object
	preview       objectPreview
	previewCopied bool
	shareDuration string
	shareLink     string
}

// update applies an asynchronous result on the same thread that draws the interface.
func (a *nativeApp) update(apply func()) {
	mygo.RunOnMain(func() {
		if a.ctx.Err() == nil {
			apply()
			a.window.Invalidate()
		}
	})
}

// restore loads every saved connection and reconnects to the last one used.
func (a *nativeApp) restore() {
	if a.profile == "" {
		a.feedback("此 Windows 用户无法保存连接。", true)
		return
	}
	book, err := loadProfile(a.profile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		a.feedback("无法读取保存的连接，请重新输入登录信息。", true)
		return
	}
	a.profiles = book
	if _, exists := book.find(book.Last); exists {
		a.editConnection(book.Last)
		a.connect(true)
	}
}

// editConnection opens either a saved connection or a blank form for a new address.
func (a *nativeApp) editConnection(id string) {
	if a.loginBusy != "" || a.task != nil {
		return
	}
	entry, _ := a.profiles.find(id)
	a.stopTrafficWatch()
	a.stopFolderUsage()
	a.formID, a.formName, a.form = entry.ID, entry.Name, entry.Login
	a.showLogin, a.showSecret, a.remember = true, false, a.profile != ""
	a.feedback("", false)
}

// connect verifies credentials before remembering the selected entry and switching workspaces.
func (a *nativeApp) connect(restoring bool) {
	if a.loginBusy != "" || a.task != nil {
		return
	}
	login := a.form
	name, selected := a.formName, a.formID
	remember := a.remember
	book := connectionBook{Last: a.profiles.Last, Entries: slices.Clone(a.profiles.Entries)}
	a.feedback("", false)
	a.stopReads()
	a.loginBusy = "正在连接…"
	if restoring {
		a.loginBusy = "正在恢复上次连接…"
	}
	go func() {
		connection, err := a.store.Connect(a.ctx, login)
		var saveErr error
		active := selected
		if err == nil && a.profile != "" && !restoring {
			login.Endpoint, login.Access, login.Bucket = connection.Endpoint, strings.TrimSpace(login.Access), strings.TrimSpace(login.Bucket)
			if remember {
				active = book.remember(selected, name, login)
			} else {
				book.forget(selected)
				book.Last, active = "", ""
			}
			saveErr = saveProfile(a.profile, book)
		}
		a.update(func() {
			a.loginBusy = ""
			if err != nil {
				a.feedback(err.Error(), true)
				return
			}
			a.connection = &connection
			a.connectedID = active
			a.showLogin, a.objectsView, a.monitorView = false, false, false
			a.monitor, a.monitorAt, a.monitorError = serverMonitor{}, time.Time{}, ""
			a.monitorTable = ui.ListState{}
			a.usage = make(map[string]usageResult)
			a.dirty = make(map[string]bool)
			a.bucket, a.prefix, a.bucketQuery = "", "", ""
			a.page = ObjectPage{}
			a.newBucket = newBucketForm{}
			a.bucketTable = ui.ListState{}
			a.form.Secret = ""
			a.showSecret = false
			if saveErr != nil {
				a.feedback("连接已建立，但无法更新本地保存的登录信息。", true)
			} else {
				a.profiles = book
			}
			a.startUsage(a.bucketNames(), true)
		})
	}()
}

// feedback displays the latest action result without changing pages.
func (a *nativeApp) feedback(message string, failed bool) {
	a.notice, a.failed = message, failed
}

// forget removes the selected entry without touching the other saved connections.
func (a *nativeApp) forget(id string) {
	book := connectionBook{Last: a.profiles.Last, Entries: slices.Clone(a.profiles.Entries)}
	book.forget(id)
	if err := saveProfile(a.profile, book); err != nil {
		a.feedback("无法移除本地保存的登录信息。", true)
		return
	}
	a.profiles = book
	if a.formID == id {
		a.formID, a.form.Secret, a.remember = "", "", false
	}
	if a.connectedID == id {
		a.connectedID = ""
	}
	a.feedback("已忘记保存的登录信息。", false)
}

// stopReads cancels pending requests before changing the active session.
func (a *nativeApp) stopReads() {
	a.stopTrafficWatch()
	a.stopFolderUsage()
	a.folderUsage = nil
	if a.scan != nil {
		a.scan.cancel()
		a.scan = nil
	}
	if a.listing != nil {
		a.listing.cancel()
		a.listing = nil
	}
	if a.monitorRead != nil {
		a.monitorRead.cancel()
		a.monitorRead = nil
	}
}

// disconnect clears the workspace while retaining the saved connection list.
func (a *nativeApp) disconnect() {
	if a.task != nil || a.loginBusy != "" {
		return
	}
	a.stopReads()
	a.store.Disconnect()
	a.connection = nil
	a.objectsView, a.monitorView = false, false
	a.bucket, a.prefix, a.bucketQuery = "", "", ""
	a.modal = false
	a.page = ObjectPage{}
	a.editConnection(a.connectedID)
	a.connectedID = ""
}

// bucketNames returns a detached list for background usage requests.
func (a *nativeApp) bucketNames() []string {
	names := make([]string, 0, len(a.connection.Buckets))
	for _, bucket := range a.connection.Buckets {
		names = append(names, bucket.Name)
	}
	return names
}

// hasBucket tells background callbacks whether their target still exists in this view.
func (a *nativeApp) hasBucket(name string) bool {
	return slices.ContainsFunc(a.connection.Buckets, func(bucket Bucket) bool { return bucket.Name == name })
}

// startUsage gets one server snapshot and limits fallback scans to three concurrent buckets.
func (a *nativeApp) startUsage(names []string, snapshot bool) {
	if len(names) == 0 || a.scan != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	run := &usageRun{cancel: cancel, reading: snapshot, names: make(map[string]bool, len(names))}
	for _, name := range names {
		run.names[name] = true
		delete(a.dirty, name)
	}
	a.scan = run
	go func() {
		defer cancel()
		cached := map[string]Usage{}
		if snapshot {
			cached, _ = a.store.UsageSnapshot(ctx)
			a.update(func() {
				if a.scan == run {
					run.reading = false
					for _, name := range names {
						if usage, ok := cached[name]; ok {
							a.recordUsage(run, name, usageResult{Usage: usage, server: true})
						}
					}
				}
			})
		}
		var workers sync.WaitGroup
		for worker := range min(3, len(names)) {
			workers.Go(func() {
				for i := worker; i < len(names) && ctx.Err() == nil; i += 3 {
					name := names[i]
					if _, ok := cached[name]; ok {
						continue
					}
					usage, err := a.store.Usage(ctx, name)
					if ctx.Err() == nil {
						a.update(func() { a.recordUsage(run, name, usageResult{Usage: usage, err: err}) })
					}
				}
			})
		}
		workers.Wait()
		a.update(func() {
			if a.scan == run {
				a.scan = nil
				if ctx.Err() == nil {
					a.flushDirtyUsage()
				} else if run.target != "" {
					a.feedback(run.target+" · 已停止扫描。", false)
				}
			}
		})
	}()
}

// recordUsage ignores data captured before a write or after a switch of connection.
func (a *nativeApp) recordUsage(run *usageRun, name string, result usageResult) {
	if a.scan != run {
		return
	}
	delete(run.names, name)
	if a.dirty[name] || !a.hasBucket(name) {
		return
	}
	if run.target == name {
		if result.err != nil {
			a.feedback(name+" · 更新用量失败："+result.err.Error(), true)
			if previous, ok := a.usage[name]; ok && previous.err == nil {
				return
			}
		} else {
			a.feedback(fmt.Sprintf("%s · 用量已更新：%s，%d 个对象。", name, formatBytes(result.Size), result.Objects), false)
		}
	}
	a.usage[name] = result
}

// updateBucketUsage scans only the chosen Bucket and reports the outcome in the workspace.
func (a *nativeApp) updateBucketUsage(name string) {
	if a.scan != nil {
		return
	}
	a.startUsage([]string{name}, false)
	a.scan.target = name
	a.feedback(name+" · 正在扫描当前对象版本，完成后会更新大小和对象数。", false)
}

// invalidateUsage coalesces changes made while a previous scan is in progress.
func (a *nativeApp) invalidateUsage(name string) {
	delete(a.usage, name)
	a.dirty[name] = true
	if name == a.bucket {
		a.stopFolderUsage()
		a.folderUsage = nil
	}
	a.flushDirtyUsage()
}

// flushDirtyUsage scans only the buckets affected by the client's own writes.
func (a *nativeApp) flushDirtyUsage() {
	if a.scan != nil {
		return
	}
	var names []string
	for name := range a.dirty {
		if a.hasBucket(name) {
			names = append(names, name)
		} else {
			delete(a.dirty, name)
		}
	}
	a.startUsage(names, false)
}

// toggleUsage stops active work or scans missing results before starting a full rescan.
func (a *nativeApp) toggleUsage() {
	if a.scan != nil {
		a.scan.cancel()
		return
	}
	names := a.bucketNames()
	var missing []string
	for _, name := range names {
		if item, ok := a.usage[name]; !ok || item.err != nil {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		names = missing
	}
	a.startUsage(names, false)
}

// runTask performs blocking requests or system dialogs outside the drawing thread.
func (a *nativeApp) runTask(label string, work func(context.Context) (func(), error)) {
	if a.task != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	task := &nativeTask{cancel: cancel, label: label}
	a.task = task
	a.feedback("", false)
	go func() {
		defer cancel()
		apply, err := work(ctx)
		a.update(func() {
			a.task = nil
			if ctx.Err() != nil {
				a.feedback("操作已取消。", false)
			} else if err != nil {
				a.feedback(err.Error(), true)
			} else if apply != nil {
				apply()
			}
		})
	}()
}

// refreshBuckets reloads names and then refreshes server usage without blocking the interface.
func (a *nativeApp) refreshBuckets() {
	a.runTask("正在刷新 Bucket 列表…", func(ctx context.Context) (func(), error) {
		buckets, err := a.store.Buckets(ctx)
		return func() {
			a.connection.Buckets = buckets
			for name := range a.usage {
				if !a.hasBucket(name) {
					delete(a.usage, name)
				}
			}
			if a.scan == nil {
				a.startUsage(a.bucketNames(), true)
			} else {
				for _, bucket := range buckets {
					if _, measured := a.usage[bucket.Name]; !measured && !a.scan.names[bucket.Name] {
						a.dirty[bucket.Name] = true
					}
				}
			}
			if a.bucket != "" && !a.hasBucket(a.bucket) {
				a.bucket = ""
				a.openPrefix("")
			}
		}, err
	})
}

// openBucket resets navigation to the selected bucket's root.
func (a *nativeApp) openBucket(name string) {
	a.stopTrafficWatch()
	a.objectsView, a.monitorView, a.showLogin = true, false, false
	if a.bucket != name {
		a.folderUsage = nil
	}
	a.bucket = name
	a.openPrefix("")
}

// refreshObjects discards cached directory totals and reloads the current directory.
func (a *nativeApp) refreshObjects() {
	a.folderUsage = nil
	a.openPrefix(a.prefix)
}

// openPrefix restarts pagination at the exact S3 directory prefix.
func (a *nativeApp) openPrefix(prefix string) {
	a.prefix = prefix
	a.cursors = []string{""}
	a.loadObjects()
}

// loadObjects cancels superseded requests and keeps replies tied to their requested page.
func (a *nativeApp) loadObjects() {
	a.stopFolderUsage()
	if a.listing != nil {
		a.listing.cancel()
		a.listing = nil
	}
	a.objectTable, a.page, a.objectError = ui.ListState{}, ObjectPage{}, ""
	if a.bucket == "" || a.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	task := &nativeTask{cancel: cancel}
	a.listing = task
	bucket, prefix, cursor := a.bucket, a.prefix, a.cursors[len(a.cursors)-1]
	go func() {
		defer cancel()
		page, err := a.store.Objects(ctx, bucket, prefix, cursor)
		a.update(func() {
			if a.listing != task {
				return
			}
			a.listing = nil
			a.page = page
			if err != nil {
				a.objectError = err.Error()
				return
			}
			a.startFolderUsage()
		})
	}()
}

// startFolderUsage scans only displayed prefixes, publishing each total as it finishes.
func (a *nativeApp) startFolderUsage() {
	if !a.objectsView || a.showLogin || a.folderScan != nil || a.ctx.Err() != nil {
		return
	}
	var prefixes []string
	for _, item := range a.page.Items {
		if result, found := a.folderUsage[item.Key]; item.Folder && (!found || result.err != nil) {
			delete(a.folderUsage, item.Key)
			prefixes = append(prefixes, item.Key)
		}
	}
	if len(prefixes) == 0 {
		return
	}
	if a.folderUsage == nil {
		a.folderUsage = make(map[string]usageResult)
	}
	ctx, cancel := context.WithCancel(a.ctx)
	task := &nativeTask{cancel: cancel}
	a.folderScan = task
	bucket := a.bucket
	go func() {
		defer cancel()
		var workers sync.WaitGroup
		const parallel = 3
		for worker := range min(parallel, len(prefixes)) {
			workers.Go(func() {
				for i := worker; i < len(prefixes) && ctx.Err() == nil; i += parallel {
					prefix := prefixes[i]
					usage, err := a.store.FolderUsage(ctx, bucket, prefix)
					if ctx.Err() == nil {
						a.update(func() {
							if a.folderScan == task {
								a.folderUsage[prefix] = usageResult{Usage: usage, err: err}
							}
						})
					}
				}
			})
		}
		workers.Wait()
		a.update(func() {
			if a.folderScan == task {
				a.folderScan = nil
			}
		})
	}()
}

// stopFolderUsage cancels the old page's scans and keeps its completed totals for reuse.
func (a *nativeApp) stopFolderUsage() {
	if a.folderScan != nil {
		a.folderScan.cancel()
		a.folderScan = nil
	}
}

// removeBucket asks for confirmation and uses the backend's empty-bucket deletion.
func (a *nativeApp) removeBucket(name string) {
	a.runTask("正在删除 Bucket…", func(ctx context.Context) (func(), error) {
		ok, err := a.confirm("删除空 Bucket", name+"\n仅可删除完全清空的 Bucket。")
		if !ok || err != nil {
			return nil, err
		}
		err = a.store.DeleteBucket(ctx, name)
		return func() {
			a.connection.Buckets = slices.DeleteFunc(a.connection.Buckets, func(bucket Bucket) bool { return bucket.Name == name })
			delete(a.usage, name)
			delete(a.dirty, name)
			if a.bucket == name {
				a.stopFolderUsage()
				a.folderUsage = nil
				a.bucket = ""
			}
			a.feedback("已删除 Bucket "+name+"。", false)
		}, err
	})
}

// confirm opens an owner-associated dialog with Cancel as the default action.
func (a *nativeApp) confirm(title, message string) (bool, error) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent: a.window, Type: mygo.MessageWarning, Title: title, Message: message,
		Buttons: []string{"取消", "删除"}, DefaultButton: 0, CancelButton: 0,
	})
	return result.Button == 1, err
}

// openObjectPreview reads the exact object's metadata and native preview content.
func (a *nativeApp) openObjectPreview(key string) {
	bucket, prefix := a.bucket, a.prefix
	a.runTask("正在读取对象预览…", func(ctx context.Context) (func(), error) {
		details, preview, err := a.store.Preview(ctx, bucket, key)
		if err != nil {
			if details.Key == "" {
				return nil, err
			}
			preview.note = "无法读取内容预览：" + err.Error()
		}
		return func() {
			if a.bucket != bucket || a.prefix != prefix || !a.objectsView || a.showLogin {
				return
			}
			a.focusedObject = details
			a.preview = preview
			a.previewCopied = false
			a.modal, a.modalKind = true, "preview"
		}, nil
	})
}

// copyObjectURL copies the exact object's unsigned address to the Windows clipboard.
func (a *nativeApp) copyObjectURL(key string) {
	address, err := a.store.ObjectURL(a.bucket, key)
	if err != nil {
		a.feedback(err.Error(), true)
		return
	}
	mygo.Clipboard.WriteText(address)
	if a.modal && a.modalKind == "preview" {
		a.previewCopied = true
	}
	a.feedback("已复制对象的完整路径。", false)
}

// openMonitor switches to the native cluster view and fetches a fresh snapshot.
func (a *nativeApp) openMonitor() {
	a.stopFolderUsage()
	a.showLogin, a.objectsView, a.monitorView = false, false, true
	a.refreshMonitor()
}

// refreshMonitor keeps previous values visible while checking the current endpoint.
func (a *nativeApp) refreshMonitor() {
	a.startTrafficWatch()
	if a.connection == nil || a.monitorRead != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	task := &nativeTask{cancel: cancel}
	a.monitorRead, a.monitorError = task, ""
	go func() {
		defer cancel()
		info, err := a.store.ServerMonitor(ctx)
		a.update(func() {
			if a.monitorRead != task {
				return
			}
			a.monitorRead = nil
			if err != nil {
				a.monitorError = err.Error()
				return
			}
			a.monitor, a.monitorAt = info, time.Now()
		})
	}()
}

// startTrafficWatch samples S3 counters only while the monitor page is open.
func (a *nativeApp) startTrafficWatch() {
	if a.connection == nil || !a.monitorView || a.showLogin || a.trafficWatch != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	watch := &nativeTask{cancel: cancel}
	a.trafficWatch, a.trafficError = watch, ""
	go func() {
		defer cancel()
		ticker := time.NewTicker(trafficInterval)
		defer ticker.Stop()
		var previous trafficSample
		for ctx.Err() == nil {
			sample, err := a.store.s3Traffic(ctx)
			halt := errors.Is(err, errTrafficPermission) || errors.Is(err, errTrafficUnavailable)
			a.update(func() {
				if a.trafficWatch != watch {
					return
				}
				a.trafficIn, a.trafficOut = nil, nil
				if err != nil {
					a.trafficError = err.Error()
					if halt {
						a.trafficWatch = nil
					}
					return
				}
				a.traffic, a.trafficError = sample, ""
				if previous.cluster == sample.cluster && !previous.at.IsZero() {
					seconds := sample.at.Sub(previous.at).Seconds()
					if rate, ok := trafficRate(previous.received, sample.received, seconds); ok {
						a.trafficIn = &rate
					}
					if rate, ok := trafficRate(previous.sent, sample.sent, seconds); ok {
						a.trafficOut = &rate
					}
				}
			})
			if halt {
				return
			}
			previous = sample
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// stopTrafficWatch clears session-specific counters and cancels any in-flight sample.
func (a *nativeApp) stopTrafficWatch() {
	if a.trafficWatch != nil {
		a.trafficWatch.cancel()
		a.trafficWatch = nil
	}
	a.traffic, a.trafficIn, a.trafficOut, a.trafficError = trafficSample{}, nil, nil, ""
}

// shareObject creates a temporary download link for the object in the current dialog.
func (a *nativeApp) shareObject() {
	bucket, key := a.bucket, a.focusedObject.Key
	minutes := map[string]int{"15 分钟": 15, "1 小时": 60, "24 小时": 1440}[a.shareDuration]
	a.runTask("正在生成分享链接…", func(ctx context.Context) (func(), error) {
		link, err := a.store.Share(ctx, bucket, key, minutes)
		return func() { a.shareLink = link }, err
	})
}

// removeObject confirms the exact key and refreshes both the page and capacity.
func (a *nativeApp) removeObject(key string) {
	bucket, prefix := a.bucket, a.prefix
	a.modal = false
	a.runTask("正在删除对象…", func(ctx context.Context) (func(), error) {
		ok, err := a.confirm("删除对象", key+"\n启用版本控制时，此操作会创建删除标记。")
		if !ok || err != nil {
			return nil, err
		}
		err = a.store.DeleteObject(ctx, bucket, key)
		return func() {
			a.invalidateUsage(bucket)
			a.feedback("已删除对象。", false)
			if a.bucket == bucket && a.prefix == prefix {
				a.openPrefix(prefix)
			} else if a.bucket == bucket {
				a.startFolderUsage()
			}
		}, err
	})
}

// transfer shows a native file picker and refreshes storage statistics after an upload.
func (a *nativeApp) transfer(upload bool, key string) {
	bucket, prefix := a.bucket, a.prefix
	a.modal = false
	label := "下载"
	if upload {
		label = "上传"
	}
	a.runTask("正在"+label+"…", func(ctx context.Context) (func(), error) {
		var changed bool
		var err error
		if upload {
			changed, err = a.store.Upload(ctx, a.window, bucket, prefix)
		} else {
			changed, err = a.store.Download(ctx, a.window, bucket, key)
		}
		return func() {
			if !changed {
				return
			}
			a.feedback(label+"已完成。", false)
			if upload {
				a.invalidateUsage(bucket)
				if a.bucket == bucket && a.prefix == prefix {
					a.openPrefix(prefix)
				} else if a.bucket == bucket {
					a.startFolderUsage()
				}
			}
		}, err
	})
}
