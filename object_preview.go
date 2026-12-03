package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"mime"
	"path"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/minio/minio-go/v7"
)

const (
	maxPreviewText   = 32 << 10
	maxPreviewImage  = 12 << 20
	maxPreviewPixels = 24_000_000
)

type objectPreview struct {
	image *ui.Bitmap
	text  string
	note  string
}

// Preview loads metadata and a bounded copy of the object data for native rendering.
func (s *Storage) Preview(ctx context.Context, bucket, key string) (Object, objectPreview, error) {
	session, err := s.current(bucket)
	if err != nil {
		return Object{}, objectPreview{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	info, err := session.client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return Object{}, objectPreview{}, session.requestError(err)
	}
	details := objectInfo(info)
	limit := previewLimit(key, details.Type)
	switch {
	case details.Size == 0:
		return details, objectPreview{note: "这个文件是空的。"}, nil
	case limit == 0:
		return details, objectPreview{note: "此文件类型暂不支持内嵌预览，可以下载后打开。"}, nil
	case limit == maxPreviewImage && details.Size > int64(limit):
		return details, objectPreview{note: "图片超过 12 MiB，下载后可查看原图。"}, nil
	}
	var opts minio.GetObjectOptions
	if details.ETag != "" {
		if err := opts.SetMatchETag(details.ETag); err != nil {
			return details, objectPreview{}, err
		}
	}
	if details.Size > int64(limit) {
		if err := opts.SetRange(0, int64(limit)-1); err != nil {
			return details, objectPreview{}, err
		}
	}
	body, _, _, err := (minio.Core{Client: session.client}).GetObject(ctx, bucket, key, opts)
	if err != nil {
		if minio.ToErrorResponse(err).Code == "PreconditionFailed" {
			return details, objectPreview{}, errors.New("文件已更新，请重新打开预览。")
		}
		return details, objectPreview{}, session.requestError(err)
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
	if err != nil {
		return details, objectPreview{}, session.requestError(err)
	}
	if limit == maxPreviewImage {
		return details, decodePreviewImage(data), nil
	}
	return details, decodePreviewText(data, details.Size > int64(limit)), nil
}

// previewLimit uses the declared format and recognizes common extensions on generic S3 objects.
func previewLimit(key, contentType string) int {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-ms-bmp":
		return maxPreviewImage
	case "application/json", "application/xml", "application/yaml", "application/x-yaml", "image/svg+xml":
		return maxPreviewText
	}
	if strings.HasPrefix(mediaType, "text/") || strings.HasSuffix(mediaType, "+json") || strings.HasSuffix(mediaType, "+xml") {
		return maxPreviewText
	}
	if mediaType != "" && mediaType != "application/octet-stream" {
		return 0
	}
	switch strings.ToLower(path.Ext(key)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return maxPreviewImage
	case "", ".txt", ".md", ".log", ".csv", ".tsv", ".json", ".jsonl", ".xml", ".svg", ".toml", ".yml", ".yaml", ".ini", ".conf", ".sql", ".html", ".htm", ".css", ".js":
		return maxPreviewText
	}
	return 0
}

// decodePreviewImage checks the dimensions before creating a bounded native bitmap.
func decodePreviewImage(data []byte) objectPreview {
	if len(data) > maxPreviewImage {
		return objectPreview{note: "图片超过 12 MiB，下载后可查看原图。"}
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return objectPreview{note: "无法解析这张图片，可以下载后尝试打开。"}
	}
	if config.Width > maxPreviewPixels/config.Height {
		return objectPreview{note: "图片像素超过预览上限，下载后可查看原图。"}
	}
	bitmap, err := ui.DecodeBitmapScaled(data, 1600)
	if err != nil {
		return objectPreview{note: "无法解析这张图片，可以下载后尝试打开。"}
	}
	return objectPreview{image: bitmap}
}

// decodePreviewText accepts UTF-8 and BOM-marked UTF-16 while leaving a truncated glyph intact.
func decodePreviewText(data []byte, partial bool) objectPreview {
	partial = partial || len(data) > maxPreviewText
	data = data[:min(len(data), maxPreviewText)]
	var text string
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		text = utf16Preview(data[2:], binary.LittleEndian, partial)
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		text = utf16Preview(data[2:], binary.BigEndian, partial)
	default:
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		if partial && len(data) > 0 {
			start := len(data) - 1
			for start > 0 && !utf8.RuneStart(data[start]) {
				start--
			}
			if !utf8.FullRune(data[start:]) {
				data = data[:start]
			}
		}
		if !utf8.Valid(data) {
			return objectPreview{note: "当前编码无法预览，可以下载后用文本编辑器打开。"}
		}
		text = string(data)
	}
	for _, r := range text {
		if unicode.IsControl(r) && !strings.ContainsRune("\t\r\n\f", r) {
			return objectPreview{note: "此对象包含二进制内容，可以下载后打开。"}
		}
	}
	if text == "" {
		return objectPreview{note: "这个文件没有可显示的文本。"}
	}
	result := objectPreview{text: text}
	if partial {
		result.note = fmt.Sprintf("仅显示前 %s，可下载查看完整文本。", formatBytes(maxPreviewText))
	}
	return result
}

// utf16Preview decodes the file's stated byte order and drops a partial trailing surrogate.
func utf16Preview(data []byte, order binary.ByteOrder, partial bool) string {
	words := make([]uint16, len(data)/2)
	for i := range words {
		words[i] = order.Uint16(data[i*2:])
	}
	if n := len(words); partial && n > 0 && words[n-1] >= 0xd800 && words[n-1] <= 0xdbff {
		words = words[:n-1]
	}
	return string(utf16.Decode(words))
}
