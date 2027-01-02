// SPDX-License-Identifier: Apache-2.0

package s3media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/Work-Fort/sharkfin/pkg/media"
)

// PresignUpload implements media.DirectUploader. The type is neutral: what the
// file is gets decided later, and every download URL sets its own type.
func (s *S3Store) PresignUpload(ctx context.Context, key string, size int64, ttl time.Duration) (*media.UploadRequest, error) {
	k, err := s.key(key)
	if err != nil {
		return nil, err
	}
	if size <= 0 {
		return nil, fmt.Errorf("media: s3 presign upload %q: size must be positive", key)
	}
	req, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(k),
		ContentLength: aws.Int64(size),
		ContentType:   aws.String(media.OctetStream),
		IfNoneMatch:   aws.String("*"),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return nil, fmt.Errorf("media: s3 presign upload %q: %w", key, err)
	}
	out := &media.UploadRequest{URL: req.URL, Method: req.Method, Headers: map[string]string{}}
	for name := range req.SignedHeader {
		if name = http.CanonicalHeaderKey(name); name != "Host" {
			out.Headers[name] = req.SignedHeader.Get(name)
		}
	}
	// Anything unsigned could be changed by whoever has the URL.
	for name, want := range map[string]string{
		"Content-Length": strconv.FormatInt(size, 10), "Content-Type": media.OctetStream, "If-None-Match": "*",
	} {
		if out.Headers[name] != want {
			return nil, fmt.Errorf("media: s3 presign upload %q: %s is not signed", key, name)
		}
	}
	return out, nil
}

// Head implements media.DirectUploader.
func (s *S3Store) Head(ctx context.Context, key string) (media.ObjectInfo, error) {
	k, err := s.key(key)
	if err != nil {
		return media.ObjectInfo{}, err
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(k)})
	if err != nil {
		return media.ObjectInfo{}, conditionError("head", key, err)
	}
	if aws.ToString(out.ETag) == "" || out.ContentLength == nil {
		return media.ObjectInfo{}, fmt.Errorf("media: s3 head %q: no ETag or length", key)
	}
	return media.ObjectInfo{Size: *out.ContentLength, ETag: *out.ETag}, nil
}

// ReadStart implements media.DirectUploader.
func (s *S3Store) ReadStart(ctx context.Context, key, etag string, n int64) ([]byte, error) {
	k, err := s.key(key)
	if err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket:  aws.String(s.bucket),
		Key:     aws.String(k),
		Range:   aws.String(fmt.Sprintf("bytes=0-%d", n-1)),
		IfMatch: aws.String(etag),
	})
	if err != nil {
		return nil, conditionError("read start of", key, err)
	}
	defer out.Body.Close()
	// Also when the store ignores the range.
	data, err := io.ReadAll(io.LimitReader(out.Body, n))
	if err != nil {
		return nil, fmt.Errorf("media: s3 read start of %q: %w", key, err)
	}
	return data, nil
}

// Promote implements media.DirectUploader. The store checks both conditions. R2
// has a header of its own for the one on the destination. Headers that the
// uploader added without a signature, such as Content-Encoding, are not copied.
func (s *S3Store) Promote(ctx context.Context, from, to, etag string) error {
	src, err := s.key(from)
	if err != nil {
		return err
	}
	dst, err := s.key(to)
	if err != nil {
		return err
	}
	in := &s3.CopyObjectInput{
		Bucket:            aws.String(s.bucket),
		Key:               aws.String(dst),
		CopySource:        aws.String(s.bucket + "/" + escapePath(src)),
		CopySourceIfMatch: aws.String(etag),
		MetadataDirective: s3types.MetadataDirectiveReplace,
		ContentType:       aws.String(media.OctetStream),
	}
	var opts []func(*s3.Options)
	if s.r2 {
		opts = append(opts, s3.WithAPIOptions(smithyhttp.SetHeaderValue("Cf-Copy-Destination-If-None-Match", "*")))
	} else {
		in.IfNoneMatch = aws.String("*")
	}
	if _, err := s.client.CopyObject(ctx, in, opts...); err != nil {
		return conditionError("copy", from, err)
	}
	return nil
}

func escapePath(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// conditionError wraps ErrNotFound or ErrPrecondition when the store answered
// so. Any other failure says nothing about the object.
func conditionError(what, key string, err error) error {
	var nsk *s3types.NoSuchKey
	var nf *s3types.NotFound
	var re *smithyhttp.ResponseError
	status := 0
	if errors.As(err, &re) && re.Response != nil {
		status = re.HTTPStatusCode()
	}
	switch {
	case errors.As(err, &nsk), errors.As(err, &nf), status == http.StatusNotFound:
		return fmt.Errorf("%w: s3 %s %q", media.ErrNotFound, what, key)
	case status == http.StatusPreconditionFailed, status == http.StatusConflict:
		return fmt.Errorf("%w: s3 %s %q", media.ErrPrecondition, what, key)
	}
	return fmt.Errorf("media: s3 %s %q: %w", what, key, err)
}
