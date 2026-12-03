package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestServerMonitor checks the signed endpoint, metric shape and read permission errors.
func TestServerMonitor(t *testing.T) {
	var denied atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/minio/admin/v3/info" ||
			!strings.Contains(r.Header.Get("Authorization"), "Credential=test-key/") {
			t.Errorf("unexpected admin request %s %s", r.Method, r.URL.Path)
		}
		if denied.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, `{
			"mode":"online","buckets":{"count":121},"objects":{"count":9},"usage":{"size":2048},
			"backend":{"backendType":"Erasure","onlineDisks":2,"offlineDisks":1,"standardSCParity":1},
			"servers":[
				{"endpoint":"a:9000","state":"online","uptime":123,"network":{"a":"online","b":"offline"},"drives":[{"state":"ok","healing":true}]},
				{"endpoint":"b:9000","state":"offline"},
				{"endpoint":"c:9000","state":"draining"}
			]
		}`)
	}))
	defer server.Close()
	endpoint, err := parseEndpoint(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	store := &Storage{session: &storageSession{endpoint: endpoint, access: "test-key", secret: "test-secret"}}
	info, err := store.ServerMonitor(t.Context())
	if err != nil || len(info.Nodes) != 3 || measureLabel(info.Buckets, false) != "121" || measureLabel(info.Usage, true) != "2 KiB" {
		t.Fatalf("unexpected monitor result: %+v, %v", info, err)
	}
	nodes, disks, healing := summarizeMonitor(info)
	if nodes != (monitorStates{online: 1, offline: 1, other: 1}) || disks != (monitorStates{online: 2, offline: 1}) || healing != 1 {
		t.Fatalf("unexpected cluster summary: %+v %+v %d", nodes, disks, healing)
	}
	denied.Store(true)
	if _, err := store.ServerMonitor(t.Context()); err == nil || !strings.Contains(err.Error(), "admin:ServerInfo") {
		t.Fatalf("expected a clear permission error, got %v", err)
	}
}
