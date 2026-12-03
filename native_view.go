package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var (
	workspaceTheme = lightWorkspaceTheme()
	paper          = ui.Hex("#ffffff")
	mint           = ui.Hex("#e6f1e8")
	sidebarPaper   = ui.Hex("#f2f7f3")
)

// lightWorkspaceTheme preserves the green identity on a light Windows workspace.
func lightWorkspaceTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Background = ui.Hex("#f6f8f6")
	t.Surface = ui.Hex("#f9fbf9")
	t.SurfaceHover = ui.Hex("#eaf2ec")
	t.SurfacePressed = ui.Hex("#dfece2")
	t.Border = ui.Hex("#d3dfd5")
	t.Text = ui.Hex("#18352b")
	t.TextMuted = ui.Hex("#496256")
	t.Accent = ui.Hex("#23664e")
	t.AccentHover = ui.Hex("#1b553f")
	t.AccentPressed = ui.Hex("#164431")
	t.InactiveAccent = t.Accent
	t.Focus = t.Accent
	t.Selection = ui.Hex("#c3e1ca")
	t.Danger = ui.Hex("#9b302a")
	t.FontSize = 14
	return t
}

// view composes the same workspace into a native MyGo window.
func (a *nativeApp) view(c *ui.Context) {
	c.SetTheme(workspaceTheme)
	if a.connection != nil && !a.showLogin && c.Shortcut(0, ui.KeyF5) {
		if a.monitorView {
			a.refreshMonitor()
		} else if a.objectsView {
			a.refreshObjects()
		} else {
			a.refreshBuckets()
		}
	}
	ui.Row(c).Fill().AlignItems(ui.Stretch).Background(workspaceTheme.Background).Children(func() {
		a.sidebar(c)
		ui.Column(c).Grow(1).MinWidth(0).HeightPercent(100).Children(func() {
			a.topbar(c)
			ui.Column(c).Grow(1).MinHeight(0).Padding(24).Gap(14).Children(func() {
				a.feedbackView(c)
				switch {
				case a.connection == nil || a.showLogin:
					a.loginView(c)
				case a.monitorView:
					a.monitorPanel(c)
				case a.objectsView:
					a.objects(c)
				default:
					a.overview(c)
				}
			})
		})
	})
	a.popup(c)
}

// sidebar provides navigation and an at-a-glance connection status.
func (a *nativeApp) sidebar(c *ui.Context) {
	ui.Column(c).Width(190).HeightPercent(100).Shrink(0).Padding(20, 14).Gap(9).
		Background(sidebarPaper).BorderWidth(0, 1, 0, 0).BorderColor(workspaceTheme.Border).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Padding(4, 3, 17).Children(func() {
			ui.Image(c, a.logo).Size(40, 40)
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "MC GUI").FontSize(20).Bold()
				ui.Text(c, "MinIO 对象存储").FontSize(11).TextColor(workspaceTheme.TextMuted)
			})
		})
		ui.Text(c, "工作区").FontSize(12).TextColor(workspaceTheme.TextMuted).Padding(0, 5)
		connected := a.connection != nil
		busy := a.loginBusy != ""
		overview := ui.Button(c.Key("overview-nav"), "存储总览").Height(39).Justify(ui.Start).Disabled(!connected || busy)
		if connected && !a.objectsView && !a.monitorView && !a.showLogin {
			overview.Background(mint)
		}
		overview.OnClick(func() {
			a.stopTrafficWatch()
			a.stopFolderUsage()
			a.objectsView, a.showLogin, a.monitorView = false, false, false
		})
		objects := ui.Button(c.Key("objects-nav"), "对象浏览").Height(39).Justify(ui.Start).Disabled(!connected || busy)
		if a.objectsView && !a.showLogin {
			objects.Background(mint)
		}
		objects.OnClick(func() {
			a.stopTrafficWatch()
			a.objectsView, a.showLogin, a.monitorView = true, false, false
			if a.bucket == "" && len(a.connection.Buckets) != 0 {
				a.openBucket(a.connection.Buckets[0].Name)
			} else {
				a.startFolderUsage()
			}
		})
		monitor := ui.Button(c.Key("monitor-nav"), "服务端监控").Height(39).Justify(ui.Start).Disabled(!connected || busy)
		if connected && a.monitorView && !a.showLogin {
			monitor.Background(mint)
		}
		monitor.OnClick(a.openMonitor)
		if connected {
			ui.Button(c.Key("connection-nav"), "当前连接").Height(39).Justify(ui.Start).Disabled(busy).
				OnClick(func() { a.modalKind, a.modal = "connection", true })
		}
		ui.Text(c, "已保存连接").FontSize(12).TextColor(workspaceTheme.TextMuted).Padding(11, 5, 0)
		ui.Button(c.Key("new-connection"), "＋ 新建连接").Height(36).Justify(ui.Start).
			Disabled(busy || a.task != nil).OnClick(func() { a.editConnection("") })
		ui.Scroll(c.Key("saved-connections")).Grow(1).MinHeight(36).Children(func() {
			ui.Column(c).WidthPercent(100).Gap(4).Padding(2, 2).Children(func() {
				for _, entry := range a.profiles.Entries {
					item := ui.Button(c.Key(entry.ID), entry.Name).Height(35).Justify(ui.Start).
						Ellipsis("…").Tooltip(entry.Login.Endpoint).Disabled(busy || a.task != nil)
					if (a.showLogin && a.formID == entry.ID) || (!a.showLogin && a.connectedID == entry.ID) {
						item.Background(mint)
					}
					item.OnClick(func() { a.editConnection(entry.ID) })
				}
			})
		})
		ui.Column(c).Background(paper).Border(1, workspaceTheme.Border).Radius(10).Padding(12).Gap(5).Children(func() {
			label, endpoint := "未连接", "等待连接 MinIO"
			if connected {
				label, endpoint = "已连接", a.connection.Endpoint
			} else if a.loginBusy != "" {
				label, endpoint = "连接中", a.form.Endpoint
			}
			ui.Text(c, label).Bold().TextColor(workspaceTheme.Accent)
			ui.Text(c, endpoint).FontSize(11).Ellipsis("…").Tooltip(endpoint).TextColor(workspaceTheme.TextMuted)
		})
	})
}

