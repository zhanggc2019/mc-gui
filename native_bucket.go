package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/minio/minio-go/v7/pkg/lifecycle"
)

const (
	managedRulePrefix = "mc-gui:"
	expireByPrefix    = "指定对象前缀"
	expireWholeBucket = "整个 Bucket"
)

type bucketOperations struct {
	source, target string
	policy         string
	move           bool
	transfer       bucketTransferResult
	transferError  string
	rules          []lifecycle.Rule
	rulesReady     bool
	form           lifecycleForm
}

type lifecycleForm struct {
	name, prefix, days, scope string
	enabled                   bool
	previous                  *lifecycle.Rule
}

// openBucketTools keeps every management action tied to the selected bucket name.
func (a *nativeApp) openBucketTools(name string) {
	if a.task == nil && a.connection != nil && a.hasBucket(name) {
		a.feedback("", false)
		a.bucketOps = bucketOperations{source: name}
		a.modalKind, a.modal = "bucket-tools", true
	}
}

// bucketToolsPopup exposes the operations available for the current bucket.
func (a *nativeApp) bucketToolsPopup(c *ui.Context) {
	ui.Text(c, "管理 Bucket").Bold().FontSize(20)
	ui.Text(c, a.bucketOps.source).SingleLine().Ellipsis("…").Tooltip(a.bucketOps.source)
	canTransfer := !a.connection.Limited && len(a.connection.Buckets) > 1
	ui.Row(c).Gap(8).Children(func() {
		ui.Button(c.Key("bucket-copy"), "复制全部对象").Grow(1).Disabled(!canTransfer).OnClick(func() { a.prepareBucketTransfer(false) })
		ui.Button(c.Key("bucket-move"), "移动全部对象").Grow(1).Disabled(!canTransfer).OnClick(func() { a.prepareBucketTransfer(true) })
	})
	if !canTransfer {
		ui.Text(c, "跨 Bucket 传输需要当前连接能访问至少两个 Bucket。").FontSize(12).TextColor(workspaceTheme.TextMuted)
	}
	ui.Row(c).Gap(8).Children(func() {
		ui.Button(c.Key("bucket-policy"), "查看 Policy").Grow(1).OnClick(a.openBucketPolicy)
		ui.Button(c.Key("bucket-lifecycle"), "生命周期规则").Grow(1).OnClick(a.openBucketLifecycle)
	})
	ui.Row(c).Justify(ui.End).Children(func() { a.closeDialog(c) })
}

// prepareBucketTransfer opens a fresh target picker for the requested operation.
func (a *nativeApp) prepareBucketTransfer(move bool) {
	a.bucketOps.move, a.bucketOps.target = move, ""
	a.modalKind = "bucket-transfer"
}

// bucketTransferPopup lets the user explicitly select a different bucket in this connection.
func (a *nativeApp) bucketTransferPopup(c *ui.Context) {
	ops := &a.bucketOps
	verb := "复制"
	if ops.move {
		verb = "移动"
	}
	targets := a.bucketNames()
	targets = slices.DeleteFunc(targets, func(name string) bool { return name == ops.source })
	slices.Sort(targets)
	ui.Text(c, verb+"全部对象").Bold().FontSize(20)
	ui.Text(c, "源 Bucket  "+ops.source).SingleLine().Ellipsis("…").Tooltip(ops.source)
	ui.Combobox(c.Key("transfer-target"), &ops.target, targets).Label("搜索并选择目标 Bucket").WidthPercent(100)
	ui.Text(c, "保留原对象路径和目录结构，处理当前可见对象，目标中同名对象会跳过。").FontSize(13).TextColor(workspaceTheme.TextMuted)
	if ops.move {
		ui.Text(c, "目标对象校验成功后才删除对应源对象。请在移动期间暂停向这两个 Bucket 写入。").FontSize(13).TextColor(workspaceTheme.TextMuted)
	}
	ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
		ui.Button(c.Key("back-bucket-tools"), "返回").OnClick(func() { a.modalKind = "bucket-tools" })
		ui.PrimaryButton(c.Key("start-bucket-transfer"), "开始"+verb).
			Disabled(a.task != nil || !slices.Contains(targets, ops.target)).OnClick(a.startBucketTransfer)
	})
}

