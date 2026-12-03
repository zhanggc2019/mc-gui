package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

const requestTimeout = 30 * time.Second
const objectPageSize = 100

type Storage struct {
	mu      sync.RWMutex
	session *storageSession
	mcPath  string
}

type storageSession struct {
	client   *minio.Client
	endpoint url.URL
	access   string
	secret   string
	bucket   string
}

type Login struct {
	Endpoint string `json:"endpoint"`
	Access   string `json:"access"`
	Secret   string `json:"secret"`
	Bucket   string `json:"bucket"`
}

type Bucket struct {
	Name    string `json:"name"`
	Created string `json:"created"`
}

type Connection struct {
	Endpoint string   `json:"endpoint"`
	Limited  bool     `json:"limited"`
	Buckets  []Bucket `json:"buckets"`
}

type Object struct {
	Key      string `json:"key"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Folder   bool   `json:"folder"`
	Type     string `json:"type"`
	ETag     string `json:"etag"`
}

type ObjectPage struct {
	Items []Object `json:"items"`
	Next  string   `json:"next"`
}

// Connect verifies the credentials before publishing the new session.
func (s *Storage) Connect(ctx context.Context, login Login) (Connection, error) {
	endpoint, err := parseEndpoint(login.Endpoint)
	if err != nil {
		return Connection{}, err
	}
	login.Access = strings.TrimSpace(login.Access)
	login.Bucket = strings.TrimSpace(login.Bucket)
	if login.Access == "" || strings.TrimSpace(login.Secret) == "" {
		return Connection{}, errors.New("请输入 Access Key 和 Secret Key。")
	}
	client, err := minio.New(endpoint.Host, &minio.Options{
		Creds: credentials.NewStaticV4(login.Access, login.Secret, ""), Secure: endpoint.Scheme == "https",
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return Connection{}, fmt.Errorf("无法使用该 S3 API 地址：%w", err)
	}
	session := &storageSession{client: client, endpoint: endpoint, access: login.Access, secret: login.Secret, bucket: login.Bucket}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var buckets []Bucket
	if login.Bucket != "" {
		if err := s3utils.CheckValidBucketNameStrict(login.Bucket); err != nil {
			return Connection{}, errors.New("指定的 Bucket 名称无效。")
		}
		// Listing one entry also supports credentials scoped to s3:ListBucket.
		for entry := range client.ListObjectsIter(ctx, login.Bucket, minio.ListObjectsOptions{MaxKeys: 1}) {
			if entry.Err != nil {
				return Connection{}, session.requestError(entry.Err)
			}
			break
		}
		buckets = []Bucket{{Name: login.Bucket}}
	} else {
		buckets, err = session.buckets(ctx)
		if err != nil {
			return Connection{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Connection{}, session.requestError(err)
	}
	s.mu.Lock()
	s.session = session
	s.mu.Unlock()
	return Connection{Endpoint: endpoint.String(), Limited: login.Bucket != "", Buckets: buckets}, nil
}

// Disconnect forgets the credentials for subsequent requests.
func (s *Storage) Disconnect() {
	s.mu.Lock()
	s.session = nil
	s.mu.Unlock()
}

// current returns the active session and enforces single-Bucket scope.
func (s *Storage) current(bucket string) (*storageSession, error) {
	s.mu.RLock()
	session := s.session
	s.mu.RUnlock()
	if session == nil {
		return nil, errors.New("请先连接 MinIO。")
	}
	if bucket != "" && session.bucket != "" && session.bucket != bucket {
		return nil, errors.New("当前连接仅可操作登录时指定的 Bucket。")
	}
	return session, nil
}

// parseEndpoint accepts an HTTP(S) S3 API origin without credentials or a path.
func parseEndpoint(value string) (url.URL, error) {
	target, err := url.Parse(strings.TrimSpace(value))
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") ||
		target.Hostname() == "" || target.User != nil || target.ForceQuery || target.RawQuery != "" ||
		target.Fragment != "" || (target.EscapedPath() != "" && target.EscapedPath() != "/") {
		return url.URL{}, errors.New("请输入 S3 API 地址，例如 https://minio.example.com:9000。")
	}
	return url.URL{Scheme: target.Scheme, Host: target.Host}, nil
}

// requestError translates common S3 failures and removes session secrets.
func (s *storageSession) requestError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("请求超时，请检查网络和 S3 API 地址。")
	}
	switch minio.ToErrorResponse(err).Code {
	case "AccessDenied":
		return errors.New("权限不足，请检查此账号的 Bucket 或对象访问权限。")
	case "InvalidAccessKeyId", "SignatureDoesNotMatch":
		return errors.New("认证失败，请检查 Access Key 和 Secret Key。")
	case "NoSuchBucket":
		return errors.New("指定的 Bucket 不存在。")
	case "NoSuchKey", "NotFound":
		return errors.New("对象不存在，可能已被移动或删除。")
	case "BucketAlreadyOwnedByYou", "BucketAlreadyExists":
		return errors.New("此 Bucket 名称已被使用。")
	case "BucketNotEmpty":
		return errors.New("只能删除已清空的 Bucket。历史版本也需要清空。")
	case "PreconditionFailed":
		return errors.New("此位置已有同名对象，上传已停止。")
	}
	message := err.Error()
	userinfo := url.UserPassword(s.access, s.secret)
	for _, sensitive := range []string{userinfo.String(), url.QueryEscape(s.secret), s.secret} {
		if sensitive != "" {
			message = strings.ReplaceAll(message, sensitive, "[已隐藏]")
		}
	}
	return errors.New(message)
}

// buckets returns either the configured Bucket or all Buckets visible to the account.
func (s *storageSession) buckets(ctx context.Context) ([]Bucket, error) {
	if s.bucket != "" {
		return []Bucket{{Name: s.bucket}}, nil
	}
	entries, err := s.client.ListBuckets(ctx)
	if err != nil {
		return nil, s.requestError(err)
	}
	buckets := make([]Bucket, 0, len(entries))
	for _, entry := range entries {
		buckets = append(buckets, Bucket{Name: entry.Name, Created: dateString(entry.CreationDate)})
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Name < buckets[j].Name })
	return buckets, nil
}

// Buckets refreshes the connected account's Bucket list.
func (s *Storage) Buckets(ctx context.Context) ([]Bucket, error) {
	session, err := s.current("")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	return session.buckets(ctx)
}

// CreateBucket creates an empty Bucket with the specified name.
func (s *Storage) CreateBucket(ctx context.Context, bucket string) error {
	session, err := s.current(bucket)
	if err != nil {
		return err
	}
	if session.bucket != "" {
		return errors.New("创建 Bucket 需要使用服务器连接。")
	}
	if err := validateBucketName(bucket); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := session.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		return session.requestError(err)
	}
	return nil
}

// validateBucketName checks the same S3 naming rules before making a bucket request.
func validateBucketName(bucket string) error {
	if s3utils.CheckValidBucketNameStrict(bucket) != nil {
		return errors.New("Bucket 名称需为 3–63 个字符，可用小写字母、数字、短横线和点。")
	}
	return nil
}

// DeleteBucket removes an empty Bucket without forcing object deletion.
func (s *Storage) DeleteBucket(ctx context.Context, bucket string) error {
	session, err := s.current(bucket)
	if err != nil {
		return err
	}
	if session.bucket != "" {
		return errors.New("删除 Bucket 需要使用服务器连接。")
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := session.client.RemoveBucket(ctx, bucket); err != nil {
		return session.requestError(err)
	}
	return nil
}

// Objects lists one directory level using the last returned S3 key as its cursor.
func (s *Storage) Objects(ctx context.Context, bucket, prefix, after string) (ObjectPage, error) {
	session, err := s.current(bucket)
	if err != nil {
		return ObjectPage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	options := minio.ListObjectsOptions{Prefix: prefix, StartAfter: after, MaxKeys: objectPageSize + 1, WithMetadata: true}
	page, err := session.objectPage(ctx, bucket, options)
	if err != nil && ctx.Err() == nil {
		// Servers that reject MinIO's metadata option can still serve a normal S3 list.
		switch minio.ToErrorResponse(err).Code {
		case "AccessDenied", "NotImplemented", "InvalidArgument", "InvalidRequest", "UnsupportedOperation":
			options.WithMetadata = false
			page, err = session.objectPage(ctx, bucket, options)
		}
	}
	if err != nil {
		return ObjectPage{}, session.requestError(err)
	}
	return page, nil
}

// objectPage collects and sorts one level without counting its folder marker as a row.
func (s *storageSession) objectPage(ctx context.Context, bucket string, options minio.ListObjectsOptions) (ObjectPage, error) {
	page := ObjectPage{Items: make([]Object, 0, objectPageSize+1)}
	for entry := range s.client.ListObjectsIter(ctx, bucket, options) {
		if entry.Err != nil {
			return ObjectPage{}, entry.Err
		}
		if entry.Key == options.Prefix && entry.Size == 0 {
			continue // The marker for the current folder is not a child object.
		}
		page.Items = append(page.Items, objectInfo(entry))
		if len(page.Items) == objectPageSize+1 {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return ObjectPage{}, err
	}
	// The S3 SDK yields contents before common prefixes from the same response.
	slices.SortFunc(page.Items, func(a, b Object) int { return strings.Compare(a.Key, b.Key) })
	if len(page.Items) > objectPageSize {
		page.Next = page.Items[objectPageSize-1].Key
		page.Items = page.Items[:objectPageSize]
	}
	return page, nil
}

// FolderUsage totals the current objects below a directory prefix without downloading them.
func (s *Storage) FolderUsage(ctx context.Context, bucket, prefix string) (Usage, error) {
	if !strings.HasSuffix(prefix, "/") {
		return Usage{}, errors.New("目录前缀必须以 / 结尾。")
	}
	session, err := s.current(bucket)
	if err != nil {
		return Usage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var usage Usage
	for entry := range session.client.ListObjectsIter(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if entry.Err != nil {
			return Usage{}, session.requestError(entry.Err)
		}
		if entry.Size == 0 && strings.HasSuffix(entry.Key, "/") {
			continue // S3 uses zero-byte objects ending in / as folder markers.
		}
		usage.Size += entry.Size
		usage.Objects++
	}
	if err := ctx.Err(); err != nil {
		return Usage{}, session.requestError(err)
	}
	return usage, nil
}

// dateString omits timestamps for S3 common prefixes.
func dateString(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339)
}

// objectInfo maps S3 metadata and distinguishes virtual folders from stored objects.
func objectInfo(info minio.ObjectInfo) Object {
	contentType := info.ContentType
	if contentType == "" {
		for key, value := range info.UserMetadata {
			if strings.EqualFold(key, "content-type") {
				contentType = value
				break
			}
		}
	}
	return Object{
		Key: info.Key, Size: info.Size, Modified: dateString(info.LastModified),
		Folder: strings.HasSuffix(info.Key, "/") && info.LastModified.IsZero(),
		Type:   contentType, ETag: info.ETag,
	}
}

// Stat reads metadata for the exact object key.
func (s *Storage) Stat(ctx context.Context, bucket, key string) (Object, error) {
	session, err := s.current(bucket)
	if err != nil {
		return Object{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	info, err := session.client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return Object{}, session.requestError(err)
	}
	return objectInfo(info), nil
}

// DeleteObject deletes the current object or adds a delete marker in a versioned Bucket.
func (s *Storage) DeleteObject(ctx context.Context, bucket, key string) error {
	session, err := s.current(bucket)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := session.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return session.requestError(err)
	}
	return nil
}

// ObjectURL builds an unsigned path-style object address without cleaning the S3 key.
func (s *Storage) ObjectURL(bucket, key string) (string, error) {
	session, err := s.current(bucket)
	if err != nil {
		return "", err
	}
	if bucket == "" || key == "" {
		return "", errors.New("请先选择一个文件。")
	}
	target := session.endpoint
	target.Path = "/" + bucket + "/" + key
	return target.String(), nil
}

// Share issues a temporary read link without changing the Bucket's access policy.
func (s *Storage) Share(ctx context.Context, bucket, key string, minutes int) (string, error) {
	if minutes != 15 && minutes != 60 && minutes != 1440 {
		return "", errors.New("请选择有效的链接时长。")
	}
	session, err := s.current(bucket)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	link, err := session.client.PresignedGetObject(ctx, bucket, key, time.Duration(minutes)*time.Minute, nil)
	if err != nil {
		return "", session.requestError(err)
	}
	return link.String(), nil
}

// uploadFile sends a local file and uses a server-side condition to avoid overwriting.
func (s *storageSession) uploadFile(ctx context.Context, bucket, prefix, file string) error {
	options := minio.PutObjectOptions{}
	options.SetMatchETagExcept("*")
	_, err := s.client.FPutObject(ctx, bucket, prefix+filepath.Base(file), file, options)
	if err != nil {
		return s.requestError(err)
	}
	return nil
}