// topbar keeps the current workspace name and disconnect action visible.
func (a *nativeApp) topbar(c *ui.Context) {
	ui.Row(c).Height(54).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 24).
		Background(paper).BorderWidth(0, 0, 1, 0).BorderColor(workspaceTheme.Border).Children(func() {
		title := "连接服务器"
		if a.connection != nil && !a.showLogin {
			title = "存储总览"
			if a.monitorView {
				title = "服务端监控"
			} else if a.objectsView {
				title = "对象浏览"
			}
		}
		if a.showLogin && a.connection != nil {
			title = "连接管理"
		}
		ui.Text(c, "工作区  /  "+title).FontSize(13).Bold()
		if a.connection != nil {
			ui.Button(c.Key("disconnect"), "断开连接").Disabled(a.task != nil || a.loginBusy != "").OnClick(a.disconnect)
		}
	})
}

// feedbackView displays transfer progress and errors above the active screen.
func (a *nativeApp) feedbackView(c *ui.Context) {
	if a.task == nil && a.notice == "" {
		return
	}
	background, color, message := mint, workspaceTheme.Text, a.notice
	if a.failed {
		background, color = ui.Hex("#fceeea"), workspaceTheme.Danger
	}
	if a.task != nil {
		message = a.task.label
	}
	ui.Row(c).Padding(8, 12).Gap(12).AlignItems(ui.Center).Radius(8).Background(background).Children(func() {
		ui.Text(c, message).Grow(1).TextColor(color)
		if a.task != nil {
			ui.Button(c.Key("cancel-task"), "取消").OnClick(a.task.cancel)
		} else {
			ui.Button(c.Key("close-notice"), "关闭").OnClick(func() { a.feedback("", false) })
		}
	})
}

