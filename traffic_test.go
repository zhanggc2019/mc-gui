package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

// TestTrafficCounters checks per-node aggregation and unsafe rate intervals.
func TestTrafficCounters(t *testing.T) {
	first := `
# TYPE minio_s3_traffic_received_bytes counter
minio_s3_traffic_received_bytes{server="first"} 2e3
minio_s3_traffic_received_bytes{server="second"} 1000
minio_s3_traffic_sent_bytes{server="first"} 0
minio_system_network_sent_bytes 120000
`
	second := strings.Replace(strings.Replace(first, "2e3", "3000", 1), "} 1000", "} 2000", 1)
	old, err := parseTraffic(strings.NewReader(first), trafficSources[0])
	if err != nil || trafficTotalLabel(old.received) != "2.93 KiB" || trafficTotalLabel(old.sent) != "0 B" {
		t.Fatalf("unexpected S3 counters %+v, %v", old, err)
	}
	current, err := parseTraffic(strings.NewReader(second), trafficSources[0])
	if err != nil {
		t.Fatal(err)
	}
	if rate, ok := trafficRate(old.received, current.received, 5); !ok || rate != 400 {
		t.Fatalf("unexpected average %v, valid=%v", rate, ok)
	}
	if _, ok := trafficRate(current.received, old.received, 5); ok {
		t.Fatal("counter resets cannot produce a reliable rate")
	}
	delete(current.received, `server="second"`)
	if _, ok := trafficRate(old.received, current.received, 5); ok {
		t.Fatal("missing nodes cannot be silently treated as idle")
	}
}

// TestTrafficFallback checks the v3 node scope and reports authentication errors independently.
func TestTrafficFallback(t *testing.T) {
	var denied atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("expected a signed metrics bearer request")
		}
		if denied.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Path == "/minio/v2/metrics/cluster" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path != "/minio/metrics/v3/api/requests" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		_, _ = io.WriteString(w, `minio_api_requests_traffic_received_bytes{server="node",type="s3"} 1024
minio_api_requests_traffic_sent_bytes{server="node",type="s3"} 8
minio_api_requests_traffic_received_bytes{server="node",type="internal"} 100000`)
	}))
	defer server.Close()
	endpoint, err := parseEndpoint(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	store := &Storage{session: &storageSession{endpoint: endpoint, access: "test-key", secret: "test-secret"}}
	sample, err := store.s3Traffic(t.Context())
	if err != nil || sample.cluster || trafficTotalLabel(sample.received) != "1 KiB" {
		t.Fatalf("unexpected node-scoped result %+v, %v", sample, err)
	}
	denied.Store(true)
	if _, err := store.s3Traffic(t.Context()); !errors.Is(err, errTrafficPermission) {
		t.Fatalf("expected a precise permission error, got %v", err)
	}
}

// TestLiveTraffic verifies that actual S3 uploads and downloads change the reported counters.
func TestLiveTraffic(t *testing.T) {
	endpoint := os.Getenv("MC_GUI_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("MC_GUI_TEST_ENDPOINT is unset")
	}
	store := &Storage{}
	ctx := t.Context()
	if _, err := store.Connect(ctx, Login{Endpoint: endpoint, Access: os.Getenv("MC_GUI_TEST_ACCESS"), Secret: os.Getenv("MC_GUI_TEST_SECRET")}); err != nil {
		t.Fatal(err)
	}
	session, err := store.current("")
	if err != nil {
		t.Fatal(err)
	}
	bucket, key := fmt.Sprintf("traffic-integration-%d", time.Now().UnixNano()), "data.txt"
	if err := store.CreateBucket(ctx, bucket); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = store.DeleteObject(cleanup, bucket, key)
		_ = store.DeleteBucket(cleanup, bucket)
	})
	first, err := store.s3Traffic(ctx)
	if err != nil || !first.cluster {
		t.Fatalf("real MinIO did not return cluster counters: %v", err)
	}
	payload := strings.Repeat("m", 1<<19)
	if _, err := session.client.PutObject(ctx, bucket, key, strings.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	body, _, _, err := (minio.Core{Client: session.client}).GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := io.Copy(io.Discard, body)
	body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	for range 20 {
		sample, err := store.s3Traffic(ctx)
		if err != nil {
			t.Fatal(err)
		}
		up, okUp := trafficRate(first.received, sample.received, 1)
		down, okDown := trafficRate(first.sent, sample.sent, 1)
		if okUp && okDown && up >= float64(len(payload)) && down >= float64(len(payload)) {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("MinIO did not report both upload and download traffic")
}
