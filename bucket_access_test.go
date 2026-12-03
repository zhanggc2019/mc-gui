package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// TestBucketAccessPolicies checks the actual anonymous permissions granted by each preset.
func TestBucketAccessPolicies(t *testing.T) {
	endpoint := os.Getenv("MC_GUI_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("MC_GUI_TEST_ENDPOINT is unset")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	store := &Storage{}
	if _, err := store.Connect(ctx, Login{Endpoint: endpoint, Access: os.Getenv("MC_GUI_TEST_ACCESS"), Secret: os.Getenv("MC_GUI_TEST_SECRET")}); err != nil {
		t.Fatal(err)
	}
	session, err := store.current("")
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	anonymous, err := minio.New(address.Host, &minio.Options{
		Creds: credentials.NewStaticV4("", "", ""), Secure: address.Scheme == "https", Region: "us-east-1", BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		access       string
		read, upload bool
	}{
		{privateAccess, false, false}, {readOnlyAccess, true, false},
		{writeOnlyAccess, false, true}, {readWriteAccess, true, true}, {customAccess, true, false},
	} {
		t.Run(tc.access, func(t *testing.T) {
			name := fmt.Sprintf("policy-%d", time.Now().UnixNano())
			if err := store.CreateBucket(ctx, name); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
				defer stop()
				_ = session.client.RemoveObject(cleanup, name, "download.txt", minio.RemoveObjectOptions{})
				_ = session.client.RemoveObject(cleanup, name, "upload.txt", minio.RemoveObjectOptions{})
				_ = session.client.RemoveBucket(cleanup, name)
			})
			var custom string
			if tc.access == customAccess {
				custom, err = bucketAccessPolicy(name, readOnlyAccess, "")
				if err != nil {
					t.Fatal(err)
				}
			}
			policy, err := bucketAccessPolicy(name, tc.access, custom)
			if err != nil {
				t.Fatal(err)
			}
			if policy != "" {
				if err := store.SetBucketPolicy(ctx, name, policy); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := session.client.PutObject(ctx, name, "download.txt", strings.NewReader("x"), 1, minio.PutObjectOptions{}); err != nil {
				t.Fatal(err)
			}
			_, readErr := anonymous.StatObject(ctx, name, "download.txt", minio.StatObjectOptions{})
			if (readErr == nil) != tc.read {
				t.Fatalf("unexpected anonymous read: %v", readErr)
			}
			var listErr error
			for object := range anonymous.ListObjectsIter(ctx, name, minio.ListObjectsOptions{}) {
				listErr = object.Err
				break
			}
			if (listErr == nil) != tc.read {
				t.Fatalf("unexpected anonymous list: %v", listErr)
			}
			_, uploadErr := anonymous.PutObject(ctx, name, "upload.txt", strings.NewReader("y"), 1, minio.PutObjectOptions{DisableMultipart: true})
			if (uploadErr == nil) != tc.upload {
				t.Fatalf("unexpected anonymous upload: %v", uploadErr)
			}
			if err := anonymous.RemoveObject(ctx, name, "download.txt", minio.RemoveObjectOptions{}); minio.ToErrorResponse(err).Code != "AccessDenied" {
				t.Fatalf("anonymous delete should require authorization: %v", err)
			}
		})
	}
}

// TestCustomBucketPolicyValidation rejects input that is missing usable statements.
func TestCustomBucketPolicyValidation(t *testing.T) {
	for _, invalid := range []string{"", "null", `{"Statement":[ ]}`, `{"Statement":[{}]}`, `{"Statement":false}`, `{"Statement":`} {
		if _, err := validateCustomBucketPolicy(invalid); err == nil {
			t.Errorf("accepted invalid custom policy %q", invalid)
		}
	}
}