// loginView uses native text fields and an explicit opt-in to encrypted auto-connect.
func (a *nativeApp) loginView(c *ui.Context) {
	busy := a.loginBusy != "" || a.task != nil
	_, saved := a.profiles.find(a.formID)
	ui.Scroll(c.Key("login-scroll")).Grow(1).Children(func() {
		ui.Column(c).WidthPercent(100).AlignItems(ui.Center).Padding(22, 0, 14).Children(func() {
			ui.Column(c).Width(500).Padding(26).Gap(14).Background(paper).
				Border(1, workspaceTheme.Border).Radius(13).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Image(c, a.logo).Size(45, 45)
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						title := "连接到 MinIO"
						if saved {
							title = "编辑连接"
						}
						ui.Text(c, title).FontSize(26).Bold()
						ui.Text(c, "输入 S3 API 地址和访问密钥。").TextColor(workspaceTheme.TextMuted)
					})
				})
				credentialField(c.Key("profile-name"), "连接名称（可选）", "例如 生产环境", &a.formName, busy)
				credentialField(c.Key("endpoint"), "S3 API 地址", "https://minio.example.com:9000", &a.form.Endpoint, busy)
				credentialField(c.Key("access"), "Access Key", "输入 Access Key", &a.form.Access, busy)
				ui.Column(c).Gap(5).Children(func() {
					ui.Text(c, "Secret Key").FontSize(13).Bold()
					ui.Row(c).AlignItems(ui.Center).Gap(9).Children(func() {
						input := ui.TextInput(c.Key("secret"), &a.form.Secret).Label("Secret Key").
							Placeholder("输入 Secret Key").Grow(1).Height(38).Disabled(busy)
						if !a.showSecret {
							input.Password()
						}
						input.OnSubmit(func() { a.connect(false) })
						label := "显示"
						if a.showSecret {
							label = "隐藏"
						}
						ui.Button(c.Key("show-secret"), label).Height(38).Disabled(busy).
							OnClick(func() { a.showSecret = !a.showSecret })
					})
				})
				credentialField(c.Key("scoped"), "指定 Bucket（可选）", "使用仅有此 Bucket 权限的账号时填写", &a.form.Bucket, busy)
				ui.Checkbox(c.Key("remember"), &a.remember, "记住登录并自动连接").Disabled(busy || a.profile == "")
				ui.Text(c, "使用当前 Windows 账户加密保存连接信息。").FontSize(12).TextColor(workspaceTheme.TextMuted)
				label := "连接服务器"
				if a.loginBusy != "" {
					label = a.loginBusy
				}
				ui.PrimaryButton(c.Key("connect"), label).Height(40).Disabled(busy).OnClick(func() { a.connect(false) })
				if saved && !busy {
					ui.Button(c.Key("forget"), "移除此连接").OnClick(func() { a.forget(a.formID) })
				}
			})
		})
	})
}

// credentialField renders a visibly and accessibly labeled native input.
func credentialField(c *ui.Context, title, placeholder string, value *string, disabled bool) {
	ui.Column(c).Gap(5).Children(func() {
		ui.Text(c, title).FontSize(13).Bold()
		ui.TextInput(c, value).Label(title).Placeholder(placeholder).Height(38).Disabled(disabled)
	})
}

// overview renders capacity cards and the sortable native Bucket table.
func (a *nativeApp) overview(c *ui.Context) {
	measured := 0
	failed := 0
	for _, item := range a.usage {
		if item.err == nil {
			measured++
		} else {
			failed++
		}
	}
	total := len(a.connection.Buckets)
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
		ui.Column(c).Gap(4).Grow(1).Children(func() {
			ui.Text(c, "存储总览").FontSize(29).Bold()
			ui.Text(c, "连接后自动读取所有可见 Bucket 的大小和对象数量。").FontSize(13).TextColor(workspaceTheme.TextMuted)
		})
		ui.Button(c.Key("refresh-buckets"), "刷新列表").Disabled(a.task != nil).OnClick(a.refreshBuckets)
		label := "继续统计"
		switch {
		case a.scan != nil:
			label = "停止统计"
		case measured == total:
			label = "重新扫描"
		case measured+failed == total:
			label = "重试统计"
		}
		ui.PrimaryButton(c.Key("toggle-usage"), label).Disabled(total == 0).OnClick(a.toggleUsage)
	})
	a.capacityCards(c, measured, failed, total)
	ui.Column(c).Grow(1).MinHeight(0).Background(paper).Border(1, workspaceTheme.Border).Radius(10).Children(func() {
		ui.Row(c).Padding(10, 13).AlignItems(ui.Center).Gap(9).Children(func() {
			ui.Text(c, "Bucket 列表").FontSize(16).Bold().Grow(1)
			ui.TextInput(c.Key("bucket-filter"), &a.bucketQuery).Width(160).Label("筛选 Bucket").Placeholder("筛选 Bucket")
			if !a.connection.Limited {
				ui.Button(c.Key("new-bucket"), "新建 Bucket").Disabled(a.task != nil).OnClick(a.openNewBucket)
			}
		})
		a.renderBuckets(c)
		ui.Text(c, "双击一行或选中后按 Enter 可进入 Bucket。服务端统计可能有延迟，逐桶扫描按当前对象版本统计。").FontSize(11).
			TextColor(workspaceTheme.TextMuted).Padding(8, 13)
	})
}

