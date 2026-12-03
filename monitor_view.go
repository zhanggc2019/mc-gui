package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

// monitorPanel renders the last known cluster snapshot and exposes a manual refresh.
func (a *nativeApp) monitorPanel(c *ui.Context) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "服务端监控").FontSize(29).Bold()
			subtitle := "查看集群容量、节点、磁盘和网络状态。"
			if !a.monitorAt.IsZero() {
				subtitle = "最近刷新  " + a.monitorAt.Format("2006-01-02 15:04:05")
			}
			ui.Text(c, subtitle).FontSize(13).TextColor(workspaceTheme.TextMuted)
		})
		label := "刷新监控"
		if a.monitorRead != nil {
			label = "正在刷新…"
		}
		ui.PrimaryButton(c.Key("refresh-monitor"), label).Disabled(a.monitorRead != nil).OnClick(a.refreshMonitor)
	})
	if a.monitorError != "" {
		ui.Column(c).Padding(11, 13).Radius(8).Background(ui.Hex("#fceeea")).Children(func() {
			ui.Text(c, a.monitorError).TextColor(workspaceTheme.Danger)
			if !a.monitorAt.IsZero() {
				ui.Text(c, "下方显示上次成功获取的数据。").FontSize(12).TextColor(workspaceTheme.TextMuted)
			}
		})
	}
	if a.monitorAt.IsZero() {
		a.trafficPanel(c)
		label := "点击「刷新监控」获取集群状态。"
		if a.monitorRead != nil {
			label = "正在读取集群状态…"
		}
		emptyTable(c, label)
		return
	}
	info := a.monitor
	nodes, disks, healing := summarizeMonitor(info)
	ui.Row(c).Height(93).Shrink(0).AlignItems(ui.Stretch).Gap(10).Children(func() {
		monitorCard(c.Key("buckets"), "Bucket", measureLabel(info.Buckets, false), "服务端汇总")
		monitorCard(c.Key("objects"), "对象数", measureLabel(info.Objects, false), "服务端汇总")
		monitorCard(c.Key("usage"), "报告用量", measureLabel(info.Usage, true), "MinIO 统计")
	})
	ui.Row(c).Height(89).Shrink(0).AlignItems(ui.Stretch).Gap(10).Children(func() {
		mode, _ := monitorStateLabel(info.Mode)
		monitorCard(c.Key("server-state"), "节点", stateTotals(nodes), "集群状态  "+mode)
		monitorCard(c.Key("drive-state"), "磁盘", stateTotals(disks), fmt.Sprintf("%d 块磁盘正在修复", healing))
		parity := "标准校验  " + intLabel(info.Backend.StandardParity) + "   低冗余校验  " + intLabel(info.Backend.ReducedParity)
		monitorCard(c.Key("backend"), "存储后端", cmpText(info.Backend.Type), parity)
	})
	a.trafficPanel(c)
	ui.Column(c).Grow(1).MinHeight(0).Background(paper).Border(1, workspaceTheme.Border).Radius(10).Children(func() {
		ui.Textf(c, "服务端节点  ·  %d", len(info.Nodes)).FontSize(16).Bold().Padding(12, 13)
		a.renderMonitorNodes(c, info.Nodes)
	})
}

// trafficPanel shows both S3 directions and labels a node-only source explicitly.
func (a *nativeApp) trafficPanel(c *ui.Context) {
	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "S3 流量").FontSize(15).Bold()
			scope := fmt.Sprintf("每 %d 秒采样", int(trafficInterval.Seconds()))
			if !a.traffic.at.IsZero() {
				if a.traffic.cluster {
					scope = "集群汇总 · " + scope
				} else {
					scope = "当前响应节点 · " + scope
				}
			}
			ui.Text(c, scope).FontSize(11).TextColor(workspaceTheme.TextMuted)
		})
		ui.Row(c).Height(77).Shrink(0).AlignItems(ui.Stretch).Gap(10).Children(func() {
			monitorCard(c.Key("traffic-in"), "接收速率（上传方向）", bandwidthLabel(a.trafficIn), "累计接收  "+trafficTotalLabel(a.traffic.received))
			monitorCard(c.Key("traffic-out"), "发送速率（下载方向）", bandwidthLabel(a.trafficOut), "累计发送  "+trafficTotalLabel(a.traffic.sent))
		})
		switch {
		case a.trafficError != "":
			message := a.trafficError
			if !a.traffic.at.IsZero() {
				message += " 显示上次采样的累计值。"
			}
			ui.Text(c, message).FontSize(12).TextColor(workspaceTheme.Danger)
		case a.trafficWatch != nil && (a.trafficIn == nil || a.trafficOut == nil):
			ui.Text(c, "采样中，收到相邻两次有效数据后显示速率。").FontSize(11).TextColor(workspaceTheme.TextMuted)
		}
	})
}

// bandwidthLabel shows a sampled average rate once two matching samples are available.
func bandwidthLabel(rate *float64) string {
	if rate == nil || *rate >= float64(math.MaxInt64) {
		return "—"
	}
	return formatBytes(int64(math.Round(*rate))) + "/s"
}

// trafficTotalLabel distinguishes missing counters from counters that reported zero.
func trafficTotalLabel(series map[string]float64) string {
	if len(series) == 0 {
		return "—"
	}
	var total float64
	for _, value := range series {
		total += value
	}
	if total >= float64(math.MaxInt64) {
		return fmt.Sprintf("%.2f EiB", total/(1<<60))
	}
	return formatBytes(int64(total))
}