// startBucketTransfer reports progress while allowing cancellation of the remaining work.
func (a *nativeApp) startBucketTransfer() {
	source, target, move := a.bucketOps.source, a.bucketOps.target, a.bucketOps.move
	if a.task != nil || a.connection == nil || source == target || !a.hasBucket(source) || !a.hasBucket(target) {
		return
	}
	verb := "复制"
	if move {
		verb = "移动"
	}
	ctx, cancel := context.WithCancel(a.ctx)
	task := &nativeTask{cancel: cancel, label: "正在" + verb + " Bucket 对象…"}
	a.task, a.modal = task, false
	a.feedback("", false)
	go func() {
		defer cancel()
		if move {
			message := fmt.Sprintf("将 %s 的当前对象移动到 %s？", source, target)
			detail := "校验目标副本后会删除源对象。同名对象会跳过。请确认这两个 Bucket 已暂停写入。"
			ok, err := a.confirmBucketChange("确认移动全部对象", message, detail, "确认移动")
			if !ok || err != nil || ctx.Err() != nil {
				a.update(func() {
					a.task = nil
					if err != nil {
						a.feedback(err.Error(), true)
					}
					a.modalKind, a.modal = "bucket-transfer", true
				})
				return
			}
		}
		result, err := a.store.TransferBucket(ctx, source, target, move, func(progress bucketTransferResult) {
			a.update(func() { task.label = "正在" + verb + " · " + progress.label(move) })
		})
		cancelled := ctx.Err() != nil
		a.update(func() {
			a.task = nil
			a.bucketOps.transfer, a.bucketOps.transferError = result, ""
			if cancelled {
				a.bucketOps.transferError = "操作已停止，处理完成的对象已保留。"
			} else if err != nil {
				a.bucketOps.transferError = err.Error()
			}
			a.feedback(verb+" · "+result.label(move), err != nil || result.failed > 0)
			a.modalKind, a.modal = "bucket-transfer-result", true
			if result.copied > 0 || cancelled {
				a.invalidateUsage(target)
			}
			if result.moved > 0 || (move && cancelled) {
				a.invalidateUsage(source)
			}
			if a.objectsView && (a.bucket == source || a.bucket == target) {
				a.refreshObjects()
			}
		})
	}()
}

// label distinguishes source removals from copies on partially completed moves.
func (r bucketTransferResult) label(move bool) string {
	counts := fmt.Sprintf("已复制 %d · 同名跳过 %d · 失败 %d", r.copied, r.skipped, r.failed)
	if move {
		counts = fmt.Sprintf("已移动 %d · 仅复制 %d · 同名跳过 %d · 失败 %d", r.moved, r.copied-r.moved, r.skipped, r.failed)
	}
	return counts
}

// bucketTransferResultPopup displays the outcome and an example of any object error.
func (a *nativeApp) bucketTransferResultPopup(c *ui.Context) {
	ops := &a.bucketOps
	ui.Text(c, "Bucket 传输结果").Bold().FontSize(20)
	ui.Text(c, ops.source+" → "+ops.target).Tooltip(ops.source + " → " + ops.target).Ellipsis("…")
	ui.Text(c, ops.transfer.label(ops.move))
	if ops.transferError != "" {
		ui.Text(c, ops.transferError).TextColor(workspaceTheme.TextMuted)
	}
	if ops.transfer.firstError != "" {
		ui.Text(c, "首个失败对象 · "+ops.transfer.firstError).TextColor(workspaceTheme.Danger).Ellipsis("…").Tooltip(ops.transfer.firstError)
	}
	ui.Row(c).Justify(ui.End).Children(func() { a.closeDialog(c) })
}

// confirmBucketChange uses a native confirmation with Cancel selected by default.
func (a *nativeApp) confirmBucketChange(title, message, detail, action string) (bool, error) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent: a.window, Type: mygo.MessageWarning, Title: title, Message: message, Detail: detail,
		Buttons: []string{action, "取消"}, DefaultButton: 1, CancelButton: 1,
	})
	return result.Button == 0, err
}