// capacityCards summarizes all known values and shows the largest buckets.
func (a *nativeApp) capacityCards(c *ui.Context, measured, failed, count int) {
	var size, objects int64
	fromServer := 0
	var ranked []string
	for name, item := range a.usage {
		if item.err == nil {
			size += item.Size
			objects += item.Objects
			if item.server {
				fromServer++
			}
			if item.Size > 0 {
				ranked = append(ranked, name)
			}
		}
	}
	slices.SortFunc(ranked, func(aName, bName string) int {
		return cmp.Or(cmp.Compare(a.usage[bName].Size, a.usage[aName].Size), strings.Compare(aName, bName))
	})
	progress := fmt.Sprintf("已统计 %d / %d 个 Bucket", measured, count)
	if a.scan != nil && a.scan.reading {
		progress += " · 读取服务端统计"
	} else if fromServer > 0 {
		progress += fmt.Sprintf(" · %d 个来自服务端", fromServer)
	}
	if failed > 0 {
		progress += fmt.Sprintf(" · %d 个失败", failed)
	}
	shownSize, shownObjects := "—", "—"
	if measured > 0 {
		shownSize, shownObjects = formatBytes(size), fmt.Sprint(objects)
	}
	ui.Row(c).Height(144).Shrink(0).AlignItems(ui.Stretch).Gap(12).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Background(mint).Border(1, workspaceTheme.Border).
			Radius(10).Padding(14, 17).Gap(4).Children(func() {
			ui.Text(c, "已统计的对象大小").Bold().FontSize(13).TextColor(workspaceTheme.Accent)
			ui.Text(c, shownSize).FontSize(32).Bold()
			ui.Text(c, progress).FontSize(12).Ellipsis("…").Tooltip(progress)
			ui.Textf(c, "可见 Bucket  %d    ·    已统计对象  %s", count, shownObjects).
				FontSize(13).TextColor(workspaceTheme.TextMuted)
		})
		ui.Column(c).Grow(1).MinWidth(0).Background(paper).Border(1, workspaceTheme.Border).Radius(10).
			Padding(14, 17).Gap(8).Children(func() {
			ui.Text(c, "存储分布").FontSize(15).Bold()
			if len(ranked) == 0 {
				label := "暂无可显示的非空 Bucket"
				if a.scan != nil {
					label = "正在获取 Bucket 用量…"
				}
				ui.Text(c, label).FontSize(13).TextColor(workspaceTheme.TextMuted)
				return
			}
			for _, name := range ranked[:min(3, len(ranked))] {
				ui.Row(c.Key(name)).Gap(7).AlignItems(ui.Center).Children(func() {
					ui.Text(c, name).WidthPercent(34).Ellipsis("…").Tooltip(name).FontSize(11)
					ui.Progress(c, float64(a.usage[name].Size)/float64(size)).Grow(1).Height(6)
					ui.Text(c, formatBytes(a.usage[name].Size)).Width(66).TextAlign(ui.End).FontSize(11)
				})
			}
		})
	})
}

// compareBuckets compares numeric size and counts, with missing values last in either direction.
func (a *nativeApp) compareBuckets(left, right Bucket) int {
	byName := strings.Compare(left.Name, right.Name)
	first, second := a.usage[left.Name], a.usage[right.Name]
	var compared int
	switch a.sort.Column {
	case "size", "objects":
		_, firstKnown := a.usage[left.Name]
		_, secondKnown := a.usage[right.Name]
		firstKnown, secondKnown = firstKnown && first.err == nil, secondKnown && second.err == nil
		if !firstKnown || !secondKnown {
			if firstKnown {
				return -1
			}
			if secondKnown {
				return 1
			}
			return byName
		}
		compared = cmp.Compare(first.Size, second.Size)
		if a.sort.Column == "objects" {
			compared = cmp.Compare(first.Objects, second.Objects)
		}
	case "created":
		if left.Created == "" && right.Created != "" {
			return 1
		}
		if right.Created == "" && left.Created != "" {
			return -1
		}
		start, _ := time.Parse(time.RFC3339, left.Created)
		end, _ := time.Parse(time.RFC3339, right.Created)
		compared = start.Compare(end)
	default:
		compared = byName
	}
	if a.sort.Descending {
		compared = -compared
	}
	return cmp.Or(compared, byName)
}

