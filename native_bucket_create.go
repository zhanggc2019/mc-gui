package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"
)

type newBucketForm struct {
	name, access, policy string
	created              bool
}

// openNewBucket starts a private bucket form with no saved policy text.
func (a *nativeApp) openNewBucket() {
	a.newBucket = newBucketForm{access: privateAccess}
	a.feedback("", false)
	a.modalKind, a.modal = "new", true
}

// newBucketPopup shows the anonymous permissions before the user creates the bucket.
func (a *nativeApp) newBucketPopup(c *ui.Context) {
	form := &a.newBucket
	name := strings.TrimSpace(form.name)
	nameErr := validateBucketName(name)
	busy := a.task != nil
	title, action := "新建 Bucket", "创建 Bucket"
	if form.created {
		title, action = "设置新 Bucket 的访问策略", "重试保存策略"
	}
	ui.Text(c, title).Bold().FontSize(20)
	credentialField(c.Key("new-name"), "Bucket 名称", "例如 project-assets", &form.name, busy || form.created)
	if name != "" && nameErr != nil {
		ui.Text(c, nameErr.Error()).FontSize(12).TextColor(workspaceTheme.Danger)
	}
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, "访问策略").FontSize(13).Bold()
		ui.Select(c.Key("new-access"), &form.access, bucketAccessChoices).Label("访问策略").WidthPercent(100).Disabled(busy)
		ui.Text(c, accessDescription(form.access)).FontSize(13).TextColor(workspaceTheme.TextMuted)
	})
	var policyErr error
	if form.access == customAccess {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Bucket Policy JSON").Grow(1).FontSize(13).Bold()
			ui.Button(c.Key("sample-policy"), "填入只读示例").Disabled(busy || nameErr != nil || strings.TrimSpace(form.policy) != "").OnClick(func() {
				form.policy, _ = bucketAccessPolicy(name, readOnlyAccess, "")
			})
		})
		ui.TextArea(c.Key("new-policy-json"), &form.policy).Label("Bucket Policy JSON").Placeholder("在此粘贴策略 JSON").
			Height(174).ReadOnly(busy).Font("Cascadia Mono").FontSize(12)
		_, policyErr = validateCustomBucketPolicy(form.policy)
		if policyErr != nil && strings.TrimSpace(form.policy) != "" {
			ui.Text(c, policyErr.Error()).FontSize(12).TextColor(workspaceTheme.Danger)
		}
	}
	if busy {
		ui.Text(c, a.task.label).FontSize(12).TextColor(workspaceTheme.TextMuted)
	}
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		if busy {
			ui.Button(c.Key("cancel-create"), "取消请求").OnClick(a.task.cancel)
		} else {
			a.closeDialog(c)
		}
		ui.PrimaryButton(c.Key("create"), action).Disabled(busy || nameErr != nil || policyErr != nil).OnClick(a.createBucket)
	})
}

// accessDescription describes what unauthenticated callers can do with each preset.
func accessDescription(access string) string {
	switch access {
	case readOnlyAccess:
		return "任何人都可以列出和下载对象。"
	case writeOnlyAccess:
		return "任何人都可以上传或覆盖同名对象。列出和下载仍需授权。"
	case readWriteAccess:
		return "任何人都可以列出、下载、上传和覆盖同名对象。删除仍需授权。"
	case customAccess:
		return "粘贴 S3 Bucket Policy JSON，或用当前 Bucket 名称生成只读示例。"
	default:
		return "需要通过账号或签名链接授权访问。"
	}
}

// createBucket keeps a successfully created bucket visible even if setting its policy fails.
func (a *nativeApp) createBucket() {
	if a.task != nil || a.connection == nil || a.connection.Limited {
		return
	}
	form := a.newBucket
	name := strings.TrimSpace(form.name)
	if !form.created && a.hasBucket(name) {
		a.feedback("已有同名 Bucket。", true)
		return
	}
	policy, err := bucketAccessPolicy(name, form.access, form.policy)
	if err != nil {
		a.feedback(err.Error(), true)
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.task = &nativeTask{cancel: cancel, label: "正在创建 Bucket 并保存访问策略…"}
	a.feedback("", false)
	go func() {
		defer cancel()
		created := form.created
		var requestErr error
		if !created {
			requestErr = a.store.CreateBucket(ctx, name)
			created = requestErr == nil
		}
		if created && (policy != "" || form.created) {
			requestErr = a.store.SetBucketPolicy(ctx, name, policy)
		}
		var buckets []Bucket
		if created && !form.created && requestErr == nil {
			buckets, _ = a.store.Buckets(ctx)
		}
		a.update(func() {
			a.task = nil
			if created && !form.created {
				if buckets != nil {
					a.connection.Buckets = buckets
				}
				if !a.hasBucket(name) {
					a.connection.Buckets = append(a.connection.Buckets, Bucket{Name: name})
				}
				a.invalidateUsage(name)
			}
			if requestErr != nil {
				a.newBucket.created, a.modalKind, a.modal = created, "new", true
				if created {
					a.feedback("Bucket 已创建，访问策略保存未确认。可在此重试。"+requestErr.Error(), true)
				} else {
					a.feedback(requestErr.Error(), true)
				}
				return
			}
			a.modal = false
			message := "已创建 Bucket " + name + "。"
			if form.created {
				message = "已保存 Bucket " + name + " 的访问策略。"
			}
			a.feedback(message, false)
		})
	}()
}
