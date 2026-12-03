package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/minio/minio-go/v7/pkg/signer"
)

// UsageSnapshot reads the same account-scoped usage figures as MinIO Console.
func (s *Storage) UsageSnapshot(ctx context.Context) (map[string]Usage, error) {
	session, err := s.current("")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := session.getAdmin(ctx, "/minio/admin/v3/accountinfo")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("此连接无法读取 MinIO 服务端用量。")
	}
	return decodeUsageSnapshot(io.LimitReader(resp.Body, 16<<20), session.bucket)
}

// getAdmin signs a read-only MinIO admin request for the active endpoint.
func (session *storageSession) getAdmin(ctx context.Context, route string) (*http.Response, error) {
	target := session.endpoint
	target.Path = route
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	payload := sha256.Sum256(nil)
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(payload[:]))
	req = signer.SignV4(*req, session.access, session.secret, "", "")
	client := http.Client{CheckRedirect: keepSignedOrigin}
	resp, err := client.Do(req)
	if err != nil {
		return nil, session.requestError(err)
	}
	return resp, nil
}

// keepSignedOrigin lets only the configured endpoint receive this signed request.
func keepSignedOrigin(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}

// decodeUsageSnapshot omits entries without evidence of an available measurement.
func decodeUsageSnapshot(body io.Reader, scopedBucket string) (map[string]Usage, error) {
	var payload struct {
		Buckets []struct {
			Name      string            `json:"name"`
			Size      *int64            `json:"size"`
			Objects   *int64            `json:"objects"`
			Histogram map[string]uint64 `json:"objectHistogram"`
		} `json:"Buckets"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err != nil {
		return nil, err
	}
	result := make(map[string]Usage, len(payload.Buckets))
	for _, bucket := range payload.Buckets {
		if bucket.Name == "" || (scopedBucket != "" && bucket.Name != scopedBucket) {
			continue
		}
		if bucket.Size == nil || bucket.Objects == nil || *bucket.Size < 0 || *bucket.Objects < 0 {
			continue
		}
		// An unscanned bucket can be reported as zero with a null histogram.
		if *bucket.Size == 0 && *bucket.Objects == 0 && bucket.Histogram == nil {
			continue
		}
		result[bucket.Name] = Usage{Size: *bucket.Size, Objects: *bucket.Objects}
	}
	return result, nil
}
