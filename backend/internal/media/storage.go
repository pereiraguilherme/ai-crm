package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// Storage holds temporary previews in a dedicated SeaweedFS S3 bucket.
type Storage struct {
	client   *s3.Client
	endpoint *url.URL
	bucket   string
}

// Object is a full or partial object response. The caller closes Body.
type Object struct {
	Body          io.ReadCloser
	ContentType   string
	ContentRange  string
	ContentLength int64 // -1 when omitted by the server
}

func NewStorage(endpoint, bucket, accessKey, secretKey string) (*Storage, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("preview storage endpoint must be an HTTP or HTTPS URL without user info, query, or fragment")
	}
	if strings.TrimSpace(bucket) == "" || strings.TrimSpace(accessKey) == "" || strings.TrimSpace(secretKey) == "" {
		return nil, errors.New("preview storage requires a bucket, access key, and secret key")
	}

	client := s3.New(s3.Options{
		BaseEndpoint:               aws.String(endpoint),
		Region:                     "us-east-1",
		Credentials:                credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
		UsePathStyle:               true,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return &Storage{client: client, endpoint: u, bucket: bucket}, nil
}

// Ensure creates the bucket with S3's private defaults if absent. The bucket
// must be dedicated to previews because the fallback expiration covers all keys.
func (s *Storage) Ensure(ctx context.Context) error {
	bucket := aws.String(s.bucket)
	head := &s3.HeadBucketInput{Bucket: bucket}
	if _, err := s.client.HeadBucket(ctx, head); err != nil {
		if !storageHTTPStatus(err, http.StatusNotFound) {
			return fmt.Errorf("check preview bucket %q: %w", s.bucket, err)
		}
		_, err = s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: bucket})
		if err != nil && !storageErrorCode(err, "BucketAlreadyOwnedByYou") {
			return fmt.Errorf("create preview bucket %q: %w", s.bucket, err)
		}
	}

	if err := s.verifyBucket(ctx, head); err != nil {
		return fmt.Errorf("verify preview bucket %q: %w", s.bucket, err)
	}
	if err := s.ensureLifecycle(ctx, bucket); err != nil {
		return fmt.Errorf("ensure lifecycle for preview bucket %q: %w", s.bucket, err)
	}
	return nil
}

func (s *Storage) verifyBucket(ctx context.Context, head *s3.HeadBucketInput) error {
	// SeaweedFS can accept unsigned requests when S3 authentication is disabled.
	probe, err := http.NewRequestWithContext(ctx, http.MethodHead, s.endpoint.JoinPath(s.bucket).String(), nil)
	if err != nil {
		return err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(probe)
	if err != nil {
		return fmt.Errorf("check anonymous bucket access: %w", err)
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusForbidden, http.StatusUnauthorized:
	case http.StatusOK:
		return errors.New("bucket allows anonymous access")
	default:
		return fmt.Errorf("unexpected anonymous bucket status: %d", response.StatusCode)
	}

	acl, err := s.client.GetBucketAcl(ctx, &s3.GetBucketAclInput{Bucket: head.Bucket})
	if err != nil {
		return fmt.Errorf("read bucket ACL: %w", err)
	}
	if acl.Owner == nil || aws.ToString(acl.Owner.ID) == "" {
		return errors.New("bucket ACL has no owner")
	}
	for _, grant := range acl.Grants {
		if grant.Grantee == nil || grant.Grantee.Type != types.TypeCanonicalUser ||
			aws.ToString(grant.Grantee.ID) != *acl.Owner.ID {
			return errors.New("bucket ACL grants access outside the owner")
		}
	}

	// A bucket policy can grant anonymous object reads without granting HEAD on
	// the bucket. Require an app-owned bucket with no attached bucket policy.
	_, err = s.client.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: head.Bucket})
	if err == nil {
		return errors.New("bucket has an attached bucket policy")
	}
	if !storageErrorCode(err, "NoSuchBucketPolicy") {
		return fmt.Errorf("check bucket policy: %w", err)
	}

	versioning, err := s.client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: head.Bucket})
	if err != nil {
		return fmt.Errorf("read bucket versioning: %w", err)
	}
	if versioning.Status != "" {
		return errors.New("bucket versioning can retain deleted previews")
	}
	return nil
}

func (s *Storage) ensureLifecycle(ctx context.Context, bucket *string) error {
	input := &s3.GetBucketLifecycleConfigurationInput{Bucket: bucket}
	config, err := s.client.GetBucketLifecycleConfiguration(ctx, input)
	if storageErrorCode(err, "NoSuchLifecycleConfiguration") {
		_, err = s.client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
			Bucket: bucket,
			LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: []types.LifecycleRule{{
				ID:         aws.String("expire-abandoned-previews"),
				Status:     types.ExpirationStatusEnabled,
				Filter:     &types.LifecycleRuleFilter{Prefix: aws.String("")},
				Expiration: &types.LifecycleExpiration{Days: aws.Int32(1)},
			}}},
		})
		if err != nil {
			return fmt.Errorf("install expiration rule: %w", err)
		}
		config, err = s.client.GetBucketLifecycleConfiguration(ctx, input)
	}
	if err != nil {
		return fmt.Errorf("read expiration rules: %w", err)
	}
	// The PUT API replaces the whole configuration. Preserve existing rules and
	// require an enabled expiration that covers every preview key.
	for _, rule := range config.Rules {
		if rule.Status != types.ExpirationStatusEnabled || rule.Expiration == nil || aws.ToInt32(rule.Expiration.Days) <= 0 ||
			aws.ToString(rule.Prefix) != "" {
			continue
		}
		f := rule.Filter
		if f == nil || (aws.ToString(f.Prefix) == "" && f.Tag == nil && f.And == nil &&
			f.ObjectSizeGreaterThan == nil && f.ObjectSizeLessThan == nil) {
			return nil
		}
	}
	return errors.New("bucket lifecycle has no enabled bucket-wide expiration in days")
}

// Put streams size bytes from the reader's current position.
func (s *Storage) Put(ctx context.Context, key, mime string, data io.ReadSeeker, size int64) error {
	if key == "" || data == nil || size < 0 {
		return errors.New("put preview: key, reader, and non-negative size are required")
	}
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		ContentType:   aws.String(mime),
		ContentLength: aws.Int64(size),
		Body:          data,
	})
	if err != nil {
		return fmt.Errorf("put preview %q: %w", key, err)
	}
	return nil
}

func (s *Storage) Delete(ctx context.Context, key string) error {
	if key == "" {
		return errors.New("delete preview: key is required")
	}
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil && !storageErrorCode(err, "NoSuchKey") {
		return fmt.Errorf("delete preview %q: %w", key, err)
	}
	return nil
}

func (s *Storage) Open(ctx context.Context, key, byteRange string) (Object, error) {
	if key == "" {
		return Object{}, errors.New("open preview: key is required")
	}
	input := &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)}
	if byteRange != "" {
		input.Range = aws.String(byteRange)
	}
	out, err := s.client.GetObject(ctx, input)
	if err != nil {
		return Object{}, fmt.Errorf("open preview %q: %w", key, err)
	}
	length := int64(-1)
	if out.ContentLength != nil {
		length = *out.ContentLength
	}
	return Object{
		Body:          out.Body,
		ContentType:   aws.ToString(out.ContentType),
		ContentRange:  aws.ToString(out.ContentRange),
		ContentLength: length,
	}, nil
}

func storageErrorCode(err error, code string) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == code
}

func storageHTTPStatus(err error, status int) bool {
	var responseErr *smithyhttp.ResponseError
	return errors.As(err, &responseErr) && responseErr.HTTPStatusCode() == status
}
