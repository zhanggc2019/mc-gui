package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/s3utils"
	"github.com/minio/minio-go/v7/pkg/signer"
)

type bucketTransferResult struct {
	copied, moved, skipped, failed int64
	firstError                     string
}

type objectTransferResult struct {
	key                    string
	copied, moved, skipped bool
	err                    error
}

// TransferBucket copies current objects by key within one connection, with bounded concurrency.
func (s *Storage) TransferBucket(ctx context.Context, source, target string, move bool, progress func(bucketTransferResult)) (bucketTransferResult, error) {
	var summary bucketTransferResult
	if source == target || target == "" || source == "" {
		return summary, errors.New("请选择不同的源 Bucket 和目标 Bucket。")
	}
	session, err := s.current(source)
	if err != nil {
		return summary, err
	}
	if session.bucket != "" {
		return summary, errors.New("单 Bucket 连接无法进行跨 Bucket 传输。")
	}
	region := ""
	if move {
		region, err = session.client.GetBucketLocation(ctx, source)
		if err != nil {
			return summary, session.requestError(err)
		}
	}
	const parallel = 4
	objects := make(chan minio.ObjectInfo, parallel)
	results := make(chan objectTransferResult, parallel)
	listing := make(chan error, 1)
	go func() {
		defer close(objects)
		for item := range session.client.ListObjectsIter(ctx, source, minio.ListObjectsOptions{Recursive: true}) {
			if item.Err != nil {
				listing <- item.Err
				return
			}
			select {
			case objects <- item:
			case <-ctx.Done():
				listing <- ctx.Err()
				return
			}
		}
		listing <- ctx.Err()
	}()
	var workers sync.WaitGroup
	for range parallel {
		workers.Go(func() {
			for item := range objects {
				if ctx.Err() != nil {
					return
				}
				results <- session.transferObject(ctx, source, target, region, item, move)
			}
		})
	}
	go func() {
		workers.Wait()
		close(results)
	}()
	var lastUpdate time.Time
	for result := range results {
		if result.copied {
			summary.copied++
		}
		if result.moved {
			summary.moved++
		}
		if result.skipped {
			summary.skipped++
		}
		if result.err != nil && ctx.Err() == nil {
			summary.failed++
			if summary.firstError == "" {
				summary.firstError = fmt.Sprintf("%s：%s", result.key, result.err)
			}
		}
		if progress != nil && time.Since(lastUpdate) >= 300*time.Millisecond {
			progress(summary)
			lastUpdate = time.Now()
		}
	}
	if err := <-listing; err != nil && ctx.Err() == nil {
		return summary, session.requestError(err)
	}
	return summary, ctx.Err()
}

// transferObject protects the target key and verifies both copies before removing the source.
func (s *storageSession) transferObject(ctx context.Context, source, target, region string, listed minio.ObjectInfo, move bool) objectTransferResult {
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	result := objectTransferResult{key: listed.Key}
	info, err := s.client.StatObject(ctx, source, listed.Key, minio.StatObjectOptions{})
	if err != nil {
		result.err = s.requestError(err)
		return result
	}
	if info.ETag == "" || info.ETag != listed.ETag || !info.LastModified.Truncate(time.Second).Equal(listed.LastModified.Truncate(time.Second)) {
		result.err = errors.New("源对象在列出后发生变化，已保留。")
		return result
	}
	if _, err := s.client.StatObject(ctx, target, info.Key, minio.StatObjectOptions{}); err == nil {
		result.skipped = true
		return result
	} else if code := minio.ToErrorResponse(err).Code; code != "NoSuchKey" && code != "NotFound" {
		result.err = fmt.Errorf("无法检查目标对象：%w", s.requestError(err))
		return result
	}
	upload, err := s.copyObjectWithoutOverwrite(ctx, source, target, info)
	if err != nil {
		switch minio.ToErrorResponse(err).Code {
		case "PreconditionFailed", "ConditionalRequestConflict":
			if _, statErr := s.client.StatObject(ctx, target, info.Key, minio.StatObjectOptions{}); statErr == nil {
				result.skipped = true
				return result
			}
			result.err = errors.New("对象在复制期间发生变化，已停止处理此对象。")
		default:
			result.err = s.requestError(err)
		}
		return result
	}
	result.copied = true
	if !move || ctx.Err() != nil {
		return result
	}
	destination, err := s.client.StatObject(ctx, target, info.Key, minio.StatObjectOptions{})
	if err != nil || upload.ETag == "" || destination.ETag != upload.ETag || destination.Size != info.Size || (upload.VersionID != "" && destination.VersionID != upload.VersionID) {
		result.err = errors.New("无法校验目标对象，已保留源对象。")
		return result
	}
	current, err := s.client.StatObject(ctx, source, info.Key, minio.StatObjectOptions{})
	if err != nil || current.ETag != info.ETag || current.VersionID != info.VersionID || !current.LastModified.Equal(info.LastModified) {
		result.err = errors.New("源对象已变化或无法复核，已停止删除。")
		return result
	}
	if err := s.deleteTransferredObject(ctx, source, region, current); err != nil {
		result.err = err
		return result
	}
	result.moved = true
	return result
}