// renderBuckets connects the native table's header sort to the live capacity results.
func (a *nativeApp) renderBuckets(c *ui.Context) {
	query := strings.ToLower(strings.TrimSpace(a.bucketQuery))
	var rows []Bucket
	for _, bucket := range a.connection.Buckets {
		if strings.Contains(strings.ToLower(bucket.Name), query) {
			rows = append(rows, bucket)
		}
	}
	slices.SortFunc(rows, a.compareBuckets)
	if len(rows) == 0 {
		emptyTable(c, "没有符合条件的 Bucket。")
		return
	}
	columns := []ui.TableColumn{
		{Title: "名称", ID: "name", Sortable: true, MinWidth: 140},
		{Title: "对象大小", ID: "size", Sortable: true, Width: 116},
		{Title: "对象数", ID: "objects", Sortable: true, Width: 76},
		{Title: "创建时间", ID: "created", Sortable: true, Width: 148},
		{Title: "操作", ID: "actions", Fixed: true, Width: 176},
	}
	a.bucketTable.Sort = &a.sort
	if a.bucketTable.Selected == nil {
		a.bucketRow = -1
		a.bucketTable.Selected = &a.bucketRow
	}
	a.bucketTable.KeepOffset = true
	a.bucketTable.RowHeight = 36
	a.bucketTable.Key = func(row int) any { return rows[row].Name }
	table := ui.Table(c.Key("bucket-table"), &a.bucketTable, columns, len(rows), func(row, col int) {
		bucket := rows[row]
		stats, known := a.usage[bucket.Name]
		switch col {
		case 0:
			ui.Text(c, bucket.Name).SingleLine().Ellipsis("…").Tooltip("双击打开 " + bucket.Name)
		case 1:
			a.bucketSize(c, bucket.Name, stats, known)
		case 2:
			label := "—"
			if known && stats.err == nil {
				label = fmt.Sprint(stats.Objects)
			}
			ui.Text(c, label)
		case 3:
			ui.Text(c, displayDate(bucket.Created)).FontSize(12)
		case 4:
			ui.Row(c).Gap(10).Children(func() {
				tableAction(c.Key("manage"), "管理", "复制、移动、策略和生命周期", workspaceTheme.Accent).
					Disabled(a.task != nil).OnClick(func() { a.openBucketTools(bucket.Name) })
				if a.scan != nil && a.scan.target == bucket.Name {
					ui.Text(c, "扫描中…").FontSize(12).TextColor(workspaceTheme.TextMuted)
				} else {
					tableAction(c.Key("scan"), "更新用量", "扫描此 Bucket 的当前对象版本，更新大小与对象数", workspaceTheme.Accent).
						Disabled(a.scan != nil).OnClick(func() { a.updateBucketUsage(bucket.Name) })
				}
				if !a.connection.Limited {
					tableAction(c.Key("delete"), "删除", "删除空 Bucket", workspaceTheme.TextMuted).
						Disabled(a.task != nil).OnClick(func() { a.removeBucket(bucket.Name) })
				}
			})
		}
	}).Grow(1).MinHeight(60)
	if table.Submitted() && a.bucketRow >= 0 && a.bucketRow < len(rows) {
		a.openBucket(rows[a.bucketRow].Name)
	}
}

// tableAction keeps table rows flat while preserving pointer and keyboard activation.
func tableAction(c *ui.Context, label, tip string, color ui.Color) ui.Element {
	b := tableActionButton(c, label, tip)
	b.Children(func() { ui.Text(c, label).SingleLine().Ellipsis("…").MinWidth(0).TextColor(color).FontSize(13) })
	return b
}

// tableActionButton gives text and icon actions the same click area and focus behavior.
func tableActionButton(c *ui.Context, label, tip string) ui.Element {
	b := ui.ButtonBase(c).Role(ui.RoleButton).Label(label).Height(27).Radius(4).
		Padding(0, 2).Justify(ui.Start).MaxWidthPercent(100).Shrink(1).Cursor(ui.CursorPointer).Tooltip(tip)
	if b.Hovered() {
		b.Background(workspaceTheme.SurfaceHover)
	}
	return b
}

// bucketSize displays the measurement source or an actionable scan error.
func (a *nativeApp) bucketSize(c *ui.Context, name string, stats usageResult, known bool) {
	if known && stats.err == nil {
		source := "当前对象版本的扫描结果"
		if stats.server {
			source = "MinIO 服务端统计，可能有延迟"
		}
		ui.Text(c, formatBytes(stats.Size)).Tooltip(source)
		return
	}
	if known && stats.err != nil {
		tableAction(c, "统计失败", stats.err.Error(), workspaceTheme.Danger).
			OnClick(func() { a.feedback(name+" · "+stats.err.Error(), true) })
		return
	}
	label := "未统计"
	if a.scan != nil && a.scan.names[name] {
		label = "统计中…"
		if a.scan.reading {
			label = "读取中…"
		}
	}
	ui.Text(c, label).TextColor(workspaceTheme.TextMuted)
}

