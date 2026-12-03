package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"slices"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/lifecycle"
)

// BucketPolicy returns the resource policy as readable JSON, or an empty string if absent.
func (s *Storage) BucketPolicy(ctx context.Context, bucket string) (string, error) {
	session, err := s.current(bucket)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	policy, err := session.client.GetBucketPolicy(ctx, bucket)
	if err != nil {
		return "", session.requestError(err)
	}
	var formatted bytes.Buffer
	if json.Indent(&formatted, []byte(policy), "", "  ") == nil {
		policy = formatted.String()
	}
	return policy, nil
}

// BucketLifecycle reads the Bucket's existing lifecycle rules, including rules created elsewhere.
func (s *Storage) BucketLifecycle(ctx context.Context, bucket string) (*lifecycle.Configuration, error) {
	session, err := s.current(bucket)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	return session.bucketLifecycle(ctx, bucket)
}

// bucketLifecycle converts the missing-configuration response into an empty rule list.
func (s *storageSession) bucketLifecycle(ctx context.Context, bucket string) (*lifecycle.Configuration, error) {
	config, err := s.client.GetBucketLifecycle(ctx, bucket)
	if minio.ToErrorResponse(err).Code == "NoSuchLifecycleConfiguration" {
		return lifecycle.NewConfiguration(), nil
	}
	if err != nil {
		return nil, s.requestError(err)
	}
	return config, nil
}

// SaveLifecycleRule changes one rule in the latest configuration and leaves other rules intact.
func (s *Storage) SaveLifecycleRule(ctx context.Context, bucket string, before, after *lifecycle.Rule) (*lifecycle.Configuration, error) {
	session, err := s.current(bucket)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	config, err := session.bucketLifecycle(ctx, bucket)
	if err != nil {
		return nil, err
	}
	if before == nil {
		if after == nil || after.ID == "" {
			return nil, errors.New("请输入规则名称。")
		}
		if slices.ContainsFunc(config.Rules, func(rule lifecycle.Rule) bool { return rule.ID == after.ID }) {
			return nil, errors.New("已有同名规则。")
		}
		config.Rules = append(config.Rules, *after)
	} else {
		index := slices.IndexFunc(config.Rules, func(rule lifecycle.Rule) bool { return rule.ID == before.ID })
		if index < 0 || !sameLifecycleRule(config.Rules[index], *before) {
			return nil, errors.New("规则已在服务端发生变化，请刷新后再修改。")
		}
		if after == nil {
			config.Rules = slices.Delete(config.Rules, index, index+1)
		} else {
			config.Rules[index] = *after
		}
	}
	if err := session.client.SetBucketLifecycle(ctx, bucket, config); err != nil {
		return nil, session.requestError(err)
	}
	return config, nil
}

// sameLifecycleRule compares rule content independently of XML decoder bookkeeping.
func sameLifecycleRule(a, b lifecycle.Rule) bool {
	x, xErr := xml.Marshal(a)
	y, yErr := xml.Marshal(b)
	return xErr == nil && yErr == nil && bytes.Equal(x, y)
}
