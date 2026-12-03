package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errTrafficUnavailable = errors.New("当前 MinIO 未提供可读取的 S3 流量指标。")
var errTrafficPermission = errors.New("服务端拒绝读取流量，请检查账号的 admin:Prometheus 权限及网关设置。")

// The legacy cluster endpoint caches its network counters for ten seconds.
const trafficInterval = 12 * time.Second

type trafficSource struct {
	path, received, sent string
	cluster              bool
}

var trafficSources = [...]trafficSource{
	{"/minio/v2/metrics/cluster", "minio_s3_traffic_received_bytes", "minio_s3_traffic_sent_bytes", true},
	{"/minio/metrics/v3/api/requests", "minio_api_requests_traffic_received_bytes", "minio_api_requests_traffic_sent_bytes", false},
}

type trafficSample struct {
	at       time.Time
	received map[string]float64
	sent     map[string]float64
	cluster  bool
}

// s3Traffic reads reported S3 counters, preferring the cluster endpoint for a multi-node connection.
func (s *Storage) s3Traffic(ctx context.Context) (trafficSample, error) {
	session, err := s.current("")
	if err != nil {
		return trafficSample{}, err
	}
	client := http.Client{CheckRedirect: keepSignedOrigin}
	token := prometheusToken(session.access, session.secret, time.Now())
	denied := false
	busyStatus := 0
	for _, source := range trafficSources {
		sample, status, err := session.readTraffic(ctx, &client, source, token)
		if err != nil {
			return trafficSample{}, err
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			denied = true
		}
		if status >= http.StatusInternalServerError && status != http.StatusNotImplemented {
			busyStatus = status
		}
		if len(sample.received)+len(sample.sent) > 0 {
			return sample, nil
		}
	}
	if busyStatus != 0 {
		return trafficSample{}, fmt.Errorf("读取流量暂时失败（HTTP %d），将继续采样。", busyStatus)
	}
	if denied {
		return trafficSample{}, errTrafficPermission
	}
	return trafficSample{}, errTrafficUnavailable
}

// readTraffic fetches one bounded Prometheus snapshot from the configured MinIO origin.
func (s *storageSession) readTraffic(parent context.Context, client *http.Client, source trafficSource, token string) (trafficSample, int, error) {
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	target := s.endpoint
	target.Path = source.path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return trafficSample{}, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return trafficSample{}, 0, s.requestError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return trafficSample{}, resp.StatusCode, nil
	}
	sample, err := parseTraffic(resp.Body, source)
	sample.at = time.Now()
	return sample, resp.StatusCode, err
}

// prometheusToken signs the standard MinIO metrics claims with the current connection only.
func prometheusToken(accessKey, secretKey string, now time.Time) string {
	claims := struct {
		Issuer  string `json:"iss"`
		Subject string `json:"sub"`
		Expiry  int64  `json:"exp"`
	}{"prometheus", accessKey, now.Add(2 * time.Minute).Unix()}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS512","typ":"JWT"}`))
	payload, _ := json.Marshal(claims)
	message := header + "." + base64.RawURLEncoding.EncodeToString(payload)
	signature := hmac.New(sha512.New, []byte(secretKey))
	_, _ = io.WriteString(signature, message)
	return message + "." + base64.RawURLEncoding.EncodeToString(signature.Sum(nil))
}

// parseTraffic reads only S3 traffic counters and retains series identities for rate calculation.
func parseTraffic(body io.Reader, source trafficSource) (trafficSample, error) {
	sample := trafficSample{cluster: source.cluster, received: make(map[string]float64), sent: make(map[string]float64)}
	limited := &io.LimitedReader{R: body, N: (8 << 20) + 1}
	lines := bufio.NewScanner(limited)
	lines.Buffer(make([]byte, 4096), 256<<10)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		end := strings.IndexAny(line, "{ \t")
		if end < 0 {
			continue
		}
		var values map[string]float64
		switch line[:end] {
		case source.received:
			values = sample.received
		case source.sent:
			values = sample.sent
		default:
			continue
		}
		key := ""
		if line[end] == '{' {
			closeLabels := strings.LastIndexByte(line, '}')
			if closeLabels <= end {
				continue
			}
			key, end = line[end+1:closeLabels], closeLabels+1
		}
		if !source.cluster && strings.Contains(key, "type=\"") && !strings.Contains(key, "type=\"s3\"") {
			continue
		}
		fields := strings.Fields(line[end:])
		if len(fields) == 0 {
			continue
		}
		value, err := strconv.ParseFloat(fields[0], 64)
		if err == nil && value >= 0 && !math.IsInf(value, 0) {
			values[key] = value
		}
	}
	if err := lines.Err(); err != nil {
		return trafficSample{}, err
	}
	if limited.N <= 0 {
		return trafficSample{}, errors.New("流量指标响应超出读取上限。")
	}
	return sample, nil
}

// trafficRate uses matching series only and suppresses a rate across a restart or node change.
func trafficRate(previous, current map[string]float64, seconds float64) (float64, bool) {
	if seconds <= 0 || len(previous) == 0 || len(previous) != len(current) {
		return 0, false
	}
	var total float64
	for key, value := range current {
		old, ok := previous[key]
		if !ok || value < old {
			return 0, false
		}
		total += value - old
	}
	return total / seconds, true
}