// emptyTable fills the list area with a readable loading or empty message.
func emptyTable(c *ui.Context, message string) {
	ui.Column(c).Grow(1).Padding(16).Center().Children(func() {
		ui.Text(c, message).TextColor(workspaceTheme.TextMuted).TextAlign(ui.Center)
	})
}

// displayDate uses the Windows time zone for service timestamps.
func displayDate(value string) string {
	if date, err := time.Parse(time.RFC3339, value); err == nil {
		return date.Local().Format("2006-01-02 15:04")
	}
	return "—"
}

// formatBytes formats a logical object size in binary storage units.
func formatBytes(size int64) string {
	value, unit := float64(size), 0
	units := [...]string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	number := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", value), "0"), ".")
	return number + " " + units[unit]
}

// objects shows navigable prefixes, transfers and the paginated object table.
func (a *nativeApp) objects(c *ui.Context) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "对象浏览").FontSize(29).Bold()
			ui.Text(c, "点击目录打开，点击文件预览内容。").FontSize(13).TextColor(workspaceTheme.TextMuted)
		})
		ui.Button(c.Key("refresh-objects"), "刷新").Disabled(a.bucket == "" || a.listing != nil).OnClick(a.refreshObjects)
		ui.Button(c.Key("manage-object-bucket"), "管理 Bucket").Disabled(a.bucket == "" || a.task != nil).
			OnClick(func() { a.openBucketTools(a.bucket) })
		ui.PrimaryButton(c.Key("upload"), "上传文件").Disabled(a.bucket == "" || a.task != nil).
			OnClick(func() { a.transfer(true, "") })
	})
	ui.Column(c).Grow(1).MinHeight(0).Background(paper).Border(1, workspaceTheme.Border).Radius(10).Children(func() {
		if a.bucket == "" {
			emptyTable(c, "请先从存储总览选择 Bucket。")
			return
		}
		a.objectPath(c)
		if slices.ContainsFunc(a.page.Items, func(item Object) bool { return item.Folder }) {
			ui.Text(c, "目录大小和对象数包含所有子目录。").FontSize(12).TextColor(workspaceTheme.TextMuted).Padding(0, 13, 8)
		}
		a.renderObjects(c)
		ui.Row(c).Padding(9, 13).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "第 %d 页 · %d 项", len(a.cursors), len(a.page.Items)).Grow(1).FontSize(12).TextColor(workspaceTheme.TextMuted)
			ui.Button(c.Key("prev-page"), "上一页").Disabled(a.listing != nil || len(a.cursors) < 2).OnClick(func() {
				a.cursors = a.cursors[:len(a.cursors)-1]
				a.loadObjects()
			})
			ui.Button(c.Key("next-page"), "下一页").Disabled(a.listing != nil || a.page.Next == "").OnClick(func() {
				a.cursors = append(a.cursors, a.page.Next)
				a.loadObjects()
			})
		})
	})
}

// objectPath renders the bucket switcher and parent/root navigation for the current prefix.
func (a *nativeApp) objectPath(c *ui.Context) {
	names := a.bucketNames()
	slices.Sort(names)
	ui.Row(c).Padding(10, 13).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Combobox(c.Key("bucket-select"), &a.bucket, names).Width(230).Label("搜索并切换 Bucket").
			Tooltip("输入 Bucket 名称的一部分来筛选").OnChange(func() { a.openBucket(a.bucket) })
		ui.Button(c.Key("root"), "根目录").Disabled(a.prefix == "").OnClick(func() { a.openPrefix("") })
		ui.Button(c.Key("parent"), "上一级").Disabled(a.prefix == "").OnClick(func() {
			value := strings.TrimSuffix(a.prefix, "/")
			a.openPrefix(value[:strings.LastIndex(value, "/")+1])
		})
		ui.Text(c, "/"+a.prefix).Grow(1).MinWidth(0).Ellipsis("…").Tooltip("/" + a.prefix)
	})
}

