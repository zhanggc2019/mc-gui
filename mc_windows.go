package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/minio/minio-go/v7/pkg/s3utils"
)

type Usage struct {
	Size    int64 `json:"size"`
	Objects int64 `json:"objects"`
}

// Usage runs mc du for the current versions of objects in one Bucket.
func (s *Storage) Usage(ctx context.Context, bucket string) (Usage, error) {
	session, err := s.current(bucket)
	if err != nil {
		return Usage{}, err
	}
	if err := s3utils.CheckValidBucketNameStrict(bucket); err != nil {
		return Usage{}, errors.New("Bucket 名称无效。")
	}
	if _, err := os.Stat(s.mcPath); err != nil {
		return Usage{}, errors.New("无法读取 mc.exe。请将它与桌面客户端放在同一目录。")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	config, err := os.MkdirTemp("", "mc-gui-config-")
	if err != nil {
		return Usage{}, err
	}
	defer os.RemoveAll(config)
	const alias = "mcguisession"
	cmd := exec.CommandContext(ctx, s.mcPath, "--config-dir", config, "--json", "--quiet",
		"--no-color", "--disable-pager", "du", alias+"/"+bucket)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Env = mcEnvironment(cmd.Environ(), session, alias)
	output, runErr := cmd.CombinedOutput()
	if err := ctx.Err(); err != nil {
		return Usage{}, session.requestError(err)
	}
	return parseUsage(output, runErr, session)
}

// mcEnvironment isolates the alias and supplies credentials without saving a profile.
func mcEnvironment(inherited []string, session *storageSession, alias string) []string {
	env := make([]string, 0, len(inherited)+1)
	for _, variable := range inherited {
		if !strings.HasPrefix(strings.ToUpper(variable), "MC_") {
			env = append(env, variable)
		}
	}
	target := session.endpoint
	target.User = url.UserPassword(session.access, session.secret)
	return append(env, "MC_HOST_"+alias+"="+target.String())
}

// parseUsage reads mc's line-delimited JSON and preserves errors from a partial scan.
func parseUsage(output []byte, runErr error, session *storageSession) (Usage, error) {
	var result Usage
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		var row struct {
			Status  string `json:"status"`
			Size    *int64 `json:"size"`
			Objects int64  `json:"objects"`
			Error   struct {
				Message string `json:"message"`
				Cause   struct {
					Message string `json:"message"`
				} `json:"cause"`
			} `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return Usage{}, errors.New("无法读取 mc du 的 JSON 输出。")
		}
		if row.Status == "error" {
			return Usage{}, session.requestError(errors.New(strings.TrimSpace(row.Error.Message + " " + row.Error.Cause.Message)))
		}
		if row.Status != "success" || row.Size == nil || *row.Size < 0 || row.Objects < 0 {
			return Usage{}, errors.New("mc du 返回了无法识别的容量结果。")
		}
		result = Usage{Size: *row.Size, Objects: row.Objects}
	}
	if err := scanner.Err(); err != nil {
		return Usage{}, err
	}
	if runErr != nil {
		return Usage{}, errors.New("mc du 执行失败，请检查 mc.exe 和连接。")
	}
	return result, nil
}