// openBucketPolicy loads a fresh bucket policy into the read-only dialog.
func (a *nativeApp) openBucketPolicy() {
	bucket := a.bucketOps.source
	a.bucketOps.policy = ""
	a.modalKind = "bucket-policy"
	a.runTask("正在读取 Bucket Policy…", func(ctx context.Context) (func(), error) {
		policy, err := a.store.BucketPolicy(ctx, bucket)
		return func() { a.bucketOps.policy = policy }, err
	})
}

// bucketPolicyPopup shows JSON from the Bucket policy resource and permits copying it.
func (a *nativeApp) bucketPolicyPopup(c *ui.Context) {
	ui.Text(c, "Bucket Policy").Bold().FontSize(20)
	ui.Text(c, a.bucketOps.source).Ellipsis("…").Tooltip(a.bucketOps.source)
	switch {
	case a.task != nil:
		ui.Text(c, "正在读取策略…")
	case a.bucketOps.policy != "":
		ui.TextArea(c.Key("policy-json"), &a.bucketOps.policy).Height(310).ReadOnly(true).Label("Bucket Policy JSON").Font("Cascadia Mono")
	case !a.failed:
		ui.Text(c, "此 Bucket 未设置资源策略。")
	}
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		ui.Button(c.Key("policy-back"), "返回").Disabled(a.task != nil).OnClick(func() { a.modalKind = "bucket-tools" })
		ui.Button(c.Key("copy-policy"), "复制 JSON").Disabled(a.bucketOps.policy == "").OnClick(func() { mygo.Clipboard.WriteText(a.bucketOps.policy) })
	})
}

// openBucketLifecycle refreshes rule data before allowing changes.
func (a *nativeApp) openBucketLifecycle() {
	bucket := a.bucketOps.source
	a.bucketOps.rulesReady = false
	a.modalKind = "bucket-lifecycle"
	a.runTask("正在读取生命周期规则…", func(ctx context.Context) (func(), error) {
		config, err := a.store.BucketLifecycle(ctx, bucket)
		return func() { a.bucketOps.rules, a.bucketOps.rulesReady = config.Rules, true }, err
	})
}

// bucketLifecyclePopup lists existing rules and offers a form for managed expiration rules.
func (a *nativeApp) bucketLifecyclePopup(c *ui.Context) {
	ops := &a.bucketOps
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "生命周期规则").Grow(1).Bold().FontSize(20)
		ui.Button(c.Key("refresh-rules"), "刷新").Disabled(a.task != nil).OnClick(a.openBucketLifecycle)
		ui.PrimaryButton(c.Key("create-rule"), "新建清理规则").Disabled(a.task != nil || !ops.rulesReady).
			OnClick(func() { a.editLifecycleRule(nil) })
	})
	ui.Text(c, ops.source).Ellipsis("…").Tooltip(ops.source)
	ui.Text(c, "MinIO 根据规则自动处理到期对象，关闭客户端后规则仍会执行。").FontSize(13).TextColor(workspaceTheme.TextMuted)
	if a.task != nil && !ops.rulesReady {
		ui.Text(c, "正在读取规则…")
	} else if ops.rulesReady && len(ops.rules) == 0 {
		ui.Text(c, "此 Bucket 暂无生命周期规则。")
	} else if ops.rulesReady {
		ui.Scroll(c.Key("rules-scroll")).Height(264).Children(func() {
			ui.Column(c).Gap(4).Children(func() {
				for index, rule := range ops.rules {
					a.lifecycleRuleRow(c.Key(index), rule)
				}
			})
		})
	}
	ui.Row(c).Justify(ui.End).Children(func() {
		ui.Button(c.Key("rules-back"), "返回").Disabled(a.task != nil).OnClick(func() { a.modalKind = "bucket-tools" })
	})
}

