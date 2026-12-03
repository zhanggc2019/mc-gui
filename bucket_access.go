package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
)

const (
	privateAccess   = "私有（默认）"
	readOnlyAccess  = "匿名只读"
	writeOnlyAccess = "匿名只写"
	readWriteAccess = "公开读写"
	customAccess    = "自定义 JSON"
)

var bucketAccessChoices = []string{privateAccess, readOnlyAccess, writeOnlyAccess, readWriteAccess, customAccess}

type bucketAccessStatement struct {
	Effect    string              `json:"Effect"`
	Principal map[string][]string `json:"Principal"`
	Action    []string            `json:"Action"`
	Resource  string              `json:"Resource"`
}

// bucketAccessPolicy builds a least-privilege anonymous preset or validates a custom policy.
func bucketAccessPolicy(bucket, access, custom string) (string, error) {
	if err := validateBucketName(bucket); err != nil {
		return "", err
	}
	if access == privateAccess || access == "" {
		return "", nil
	}
	if access == customAccess {
		return validateCustomBucketPolicy(custom)
	}
	policy := struct {
		Version   string                  `json:"Version"`
		Statement []bucketAccessStatement `json:"Statement"`
	}{Version: "2012-10-17"}
	arn := "arn:aws:s3:::" + bucket
	principal := map[string][]string{"AWS": {"*"}}
	var objectActions []string
	switch access {
	case readOnlyAccess, readWriteAccess:
		policy.Statement = append(policy.Statement, bucketAccessStatement{"Allow", principal, []string{"s3:ListBucket"}, arn})
		objectActions = append(objectActions, "s3:GetObject")
	case writeOnlyAccess:
	default:
		return "", errors.New("请选择 Bucket 访问策略。")
	}
	if access == writeOnlyAccess || access == readWriteAccess {
		objectActions = append(objectActions, "s3:PutObject")
	}
	policy.Statement = append(policy.Statement, bucketAccessStatement{"Allow", principal, objectActions, arn + "/*"})
	encoded, err := json.MarshalIndent(policy, "", "  ")
	return string(encoded), err
}

// validateCustomBucketPolicy catches input errors before creating a bucket and leaves full policy validation to MinIO.
func validateCustomBucketPolicy(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("请输入 Bucket Policy 的 JSON。")
	}
	var doc struct {
		Statement json.RawMessage `json:"Statement"`
	}
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		return "", errors.New("策略必须是有效的 JSON 对象。")
	}
	statement := bytes.TrimSpace(doc.Statement)
	if len(statement) == 0 {
		return "", errors.New("策略需要包含 Statement 对象或数组。")
	}
	var statements []map[string]json.RawMessage
	if statement[0] == '{' {
		statement = append(append([]byte{'['}, statement...), ']')
	}
	if err := json.Unmarshal(statement, &statements); err != nil || len(statements) == 0 {
		return "", errors.New("Statement 至少需要一条策略语句。")
	}
	for _, item := range statements {
		if len(item) == 0 {
			return "", errors.New("Statement 中的策略语句不能为空。")
		}
	}
	return text, nil
}

// SetBucketPolicy saves the selected policy on a bucket already created by this session.
func (s *Storage) SetBucketPolicy(ctx context.Context, bucket, policy string) error {
	session, err := s.current(bucket)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := session.client.SetBucketPolicy(ctx, bucket, policy); err != nil {
		return session.requestError(err)
	}
	return nil
}
