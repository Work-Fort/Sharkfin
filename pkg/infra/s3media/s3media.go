// SPDX-License-Identifier: Apache-2.0

// Package s3media stores attachments in an S3-compatible bucket. It implements
// the ports of pkg/media, which stays free of the AWS SDK.
package s3media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// S3Config configures an S3Store. Prefix (no leading slash) is joined to
// every key with "/".
type S3Config struct {
	s3util.Config
	Prefix string
}

// S3Store stores blobs in an S3-compatible bucket.
type S3Store struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
	prefix  string
	r2      bool
}

var (
	_ media.Store       = (*S3Store)(nil)
	_ media.RangeGetter = (*S3Store)(nil)
	_ media.Presigner   = (*S3Store)(nil)

	_ media.DirectUploader = (*S3Store)(nil)
)

// NewS3Store validates cfg and builds a client via s3util.
func NewS3Store(cfg S3Config) (*S3Store, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return NewS3StoreWithClient(s3util.NewClient(cfg.Config), cfg.Bucket, cfg.Prefix)
}

// NewS3StoreWithClient builds a store around an existing client (tests,
// custom transports).
func NewS3StoreWithClient(client *s3.Client, bucket, prefix string) (*S3Store, error) {
	if client == nil {
		return nil, errors.New("media: s3 client is required")
	}
	if bucket == "" {
		return nil, errors.New("media: s3 bucket is required")
	}
	return &S3Store{
		client:  client,
		presign: s3.NewPresignClient(client),
		bucket:  bucket,
		prefix:  strings.Trim(prefix, "/"),
		r2:      isR2(aws.ToString(client.Options().BaseEndpoint)),
	}, nil
}

func isR2(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), ".r2.cloudflarestorage.com")
}

// Backend returns "s3".
func (s *S3Store) Backend() string { return "s3" }

func (s *S3Store) key(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") || strings.Contains(key, "\\") {
		return "", fmt.Errorf("%w: %q", media.ErrInvalidKey, key)
	}
	if s.prefix == "" {
		return key, nil
	}
	return s.prefix + "/" + key, nil
}

// Put uploads r to key. r should be an io.ReadSeeker (e.g. *os.File) so the
// SDK can sign the payload and retry; other readers are passed through.
func (s *S3Store) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	k, err := s.key(key)
	if err != nil {
		return err
	}
	in := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(k),
		Body:   r,
	}
	if size >= 0 {
		in.ContentLength = aws.Int64(size)
	}
	if contentType != "" {
		in.ContentType = aws.String(contentType)
	}
	if _, err := s.client.PutObject(ctx, in); err != nil {
		return fmt.Errorf("media: s3 put %q: %w", key, err)
	}
	return nil
}

// Get proxies a (possibly ranged / conditional) read. rangeHdr and
// ifNoneMatch are the raw incoming header values ("" if absent). The S3
// response is mapped to HTTP 200, 206, 304 (Body nil) or 416 (Body nil).
// A missing object returns ErrNotFound.
func (s *S3Store) Get(ctx context.Context, key, rangeHdr, ifNoneMatch string) (*media.Object, error) {
	k, err := s.key(key)
	if err != nil {
		return nil, err
	}
	in := &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(k),
	}
	if rangeHdr != "" {
		in.Range = aws.String(rangeHdr)
	}
	if ifNoneMatch != "" {
		in.IfNoneMatch = aws.String(ifNoneMatch)
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		return mapGetError(key, err)
	}
	obj := &media.Object{
		Body:          out.Body,
		Status:        http.StatusOK,
		ContentLength: aws.ToInt64(out.ContentLength),
		ContentRange:  aws.ToString(out.ContentRange),
		ETag:          aws.ToString(out.ETag),
	}
	if raw, ok := awsmiddleware.GetRawResponse(out.ResultMetadata).(*smithyhttp.Response); ok && raw != nil {
		obj.Status = raw.StatusCode
	} else if obj.ContentRange != "" {
		obj.Status = http.StatusPartialContent
	}
	return obj, nil
}

// mapGetError turns SDK errors for 304/416/404 into Objects or ErrNotFound.
func mapGetError(key string, err error) (*media.Object, error) {
	var nsk *s3types.NoSuchKey
	var nf *s3types.NotFound
	if errors.As(err, &nsk) || errors.As(err, &nf) {
		return nil, fmt.Errorf("%w: %q", media.ErrNotFound, key)
	}
	var re *smithyhttp.ResponseError
	if errors.As(err, &re) && re.Response != nil {
		h := re.Response.Header
		switch re.HTTPStatusCode() {
		case http.StatusNotModified:
			return &media.Object{Status: http.StatusNotModified, ETag: h.Get("ETag")}, nil
		case http.StatusRequestedRangeNotSatisfiable:
			return &media.Object{Status: http.StatusRequestedRangeNotSatisfiable, ContentRange: h.Get("Content-Range")}, nil
		case http.StatusNotFound:
			return nil, fmt.Errorf("%w: %q", media.ErrNotFound, key)
		}
	}
	return nil, fmt.Errorf("media: s3 get %q: %w", key, err)
}

// Presign returns an absolute presigned GET URL valid for ttl that forces the
// response Content-Type and Content-Disposition.
func (s *S3Store) Presign(ctx context.Context, key string, ttl time.Duration, contentType, contentDisposition string) (string, error) {
	k, err := s.key(key)
	if err != nil {
		return "", err
	}
	in := &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(k),
	}
	if contentType != "" {
		in.ResponseContentType = aws.String(contentType)
	}
	if contentDisposition != "" {
		in.ResponseContentDisposition = aws.String(contentDisposition)
	}
	req, err := s.presign.PresignGetObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("media: s3 presign %q: %w", key, err)
	}
	return req.URL, nil
}

// Delete removes key. A missing object is not an error.
func (s *S3Store) Delete(ctx context.Context, key string) error {
	k, err := s.key(key)
	if err != nil {
		return err
	}
	_, err = s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(k),
	})
	if err != nil {
		var nsk *s3types.NoSuchKey
		var re *smithyhttp.ResponseError
		if errors.As(err, &nsk) || (errors.As(err, &re) && re.HTTPStatusCode() == http.StatusNotFound) {
			return nil
		}
		return fmt.Errorf("media: s3 delete %q: %w", key, err)
	}
	return nil
}
