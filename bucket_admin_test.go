package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/lifecycle"
)

// TestBucketManagementIntegration covers real object transfers, policy reads, and rule edits.
func TestBucketManagementIntegration(t *testing.T) {
	endpoint := os.Getenv("MC_GUI_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("MC_GUI_TEST_ENDPOINT is unset")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	storage := &Storage{}
	if _, err := storage.Connect(ctx, Login{Endpoint: endpoint, Access: os.Getenv("MC_GUI_TEST_ACCESS"), Secret: os.Getenv("MC_GUI_TEST_SECRET")}); err != nil {
		t.Fatal(err)
	}
	session, err := storage.current("")
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprint(time.Now().UnixNano())
	source, copyTo, moveTo := "src-"+id, "copy-"+id, "move-"+id
	for _, name := range []string{source, copyTo, moveTo} {
		if err := storage.CreateBucket(ctx, name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, done := context.WithTimeout(context.Background(), 15*time.Second)
			defer done()
			for item := range session.client.ListObjectsIter(cleanup, name, minio.ListObjectsOptions{Recursive: true}) {
				if item.Err == nil {
					_ = session.client.RemoveObject(cleanup, name, item.Key, minio.RemoveObjectOptions{})
				}
			}
			_ = session.client.RemoveBucket(cleanup, name)
		})
	}
	put := func(bucket, key, value string) {
		t.Helper()
		opts := minio.PutObjectOptions{ContentType: "text/plain", UserMetadata: map[string]string{"source": "fixture"}}
		if _, err := session.client.PutObject(ctx, bucket, key, strings.NewReader(value), int64(len(value)), opts); err != nil {
			t.Fatal(err)
		}
	}
	const nested = "nested/中文 #1.txt"
	put(source, nested, "test contents")
	put(source, "exists.txt", "source")
	put(source, "empty/", "")
	put(copyTo, "exists.txt", "untouched")
	copyResult, err := storage.TransferBucket(ctx, source, copyTo, false, nil)
	if err != nil || copyResult.copied != 2 || copyResult.skipped != 1 || copyResult.failed != 0 {
		t.Fatalf("copy result %+v: %v", copyResult, err)
	}
	if result, err := session.client.StatObject(ctx, copyTo, nested, minio.StatObjectOptions{}); err != nil || result.Size != 13 || result.ContentType != "text/plain" || result.Metadata.Get("X-Amz-Meta-Source") != "fixture" {
		t.Fatalf("copied content metadata %+v: %v", result, err)
	}
	conflict, err := session.client.StatObject(ctx, source, "exists.txt", minio.StatObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.copyObjectWithoutOverwrite(ctx, source, copyTo, conflict); minio.ToErrorResponse(err).Code != "PreconditionFailed" {
		t.Fatalf("the storage server let an existing key be overwritten: %v", err)
	}
	if result, err := session.client.StatObject(ctx, copyTo, "exists.txt", minio.StatObjectOptions{}); err != nil || result.Size != 9 {
		t.Fatalf("target collision changed: %+v, %v", result, err)
	}
	put(moveTo, "exists.txt", "other")
	moveResult, err := storage.TransferBucket(ctx, source, moveTo, true, nil)
	if err != nil || moveResult.moved != 2 || moveResult.copied != 2 || moveResult.skipped != 1 || moveResult.failed != 0 {
		t.Fatalf("move result %+v: %v", moveResult, err)
	}
	if _, err := session.client.StatObject(ctx, source, nested, minio.StatObjectOptions{}); minio.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("moved source is still visible: %v", err)
	}
	if result, err := session.client.StatObject(ctx, source, "exists.txt", minio.StatObjectOptions{}); err != nil || result.Size != 6 {
		t.Fatalf("skipped source was changed: %+v, %v", result, err)
	}
	if policy, err := storage.BucketPolicy(ctx, source); err != nil || policy != "" {
		t.Fatalf("expected no policy, got %q, %v", policy, err)
	}
	policy := fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Deny","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::%s/private/*"]}]}`, source)
	if err := session.client.SetBucketPolicy(ctx, source, policy); err != nil {
		t.Fatal(err)
	}
	if raw, err := storage.BucketPolicy(ctx, source); err != nil || !strings.Contains(raw, "private/*") || !strings.Contains(raw, "\n  ") {
		t.Fatalf("expected formatted policy, got %q, %v", raw, err)
	}
	if config, err := storage.BucketLifecycle(ctx, source); err != nil || len(config.Rules) != 0 {
		t.Fatalf("expected no rules: %+v, %v", config, err)
	}
	existing := lifecycle.Rule{ID: "outside-client", Status: "Disabled", RuleFilter: lifecycle.Filter{Prefix: "elsewhere/"}, Expiration: lifecycle.Expiration{Days: 15}}
	if err := session.client.SetBucketLifecycle(ctx, source, &lifecycle.Configuration{Rules: []lifecycle.Rule{existing}}); err != nil {
		t.Fatal(err)
	}
	rule := lifecycle.Rule{ID: managedRulePrefix + "临时文件", Status: "Enabled", RuleFilter: lifecycle.Filter{Prefix: "tmp/"}, Expiration: lifecycle.Expiration{Days: 30}}
	if config, err := storage.SaveLifecycleRule(ctx, source, nil, &rule); err != nil || len(config.Rules) != 2 {
		t.Fatalf("created rule with existing data: %+v, %v", config, err)
	}
	updated := rule
	updated.Status, updated.Expiration.Days, updated.RuleFilter.Prefix = "Disabled", 45, ""
	if _, err := storage.SaveLifecycleRule(ctx, source, &rule, &updated); err != nil {
		t.Fatal(err)
	}
	if config, err := storage.BucketLifecycle(ctx, source); err != nil || len(config.Rules) != 2 || config.Rules[1].Status != "Disabled" || config.Rules[1].Expiration.Days != 45 {
		t.Fatalf("server rule was not updated: %+v, %v", config, err)
	}
	if _, err := storage.SaveLifecycleRule(ctx, source, &updated, nil); err != nil {
		t.Fatal(err)
	}
	if config, err := storage.BucketLifecycle(ctx, source); err != nil || len(config.Rules) != 1 || config.Rules[0].ID != existing.ID || config.Rules[0].RuleFilter.Prefix != "elsewhere/" {
		t.Fatalf("unrelated rule changed: %+v, %v", config, err)
	}
}
