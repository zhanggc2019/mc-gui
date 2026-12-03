package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type serverMonitor struct {
	Mode    string         `json:"mode"`
	Buckets monitorMeasure `json:"buckets"`
	Objects monitorMeasure `json:"objects"`
	Usage   monitorMeasure `json:"usage"`
	Backend monitorBackend `json:"backend"`
	Nodes   []monitorNode  `json:"servers"`
}

type monitorMeasure struct {
	Count *int64 `json:"count"`
	Size  *int64 `json:"size"`
	Error string `json:"error"`
}

type monitorBackend struct {
	Type           string `json:"backendType"`
	OnlineDisks    *int   `json:"onlineDisks"`
	OfflineDisks   *int   `json:"offlineDisks"`
	StandardParity *int   `json:"standardSCParity"`
	ReducedParity  *int   `json:"rrSCParity"`
}

type monitorNode struct {
	Endpoint string            `json:"endpoint"`
	State    string            `json:"state"`
	Uptime   *int64            `json:"uptime"`
	Version  string            `json:"version"`
	Network  map[string]string `json:"network"`
	Drives   []monitorDrive    `json:"drives"`
}

type monitorDrive struct {
	State   string `json:"state"`
	Healing bool   `json:"healing"`
}

type monitorStates struct {
	online  int
	offline int
	other   int
}

// ServerMonitor reads cluster and node information using the current MinIO account.
func (s *Storage) ServerMonitor(ctx context.Context) (serverMonitor, error) {
	session, err := s.current("")
	if err != nil {
		return serverMonitor{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	resp, err := session.getAdmin(ctx, "/minio/admin/v3/info")
	if err != nil {
		return serverMonitor{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return serverMonitor{}, errors.New("服务端拒绝读取监控。请检查当前账号是否拥有 admin:ServerInfo 权限。")
	case http.StatusNotFound, http.StatusNotImplemented, http.StatusMethodNotAllowed:
		return serverMonitor{}, errors.New("当前地址未提供 MinIO 管理接口。请检查 API 地址和网关配置。")
	case http.StatusOK:
	default:
		return serverMonitor{}, fmt.Errorf("无法读取服务端监控（HTTP %d）。", resp.StatusCode)
	}
	var monitor serverMonitor
	err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&monitor)
	if err != nil || (monitor.Mode == "" && monitor.Nodes == nil && monitor.Buckets.Count == nil) {
		return serverMonitor{}, errors.New("当前地址没有返回可识别的 MinIO 监控数据。")
	}
	return monitor, nil
}

// add distinguishes known outages from states such as initialization or maintenance.
func (t *monitorStates) add(state string) {
	switch strings.ToLower(state) {
	case "online", "ok":
		t.online++
	case "offline", "unavailable", "missing":
		t.offline++
	default:
		t.other++
	}
}

// summarizeMonitor counts nodes and prefers server-reported disk totals when present.
func summarizeMonitor(info serverMonitor) (nodes, disks monitorStates, healing int) {
	for _, node := range info.Nodes {
		nodes.add(node.State)
		for _, drive := range node.Drives {
			disks.add(drive.State)
			if drive.Healing {
				healing++
			}
		}
	}
	if info.Backend.OnlineDisks != nil && info.Backend.OfflineDisks != nil {
		disks = monitorStates{online: *info.Backend.OnlineDisks, offline: *info.Backend.OfflineDisks}
	}
	return nodes, disks, healing
}