// renderObjects opens directories and keeps actions bound to the exact object keys.
func (a *nativeApp) renderObjects(c *ui.Context) {
	if len(a.page.Items) == 0 {
		label := "此目录下没有对象。"
		if a.listing != nil {
			label = "正在读取对象…"
		} else if a.objectError != "" {
			label = a.objectError
		}
		emptyTable(c, label)
		return
	}
	page := a.page.Items
	columns := []ui.TableColumn{
		{Title: "名称", ID: "name", MinWidth: 125},
		{Title: "类型", ID: "type", Width: 70},
		{Title: "大小", ID: "size", Width: 96},
		{Title: "对象数", ID: "objects", Width: 84},
		{Title: "修改时间", ID: "modified", Width: 138},
		{Title: "操作", ID: "actions", Fixed: true, Width: 198},
	}
	a.objectTable.RowHeight = 36
	a.objectTable.Key = func(row int) any { return page[row].Key }
	ui.Table(c.Key("object-table"), &a.objectTable, columns, len(page), func(row, col int) {
		item := page[row]
		switch col {
		case 0:
			name := strings.TrimPrefix(item.Key, a.prefix)
			if item.Folder {
				name = strings.TrimSuffix(name, "/")
			}
			if name == "" {
				name = "/"
			}
			format := item.format()
			button := tableActionButton(c, name, item.Key).Gap(7).Disabled(a.task != nil && !item.Folder)
			button.Children(func() {
				ui.Icon(c, format.icon).Size(18, 18).Shrink(0).TextColor(format.color)
				ui.Text(c, name).SingleLine().Ellipsis("…").MinWidth(0).TextColor(workspaceTheme.Accent).FontSize(13)
			})
			button.OnClick(func() {
				if item.Folder {
					a.openPrefix(item.Key)
				} else {
					a.openObjectPreview(item.Key)
				}
			})
		case 1:
			format := item.format()
			ui.Text(c, format.label).FontSize(12).TextColor(format.color)
		case 2, 3:
			a.renderObjectUsage(c, item, col == 3)
		case 4:
			ui.Text(c, displayDate(item.Modified)).FontSize(12)
		case 5:
			ui.Row(c).Gap(9).Children(func() {
				if item.Folder {
					tableAction(c.Key("open-folder"), "打开", "进入此目录", workspaceTheme.Accent).
						OnClick(func() { a.openPrefix(item.Key) })
					return
				}
				tableAction(c.Key("preview-object"), "预览", "预览文件内容", workspaceTheme.Accent).
					Disabled(a.task != nil).OnClick(func() { a.openObjectPreview(item.Key) })
				tableAction(c.Key("download-object"), "下载", "保存对象到本机", workspaceTheme.Accent).
					Disabled(a.task != nil).OnClick(func() { a.transfer(false, item.Key) })
				tableAction(c.Key("copy-object"), "复制路径", "复制对象的完整 URL", workspaceTheme.Accent).
					OnClick(func() { a.copyObjectURL(item.Key) })
				tableAction(c.Key("remove-object"), "删除", "删除对象", workspaceTheme.TextMuted).
					Disabled(a.task != nil).OnClick(func() { a.removeObject(item.Key) })
			})
		}
	}).Grow(1).MinHeight(60)
}

// renderObjectUsage keeps pending or failed totals distinct from a measured zero.
func (a *nativeApp) renderObjectUsage(c *ui.Context, item Object, count bool) {
	if !item.Folder {
		label := "—"
		if !count {
			label = formatBytes(item.Size)
		}
		ui.Text(c, label)
		return
	}
	result, found := a.folderUsage[item.Key]
	switch {
	case !found && a.folderScan != nil:
		ui.Text(c, "统计中…").FontSize(12).TextColor(workspaceTheme.TextMuted)
	case !found:
		ui.Text(c, "待统计").FontSize(12).TextColor(workspaceTheme.TextMuted)
	case result.err != nil:
		ui.Text(c, "统计失败").FontSize(12).TextColor(workspaceTheme.Danger).Tooltip(result.err.Error())
	case count:
		ui.Textf(c, "%d", result.Objects)
	default:
		ui.Text(c, formatBytes(result.Size))
	}
}

// popup renders native forms for creating buckets, viewing objects, and sharing links.
func (a *nativeApp) popup(c *ui.Context) {
	if !a.modal || a.modalKind != "preview" {
		a.preview = objectPreview{}
	}
	ui.Modal(c.Key("workspace-dialog"), &a.modal, func() {
		width := float32(444)
		if a.modalKind == "preview" || a.modalKind == "bucket-policy" || a.modalKind == "bucket-lifecycle" {
			width = 680
		}
		if a.modalKind == "new" || a.modalKind == "bucket-rule" {
			width = 542
		}
		ui.Column(c).Width(width).Gap(12).Children(func() {
			switch a.modalKind {
			case "new":
				a.newBucketPopup(c)
			case "connection":
				ui.Text(c, "当前连接").Bold().FontSize(20)
				ui.Text(c, a.connection.Endpoint).Tooltip(a.connection.Endpoint).Ellipsis("…")
				if a.connection.Limited {
					ui.Textf(c, "访问范围  %s", a.connection.Buckets[0].Name).Ellipsis("…")
				}
				if entry, exists := a.profiles.find(a.connectedID); exists {
					ui.Text(c, entry.Name).Ellipsis("…").TextColor(workspaceTheme.TextMuted)
					ui.Button(c.Key("forget-profile"), "移除保存的连接").OnClick(func() { a.forget(a.connectedID) })
				}
				a.closeDialog(c)
			case "preview":
				a.previewPopup(c)
			case "share":
				a.sharePopup(c)
			case "bucket-tools":
				a.bucketToolsPopup(c)
			case "bucket-transfer":
				a.bucketTransferPopup(c)
			case "bucket-transfer-result":
				a.bucketTransferResultPopup(c)
			case "bucket-policy":
				a.bucketPolicyPopup(c)
			case "bucket-lifecycle":
				a.bucketLifecyclePopup(c)
			case "bucket-rule":
				a.bucketRulePopup(c)
			}
			if a.failed {
				ui.Text(c, a.notice).TextColor(workspaceTheme.Danger)
			}
		})
	})
}