// copyObjectWithoutOverwrite commits with If-None-Match and copies nonempty data inside the server.
func (s *storageSession) copyObjectWithoutOverwrite(ctx context.Context, source, target string, info minio.ObjectInfo) (minio.UploadInfo, error) {
	core := minio.Core{Client: s.client}
	opts := minio.PutObjectOptions{
		ContentType: info.ContentType, ContentEncoding: info.ContentEncoding, Expires: info.Expires,
		ContentDisposition: info.Metadata.Get("Content-Disposition"), ContentLanguage: info.Metadata.Get("Content-Language"),
		CacheControl: info.Metadata.Get("Cache-Control"), UserMetadata: info.UserMetadata,
	}
	if info.UserTagCount > 0 {
		objectTags, err := s.client.GetObjectTagging(ctx, source, info.Key, minio.GetObjectTaggingOptions{VersionID: info.VersionID})
		if err != nil {
			return minio.UploadInfo{}, err
		}
		opts.UserTags = objectTags.ToMap()
	}
	var commit minio.PutObjectOptions
	commit.SetMatchETagExcept("*")
	if info.Size == 0 {
		opts.SetMatchETagExcept("*")
		opts.DisableMultipart = true
		return s.client.PutObject(ctx, target, info.Key, strings.NewReader(""), 0, opts)
	}
	partSize := max(int64(1<<30), (info.Size-1)/10_000+1)
	if partSize > 5<<30 {
		return minio.UploadInfo{}, errors.New("此对象超过 S3 分段复制的大小上限。")
	}
	uploadID, err := core.NewMultipartUpload(ctx, target, info.Key, opts)
	if err != nil {
		return minio.UploadInfo{}, err
	}
	committed := false
	defer func() {
		if !committed {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
			defer cancel()
			_ = core.AbortMultipartUpload(cleanup, target, info.Key, uploadID)
		}
	}()
	sourceKey := s3utils.EncodePath(source + "/" + info.Key)
	if info.VersionID != "" {
		sourceKey += "?versionId=" + url.QueryEscape(info.VersionID)
	}
	headers := map[string]string{"x-amz-copy-source": sourceKey, "x-amz-copy-source-if-match": `"` + info.ETag + `"`}
	parts := make([]minio.CompletePart, 0, (info.Size-1)/partSize+1)
	for offset := int64(0); offset < info.Size; offset += partSize {
		length := min(partSize, info.Size-offset)
		if info.Size <= partSize {
			length = -1 // Copy the entire source without a range, including small files.
		}
		part, err := core.CopyObjectPart(ctx, source, info.Key, target, info.Key, uploadID, len(parts)+1, offset, length, headers)
		if err != nil {
			return minio.UploadInfo{}, err
		}
		parts = append(parts, part)
	}
	upload, err := core.CompleteMultipartUpload(ctx, target, info.Key, uploadID, parts, commit)
	committed = err == nil
	return upload, err
}

// deleteTransferredObject requests conditional deletion on servers that support it.
func (s *storageSession) deleteTransferredObject(ctx context.Context, bucket, region string, info minio.ObjectInfo) error {
	target := s.endpoint
	target.Path = "/" + bucket + "/" + info.Key
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target.String(), nil)
	if err != nil {
		return s.requestError(err)
	}
	payload := sha256.Sum256(nil)
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(payload[:]))
	req.Header.Set("If-Match", `"`+info.ETag+`"`)
	client := http.Client{CheckRedirect: keepSignedOrigin}
	resp, err := client.Do(signer.SignV4(*req, s.access, s.secret, "", region))
	if err != nil {
		return s.requestError(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusPreconditionFailed, http.StatusConflict:
		return errors.New("源对象在删除前发生变化，已保留。")
	default:
		return fmt.Errorf("删除源对象失败（HTTP %d），目标副本已保留。", resp.StatusCode)
	}
}
