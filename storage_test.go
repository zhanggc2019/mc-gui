package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// TestFolderUsageCountsCurrentObjects verifies recursive totals across S3 pages.
func TestFolderUsageCountsCurrentObjects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != "/test-bucket/" || query.Get("list-type") != "2" || query.Get("prefix") != "docs/" || query.Get("delimiter") != "" {
			t.Errorf("expected a recursive listing for docs/, got %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		switch query.Get("continuation-token") {
		case "":
			fmt.Fprint(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>page-2</NextContinuationToken>
				<Contents><Key>docs/</Key><Size>0</Size></Contents>
				<Contents><Key>docs/empty.txt</Key><Size>0</Size></Contents>
				<Contents><Key>docs/one.txt</Key><Size>11</Size></Contents></ListBucketResult>`)
		case "page-2":
			fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated>
				<Contents><Key>docs/sub/</Key><Size>0</Size></Contents>
				<Contents><Key>docs/sub/two.txt</Key><Size>21</Size></Contents></ListBucketResult>`)
		default:
			t.Error("unexpected continuation token")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	client, err := minio.New(strings.TrimPrefix(server.URL, "http://"), &minio.Options{
		Creds: credentials.NewStaticV4("test-key", "test-secret", ""), Region: "us-east-1", BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	store := &Storage{session: &storageSession{client: client}}
	if got, err := store.FolderUsage(t.Context(), "test-bucket", "docs/"); err != nil || got != (Usage{Size: 32, Objects: 3}) {
		t.Fatalf("unexpected recursive usage %+v, %v", got, err)
	}
}

// TestObjectListingMetadataFallback keeps ordinary S3 listings usable when MinIO metadata is unavailable.
func TestObjectListingMetadataFallback(t *testing.T) {
	var rejected, compatible atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("metadata") == "true" {
			rejected.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `<Error><Code>InvalidArgument</Code><Message>Unsupported query parameter</Message></Error>`)
			return
		}
		compatible.Add(1)
		fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>manual.PDF</Key><Size>20</Size></Contents></ListBucketResult>`)
	}))
	defer server.Close()
	client, err := minio.New(strings.TrimPrefix(server.URL, "http://"), &minio.Options{
		Creds: credentials.NewStaticV4("test-key", "test-secret", ""), Region: "us-east-1", BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	store := &Storage{session: &storageSession{client: client}}
	page, err := store.Objects(t.Context(), "test-bucket", "", "")
	if err != nil || len(page.Items) != 1 || page.Items[0].format() != pdfFormat || rejected.Load() != 1 || compatible.Load() != 1 {
		t.Fatalf("unexpected listing after a metadata rejection: %+v, %v (metadata %d, ordinary %d)", page, err, rejected.Load(), compatible.Load())
	}
}

// TestUsageSnapshot requests account-scoped metrics and falls back for unknown buckets.
func TestUsageSnapshot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/minio/admin/v3/accountinfo" ||
			!strings.Contains(r.Header.Get("Authorization"), "Credential=test-key/") {
			t.Errorf("expected a signed MinIO account-info request, got %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"Buckets":[
			{"name":"populated","size":2048,"objects":2},
			{"name":"empty","size":0,"objects":0,"objectHistogram":{}},
			{"name":"unscanned","size":0,"objects":0,"objectHistogram":null},
			{"name":"incomplete","size":50}
		]}`)
	}))
	defer server.Close()
	endpoint, err := parseEndpoint(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := &storageSession{endpoint: endpoint, access: "test-key", secret: "test-secret"}
	storage := &Storage{session: session}
	usage, err := storage.UsageSnapshot(t.Context())
	if err != nil || len(usage) != 2 || usage["populated"] != (Usage{Size: 2048, Objects: 2}) {
		t.Fatalf("unexpected snapshot: %+v, %v", usage, err)
	}
	if empty, ok := usage["empty"]; !ok || empty != (Usage{}) {
		t.Fatalf("a measured empty Bucket must be included: %+v", usage)
	}
	session.bucket = "populated"
	usage, err = storage.UsageSnapshot(t.Context())
	if err != nil || len(usage) != 1 || usage["populated"].Objects != 2 {
		t.Fatalf("unexpected scoped snapshot: %+v, %v", usage, err)
	}
}

// TestParseEndpoint verifies that the login form accepts only S3 API origins.
func TestParseEndpoint(t *testing.T) {
	for _, value := range []string{"localhost:9000", "ftp://localhost", "https://u:p@host", "http://host/path", "https://host?x=1", "http://host/#s3"} {
		if _, err := parseEndpoint(value); err == nil {
			t.Errorf("unexpectedly accepted %q", value)
		}
	}
	target, err := parseEndpoint(" https://[::1]:9000/ ")
	if err != nil || target.String() != "https://[::1]:9000" {
		t.Fatalf("unexpected endpoint %v, %v", target, err)
	}
}