// closeDialog renders the close action for the active native modal.
func (a *nativeApp) closeDialog(c *ui.Context) {
	ui.Button(c.Key("close-dialog"), "关闭").OnClick(func() { a.modal = false })
}

// previewPopup shows images or selectable text with the object's key and metadata.
func (a *nativeApp) previewPopup(c *ui.Context) {
	item := a.focusedObject
	format := item.format()
	ui.Text(c, "对象预览").Bold().FontSize(20)
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Icon(c, format.icon).Size(23, 23).Shrink(0).TextColor(format.color)
		ui.Text(c, item.Key).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(item.Key).Bold()
		ui.Text(c, format.label).Shrink(0).FontSize(13).Bold().TextColor(format.color)
	})
	metadata := "大小 " + formatBytes(item.Size) + "  ·  " + displayDate(item.Modified)
	if item.Type != "" {
		metadata += "  ·  " + item.Type
	}
	ui.Text(c, metadata).FontSize(12).TextColor(workspaceTheme.TextMuted).Ellipsis("…").Tooltip(metadata)
	switch {
	case a.preview.image != nil:
		ui.Column(c).Height(306).Center().Background(paper).Border(1, workspaceTheme.Border).Radius(8).
			Padding(10).Children(func() { ui.Image(c, a.preview.image).Fill() })
	case a.preview.text != "":
		ui.TextArea(c.Key("preview-text"), &a.preview.text).Height(292).ReadOnly(true).
			Label("文件内容").Font("Cascadia Mono").FontSize(13)
	}
	if a.preview.note != "" {
		ui.Column(c).Padding(10, 12).Radius(7).Background(mint).Children(func() {
			ui.Text(c, a.preview.note).TextColor(workspaceTheme.TextMuted)
		})
	}
	if item.ETag != "" {
		ui.Text(c, "ETag  "+item.ETag).FontSize(11).TextColor(workspaceTheme.TextMuted).Ellipsis("…").Tooltip(item.ETag)
	}
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		a.closeDialog(c)
		copyLabel := "复制完整路径"
		if a.previewCopied {
			copyLabel = "已复制"
		}
		ui.Button(c.Key("copy-url"), copyLabel).OnClick(func() { a.copyObjectURL(item.Key) })
		ui.Button(c.Key("share-dialog"), "创建分享链接").OnClick(func() {
			a.modalKind, a.shareDuration, a.shareLink = "share", "15 分钟", ""
		})
		ui.PrimaryButton(c.Key("download-dialog"), "下载").Disabled(a.task != nil).OnClick(func() { a.transfer(false, item.Key) })
	})
}

// sharePopup lets the user select an expiry and explicitly copy the generated URL.
func (a *nativeApp) sharePopup(c *ui.Context) {
	ui.Text(c, "创建分享链接").Bold().FontSize(20)
	ui.Text(c, a.focusedObject.Key).Tooltip(a.focusedObject.Key).Ellipsis("…")
	ui.Select(c.Key("duration"), &a.shareDuration, []string{"15 分钟", "1 小时", "24 小时"}).Label("链接有效期")
	if a.shareLink != "" {
		ui.TextInput(c.Key("share-link"), &a.shareLink).Label("分享链接").ReadOnly(true)
	}
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		a.closeDialog(c)
		if a.shareLink != "" {
			ui.Button(c.Key("copy-link"), "复制链接").OnClick(func() {
				mygo.Clipboard.WriteText(a.shareLink)
				a.modal = false
				a.feedback("分享链接已复制。", false)
			})
		}
		ui.PrimaryButton(c.Key("generate-link"), "生成链接").Disabled(a.task != nil).OnClick(a.shareObject)
	})
}