// lifecycleRuleRow summarizes expiration rules and leaves other server rules available for inspection.
func (a *nativeApp) lifecycleRuleRow(c *ui.Context, rule lifecycle.Rule) {
	status := "已停用"
	if rule.Status == "Enabled" {
		status = "已启用"
	}
	scope := rule.RuleFilter.Prefix
	if scope == "" {
		scope = rule.Prefix
	}
	if scope == "" {
		scope = "整个 Bucket"
	}
	if !rule.RuleFilter.And.IsEmpty() || !rule.RuleFilter.Tag.IsEmpty() || rule.RuleFilter.ObjectSizeLessThan != 0 || rule.RuleFilter.ObjectSizeGreaterThan != 0 {
		scope = "高级筛选条件"
	}
	action := "服务端规则"
	if rule.Expiration.Days > 0 {
		action = fmt.Sprintf("当前对象 %d 天后过期", rule.Expiration.Days)
	}
	ui.Row(c).Padding(8, 10).Gap(8).AlignItems(ui.Center).Background(workspaceTheme.Background).Radius(6).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			name := strings.TrimPrefix(rule.ID, managedRulePrefix)
			if name == "" {
				name = "未命名规则"
			}
			ui.Text(c, name).Bold().Ellipsis("…").Tooltip(name)
			summary := status + " · " + action + " · " + scope
			ui.Text(c, summary).FontSize(12).Ellipsis("…").Tooltip(summary).TextColor(workspaceTheme.TextMuted)
		})
		if isManagedExpiration(rule) {
			ui.Button(c.Key("edit-rule"), "编辑").Disabled(a.task != nil).OnClick(func() { a.editLifecycleRule(&rule) })
			ui.Button(c.Key("delete-rule"), "移除").Disabled(a.task != nil).OnClick(func() { a.saveLifecycleRule(&rule, nil) })
		}
	})
}

// isManagedExpiration keeps rules with extra filters or actions outside the simple editor.
func isManagedExpiration(rule lifecycle.Rule) bool {
	return strings.HasPrefix(rule.ID, managedRulePrefix) && rule.Expiration.Days > 0 && sameLifecycleRule(rule, lifecycle.Rule{
		ID: rule.ID, Status: rule.Status, RuleFilter: lifecycle.Filter{Prefix: rule.RuleFilter.Prefix},
		Expiration: lifecycle.Expiration{Days: rule.Expiration.Days},
	})
}

// editLifecycleRule opens a new retention form or populates it from a selected rule.
func (a *nativeApp) editLifecycleRule(rule *lifecycle.Rule) {
	a.feedback("", false)
	a.bucketOps.form = lifecycleForm{days: "30", scope: expireByPrefix, enabled: true, previous: rule}
	if rule != nil {
		a.bucketOps.form = lifecycleForm{
			name: strings.TrimPrefix(rule.ID, managedRulePrefix), prefix: rule.RuleFilter.Prefix,
			days: strconv.Itoa(int(rule.Expiration.Days)), scope: expireByPrefix, enabled: rule.Status == "Enabled", previous: rule,
		}
		if rule.RuleFilter.Prefix == "" {
			a.bucketOps.form.scope = expireWholeBucket
		}
	}
	a.modalKind = "bucket-rule"
}