// TestMCUsageOutput checks zero usage, parser failures, and credential redaction.
func TestMCUsageOutput(t *testing.T) {
	session := &storageSession{endpoint: url.URL{Scheme: "https", Host: "minio.test"}, access: "storage-user", secret: "pass@:?/+word"}
	env := mcEnvironment([]string{"PATH=keep", "mc_host_mcguisession=drop", "MC_CONFIG_DIR=drop"}, session, "mcguisession")
	if len(env) != 2 || env[0] != "PATH=keep" {
		t.Fatalf("unexpected mc environment length or inherited value")
	}
	alias, err := url.Parse(strings.TrimPrefix(env[1], "MC_HOST_mcguisession="))
	if err != nil || alias.User == nil {
		t.Fatal("mc alias is malformed")
	}
	password, _ := alias.User.Password()
	if password != session.secret {
		t.Fatal("mc alias failed to preserve the password")
	}
	success := `{"prefix":"test-bucket","size":123,"objects":2,"status":"success"}`
	usage, err := parseUsage([]byte(success), nil, session)
	if err != nil || usage != (Usage{Size: 123, Objects: 2}) {
		t.Fatalf("unexpected usage %+v, %v", usage, err)
	}
	if usage, err := parseUsage(nil, nil, session); usage != (Usage{}) || err != nil {
		t.Fatalf("unexpected empty usage %+v, %v", usage, err)
	}
	failure := `{"status":"error","error":{"message":"cannot scan","cause":{"message":"` + alias.String() + `"}}}`
	if _, err := parseUsage([]byte(success+"\n"+failure), nil, session); err == nil ||
		strings.Contains(err.Error(), alias.User.String()) || strings.Contains(err.Error(), session.secret) {
		t.Fatal("partial scan error lost or included credentials")
	}
}