// monitorCard displays one cluster measure without adding interaction to static values.
func monitorCard(c *ui.Context, title, value, note string) {
	ui.Column(c).Grow(1).MinWidth(0).Background(paper).Border(1, workspaceTheme.Border).
		Radius(9).Padding(10, 13).Gap(4).Children(func() {
		ui.Text(c, title).FontSize(12).Bold().TextColor(workspaceTheme.TextMuted)
		ui.Text(c, value).FontSize(20).Bold().SingleLine().Ellipsis("…").Tooltip(value)
		ui.Text(c, note).FontSize(11).TextColor(workspaceTheme.TextMuted).SingleLine().Ellipsis("…").Tooltip(note)
	})
}

// renderMonitorNodes presents each endpoint with connectivity, drives and release version.
func (a *nativeApp) renderMonitorNodes(c *ui.Context, nodes []monitorNode) {
	if len(nodes) == 0 {
		emptyTable(c, "服务端未返回节点明细。")
		return
	}
	columns := []ui.TableColumn{
		{Title: "节点地址", ID: "endpoint", MinWidth: 128},
		{Title: "状态", ID: "state", Width: 78},
		{Title: "磁盘", ID: "drives", Width: 78},
		{Title: "网络", ID: "net", Width: 78},
		{Title: "运行时长", ID: "uptime", Width: 94},
		{Title: "版本", ID: "version", MinWidth: 100},
	}
	a.monitorTable.RowHeight = 36
	ui.Table(c.Key("monitor-nodes"), &a.monitorTable, columns, len(nodes), func(row, col int) {
		node := nodes[row]
		switch col {
		case 0:
			ui.Text(c, cmpText(node.Endpoint)).Bold().SingleLine().Ellipsis("…").Tooltip(node.Endpoint)
		case 1:
			label, color := monitorStateLabel(node.State)
			ui.Text(c, label).FontSize(12).TextColor(color)
		case 2:
			online := 0
			for _, drive := range node.Drives {
				if drive.State == "ok" || drive.State == "online" {
					online++
				}
			}
			ui.Text(c, onlineFraction(online, len(node.Drives))).Tooltip("在线磁盘 / 已报告磁盘")
		case 3:
			online := 0
			for _, state := range node.Network {
				if state == "online" || state == "ok" {
					online++
				}
			}
			ui.Text(c, onlineFraction(online, len(node.Network))).Tooltip("在线连接 / 已报告连接")
		case 4:
			ui.Text(c, uptimeLabel(node.Uptime)).FontSize(12)
		case 5:
			ui.Text(c, cmpText(node.Version)).FontSize(12).SingleLine().Ellipsis("…").Tooltip(node.Version)
		}
	}).Grow(1).MinHeight(60)
}

// measureLabel distinguishes a reported zero from an unavailable metric.
func measureLabel(metric monitorMeasure, bytes bool) string {
	if metric.Error != "" {
		return "—"
	}
	if bytes {
		if metric.Size != nil && *metric.Size >= 0 {
			return formatBytes(*metric.Size)
		}
	} else if metric.Count != nil && *metric.Count >= 0 {
		return fmt.Sprint(*metric.Count)
	}
	return "—"
}

// stateTotals labels known online and offline statuses and retains maintenance or unknown counts.
func stateTotals(t monitorStates) string {
	if t.online+t.offline+t.other == 0 {
		return "—"
	}
	value := fmt.Sprintf("%d 在线 / %d 离线", t.online, t.offline)
	if t.other > 0 {
		value += fmt.Sprintf(" / %d 其他", t.other)
	}
	return value
}

// monitorStateLabel uses the serving state reported by each MinIO node.
func monitorStateLabel(state string) (string, ui.Color) {
	switch strings.ToLower(state) {
	case "online", "ok":
		return "在线", workspaceTheme.Accent
	case "offline", "unavailable":
		return "离线", workspaceTheme.Danger
	case "draining", "cordoned":
		return "维护中", workspaceTheme.TextMuted
	case "initializing":
		return "初始化", workspaceTheme.TextMuted
	case "":
		return "—", workspaceTheme.TextMuted
	default:
		return state, workspaceTheme.TextMuted
	}
}

// uptimeLabel keeps long-running nodes readable without a duration overflow.
func uptimeLabel(seconds *int64) string {
	if seconds == nil || *seconds < 0 {
		return "—"
	}
	switch n := *seconds; {
	case n >= 86400:
		return fmt.Sprintf("%d 天 %d 小时", n/86400, n%86400/3600)
	case n >= 3600:
		return fmt.Sprintf("%d 小时 %d 分", n/3600, n%3600/60)
	case n >= 60:
		return fmt.Sprintf("%d 分 %d 秒", n/60, n%60)
	default:
		return fmt.Sprintf("%d 秒", n)
	}
}

// onlineFraction shows missing reports separately from a measured zero online.
func onlineFraction(online, total int) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%d / %d", online, total)
}

// intLabel formats an optional parity count.
func intLabel(value *int) string {
	if value == nil {
		return "—"
	}
	return fmt.Sprint(*value)
}

// cmpText replaces an empty server-side text field with the panel's missing-value marker.
func cmpText(value string) string {
	if value == "" {
		return "—"
	}
	return value
}