// bucketRulePopup validates a named age-based expiration rule with an optional key prefix.
func (a *nativeApp) bucketRulePopup(c *ui.Context) {
	form := &a.bucketOps.form
	busy := a.task != nil
	ui.Text(c, "自动清理规则").Bold().FontSize(20)
	ui.Text(c, a.bucketOps.source).Ellipsis("…").Tooltip(a.bucketOps.source)
	if form.previous == nil {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "套用示例").FontSize(12).TextColor(workspaceTheme.TextMuted)
			ui.Button(c.Key("temporary-expiry"), "临时文件 · 30 天").Disabled(busy).OnClick(func() {
				form.name, form.prefix, form.days, form.scope = "清理临时文件", "tmp/", "30", expireByPrefix
			})
			ui.Button(c.Key("logs-expiry"), "日志 · 90 天").Disabled(busy).OnClick(func() {
				form.name, form.prefix, form.days, form.scope = "清理旧日志", "logs/", "90", expireByPrefix
			})
		})
	}
	credentialField(c.Key("rule-name"), "规则名称", "例如清理临时文件", &form.name, busy || form.previous != nil)
	ui.Column(c).Gap(5).Children(func() {
		ui.Text(c, "清理范围").FontSize(13).Bold()
		ui.Select(c.Key("rule-scope"), &form.scope, []string{expireByPrefix, expireWholeBucket}).Label("清理范围").WidthPercent(100).Disabled(busy)
	})
	prefix := form.prefix
	if form.scope == expireWholeBucket {
		prefix = ""
	} else {
		credentialField(c.Key("rule-prefix"), "对象前缀", "例如 tmp/", &form.prefix, busy)
		ui.Text(c, "填 Bucket 内路径的开头，例如 tmp/ 会匹配 tmp/a.jpg 和 tmp/sub/b.jpg。").FontSize(12).TextColor(workspaceTheme.TextMuted)
	}
	days, err := strconv.ParseInt(strings.TrimSpace(form.days), 10, 32)
	name := strings.TrimSpace(form.name)
	validDays := err == nil && days > 0
	validScope := form.scope == expireWholeBucket || strings.TrimSpace(prefix) != ""
	credentialField(c.Key("rule-days"), "保留天数", "例如 30", &form.days, busy)
	if !validDays && strings.TrimSpace(form.days) != "" {
		ui.Text(c, "请输入大于 0 的整数天数。").FontSize(12).TextColor(workspaceTheme.Danger)
	}
	if validScope && validDays {
		scope := "整个 Bucket 中"
		if prefix != "" {
			scope = fmt.Sprintf("路径以 %q 开头且", prefix)
		}
		ui.Column(c).Padding(9, 12).Background(mint).Radius(6).Children(func() {
			ui.Textf(c, "启用后，%s存放满 %d 天的当前对象将由 MinIO 清理。", scope, days).FontSize(13)
		})
	}
	ui.Checkbox(c.Key("rule-enabled"), &form.enabled, "保存后启用").Disabled(busy)
	ui.Text(c, "版本控制 Bucket 的历史版本会保留。").FontSize(12).TextColor(workspaceTheme.TextMuted)
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		ui.Button(c.Key("edit-rule-back"), "返回").Disabled(busy).OnClick(func() { a.feedback("", false); a.modalKind = "bucket-lifecycle" })
		ui.PrimaryButton(c.Key("save-rule"), "保存规则").Disabled(busy || !validDays || !validScope || name == "" || len(name) > 240).
			OnClick(func() {
				rule := lifecycle.Rule{ID: managedRulePrefix + name}
				if form.previous != nil {
					rule = *form.previous
				}
				rule.RuleFilter.Prefix = prefix
				rule.Expiration.Days = lifecycle.ExpirationDays(days)
				rule.Status = "Disabled"
				if form.enabled {
					rule.Status = "Enabled"
				}
				a.saveLifecycleRule(form.previous, &rule)
			})
	})
}

// saveLifecycleRule confirms active expiration or removal and preserves all other bucket rules.
func (a *nativeApp) saveLifecycleRule(before, after *lifecycle.Rule) {
	bucket := a.bucketOps.source
	a.runTask("正在保存生命周期规则…", func(ctx context.Context) (func(), error) {
		if after == nil {
			ok, err := a.confirmBucketChange("移除清理规则", "移除规则 "+strings.TrimPrefix(before.ID, managedRulePrefix)+"？", "MinIO 将停止按这条规则清理对象。", "移除规则")
			if !ok || err != nil {
				return nil, err
			}
		} else if after.Status == "Enabled" {
			scope := "整个 Bucket"
			if after.RuleFilter.Prefix != "" {
				scope = fmt.Sprintf("前缀 %q", after.RuleFilter.Prefix)
			}
			message := fmt.Sprintf("对 %s 的%s启用 %d 天自动清理？", bucket, scope, after.Expiration.Days)
			ok, err := a.confirmBucketChange("启用自动清理", message, "此规则也适用于已经超过保留天数的现有对象。", "保存并启用")
			if !ok || err != nil {
				return nil, err
			}
		}
		config, err := a.store.SaveLifecycleRule(ctx, bucket, before, after)
		return func() {
			a.bucketOps.rules, a.bucketOps.rulesReady = config.Rules, true
			a.modalKind = "bucket-lifecycle"
			a.feedback("生命周期规则已保存。", false)
		}, err
	})
}