// TestMinIOIntegration exercises the ordinary backend methods against an isolated MinIO instance.
func TestMinIOIntegration(t *testing.T) {
	endpoint := os.Getenv("MC_GUI_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("MC_GUI_TEST_ENDPOINT is unset")
	}
	mcPath, err := filepath.Abs("mc.exe")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	service := &Storage{mcPath: mcPath}
	login := Login{Endpoint: endpoint, Access: os.Getenv("MC_GUI_TEST_ACCESS"), Secret: os.Getenv("MC_GUI_TEST_SECRET")}
	badLogin := login
	badLogin.Secret += "-wrong"
	if _, err := service.Connect(ctx, badLogin); err == nil {
		t.Fatal("invalid credentials were accepted")
	}
	if _, err := service.Connect(ctx, login); err != nil {
		t.Fatal(err)
	}
	session, err := service.current("")
	if err != nil {
		t.Fatal(err)
	}
	bucket := fmt.Sprintf("mcgui-test-%d", time.Now().UnixNano())
	if err := service.CreateBucket(ctx, bucket); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		for entry := range session.client.ListObjectsIter(cleanup, bucket, minio.ListObjectsOptions{Recursive: true}) {
			if entry.Err == nil {
				_ = session.client.RemoveObject(cleanup, bucket, entry.Key, minio.RemoveObjectOptions{})
			}
		}
		_ = session.client.RemoveBucket(cleanup, bucket)
	})
	buckets, err := service.Buckets(ctx)
	found := false
	for _, item := range buckets {
		found = found || item.Name == bucket
	}
	if err != nil || !found {
		t.Fatalf("created Bucket not listed: %v, %v", buckets, err)
	}
	if usage, err := service.Usage(ctx, bucket); err != nil || usage != (Usage{}) {
		t.Fatalf("unexpected empty Bucket usage %+v, %v", usage, err)
	}
	path := filepath.Join(t.TempDir(), "样例 #1.txt")
	const content = "hello MinIO"
	const prefix = "nested/"
	key := prefix + filepath.Base(path)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := session.uploadFile(ctx, bucket, prefix, path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := session.uploadFile(ctx, bucket, prefix, path); err == nil {
		t.Fatal("upload unexpectedly overwrote the object")
	}
	root, err := service.Objects(ctx, bucket, "", "")
	if err != nil || len(root.Items) != 1 || !root.Items[0].Folder {
		t.Fatalf("unexpected root listing %+v, %v", root, err)
	}
	listing, err := service.Objects(ctx, bucket, prefix, "")
	if err != nil || len(listing.Items) != 1 || listing.Items[0].Key != key {
		t.Fatalf("unexpected folder listing %+v, %v", listing, err)
	}
	item, err := service.Stat(ctx, bucket, key)
	if err != nil || item.Key != key || item.Size != int64(len(content)) || item.ETag == "" {
		t.Fatalf("unexpected object stat %+v, %v", item, err)
	}
	details, preview, err := service.Preview(ctx, bucket, key)
	if err != nil || details.Key != key || preview.text != content {
		t.Fatalf("unexpected content preview %q, %v", preview.text, err)
	}
	largeText := strings.Repeat("a", maxPreviewText) + "remaining data"
	largeKey := prefix + "large.txt"
	if _, err := session.client.PutObject(ctx, bucket, largeKey, strings.NewReader(largeText), int64(len(largeText)), minio.PutObjectOptions{ContentType: "text/plain"}); err != nil {
		t.Fatal(err)
	}
	_, preview, err = service.Preview(ctx, bucket, largeKey)
	if err != nil || preview.text != largeText[:maxPreviewText] || preview.note == "" {
		t.Fatalf("range preview returned %d bytes, error %v", len(preview.text), err)
	}
	if err := service.DeleteObject(ctx, bucket, largeKey); err != nil {
		t.Fatal(err)
	}
	if monitor, err := service.ServerMonitor(ctx); err != nil || len(monitor.Nodes) == 0 || monitor.Nodes[0].Endpoint == "" {
		t.Fatalf("unexpected live server monitor nodes %+v, %v", monitor.Nodes, err)
	}
	usage, err := service.Usage(ctx, bucket)
	if err != nil || usage != (Usage{Size: int64(len(content)), Objects: 1}) {
		t.Fatalf("unexpected Bucket usage %+v, %v", usage, err)
	}
	if err := session.downloadFile(ctx, bucket, key, path); err != nil {
		t.Fatal(err)
	}
	if bytes, err := os.ReadFile(path); err != nil || string(bytes) != content {
		t.Fatalf("unexpected download %q, %v", bytes, err)
	}
	if err := session.downloadFile(ctx, bucket, "missing", path); err == nil {
		t.Fatal("downloaded an absent object")
	}
	if bytes, err := os.ReadFile(path); err != nil || string(bytes) != content {
		t.Fatalf("failed download changed the destination %q, %v", bytes, err)
	}
	link, err := service.Share(ctx, bucket, key, 15)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || string(got) != content {
		t.Fatalf("unexpected signed download %d, %q, %v", response.StatusCode, got, err)
	}
	if err := service.DeleteBucket(ctx, bucket); err == nil {
		t.Fatal("non-empty Bucket was deleted")
	}
	for index := range objectPageSize + 4 {
		name := fmt.Sprintf("a%03d/item", index)
		if index%2 == 0 {
			name = fmt.Sprintf("a%03d", index)
		}
		if _, err := session.client.PutObject(ctx, bucket, name, strings.NewReader("x"), 1, minio.PutObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := service.Objects(ctx, bucket, "", "")
	if err != nil || len(first.Items) != objectPageSize || first.Next != "a099/" {
		t.Fatalf("unexpected first page length %d, cursor %q, error %v", len(first.Items), first.Next, err)
	}
	second, err := service.Objects(ctx, bucket, "", first.Next)
	if err != nil || len(second.Items) != 5 || second.Items[0].Key != "a100" || second.Next != "" {
		t.Fatalf("unexpected second page %+v, %v", second, err)
	}
	if _, err := session.client.PutObject(ctx, bucket, "extensionless", strings.NewReader("%PDF-test"), 9, minio.PutObjectOptions{ContentType: "application/pdf"}); err != nil {
		t.Fatal(err)
	}
	page, err := service.Objects(ctx, bucket, "extensionless", "")
	if err != nil || len(page.Items) != 1 || page.Items[0].Type != "application/pdf" || page.Items[0].format() != pdfFormat {
		t.Fatalf("extensionless PDF type was missing from the list: %+v, %v", page, err)
	}
	login.Bucket = bucket
	limited, err := service.Connect(ctx, login)
	if err != nil || !limited.Limited || len(limited.Buckets) != 1 {
		t.Fatalf("unexpected scoped connection %+v, %v", limited, err)
	}
	if _, err := service.Objects(ctx, "some-other-bucket", "", ""); err == nil {
		t.Fatal("operation outside the scoped Bucket was accepted")
	}
	if err := service.DeleteObject(ctx, bucket, key); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Stat(ctx, bucket, key); err == nil {
		t.Fatal("deleted object was still readable")
	}
	service.Disconnect()
	if _, err := service.Buckets(ctx); err == nil {
		t.Fatal("disconnected session still listed Buckets")
	}
}
