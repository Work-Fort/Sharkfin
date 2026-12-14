// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
)

const backupPrefix = "sharkfin-backup-"

// S3Config holds the configuration for connecting to an S3-compatible store.
// It shares its layout with s3util.Config (a defined type rather than an alias
// so that the backup-specific methods below can hang off it).
type S3Config s3util.Config

// Validate checks that all required fields are set.
func (c *S3Config) Validate() error { return (*s3util.Config)(c).Validate() }

// client creates an s3.Client using explicit static credentials.
func (c *S3Config) client(_ context.Context) *s3.Client {
	return s3util.NewClient(s3util.Config(*c))
}

// Upload writes data to the given key in the configured bucket.
func (c *S3Config) Upload(ctx context.Context, key string, data []byte) error {
	cl := c.client(ctx)
	_, err := cl.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(c.Bucket),
		Key:    aws.String(key),
		Body:   bytes.NewReader(data),
	})
	if err != nil {
		return fmt.Errorf("s3 put %q: %w", key, err)
	}
	return nil
}

// Download reads the object at the given key from the configured bucket.
func (c *S3Config) Download(ctx context.Context, key string) ([]byte, error) {
	cl := c.client(ctx)
	out, err := cl.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(c.Bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, fmt.Errorf("s3 get %q: %w", key, err)
	}
	defer out.Body.Close()

	data, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, fmt.Errorf("s3 read %q: %w", key, err)
	}
	return data, nil
}

// ObjectInfo describes a backup object in S3.
type ObjectInfo struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// List returns all objects in the bucket with the "sharkfin-backup-" prefix.
func (c *S3Config) List(ctx context.Context) ([]ObjectInfo, error) {
	cl := c.client(ctx)
	prefix := backupPrefix

	var objects []ObjectInfo
	var continuationToken *string

	for {
		out, err := cl.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String(c.Bucket),
			Prefix:            aws.String(prefix),
			ContinuationToken: continuationToken,
		})
		if err != nil {
			return nil, fmt.Errorf("s3 list: %w", err)
		}

		for _, obj := range out.Contents {
			info := ObjectInfo{
				Key:  aws.ToString(obj.Key),
				Size: objectSize(obj),
			}
			if obj.LastModified != nil {
				info.LastModified = *obj.LastModified
			}
			objects = append(objects, info)
		}

		if !aws.ToBool(out.IsTruncated) {
			break
		}
		continuationToken = out.NextContinuationToken
	}

	return objects, nil
}

// objectSize extracts the size from an S3 Object, handling the pointer type.
func objectSize(obj s3types.Object) int64 {
	if obj.Size != nil {
		return *obj.Size
	}
	return 0
}
