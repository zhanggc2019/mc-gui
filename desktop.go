package main

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/minio/minio-go/v7"
)

const transferTimeout = 2 * time.Hour

// Upload uses the native file picker and uploads the file to the current folder.
func (s *Storage) Upload(ctx context.Context, parent *mygo.Window, bucket, prefix string) (bool, error) {
	session, err := s.current(bucket)
	if err != nil {
		return false, err
	}
	files, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: parent, Title: "选择要上传的文件",
	})
	if err != nil || len(files) == 0 {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	if err := session.uploadFile(ctx, bucket, prefix, files[0]); err != nil {
		return false, err
	}
	return true, nil
}

// Download uses the native save dialog and publishes the file after a complete transfer.
func (s *Storage) Download(ctx context.Context, parent *mygo.Window, bucket, key string) (bool, error) {
	session, err := s.current(bucket)
	if err != nil {
		return false, err
	}
	name := strings.Map(func(ch rune) rune {
		if ch < 32 || strings.ContainsRune(`<>:"/\|?*`, ch) {
			return '_'
		}
		return ch
	}, path.Base(key))
	name = strings.TrimRight(name, ". ")
	if name == "" || !filepath.IsLocal(name) {
		name = "download"
	}
	destination, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent: parent, Title: "保存对象到本机", DefaultPath: name,
	})
	if err != nil || destination == "" {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	if err := session.downloadFile(ctx, bucket, key, destination); err != nil {
		return false, err
	}
	return true, nil
}

// downloadFile stages the transfer beside the destination to preserve any existing file on failure.
func (s *storageSession) downloadFile(ctx context.Context, bucket, key, destination string) error {
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".mc-gui-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	tempFile := filepath.Join(stage, "object")
	if err := s.client.FGetObject(ctx, bucket, key, tempFile, minio.GetObjectOptions{}); err != nil {
		return s.requestError(err)
	}
	if err := ctx.Err(); err != nil {
		return s.requestError(err)
	}
	return os.Rename(tempFile, destination)
}
