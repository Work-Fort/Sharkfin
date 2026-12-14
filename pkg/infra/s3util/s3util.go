// SPDX-License-Identifier: Apache-2.0

// Package s3util holds the shared S3-compatible client configuration used by
// backups and media storage.
package s3util

import (
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Config holds the configuration for connecting to an S3-compatible store.
type Config struct {
	Bucket    string
	Region    string
	Endpoint  string
	AccessKey string
	SecretKey string
	// PathStyle forces path-style (true) or virtual-hosted (false)
	// addressing. nil means auto: path-style whenever Endpoint is set.
	PathStyle *bool
}

// Validate checks that all required fields are set.
func (c *Config) Validate() error {
	if c.Bucket == "" {
		return errors.New("S3Config: Bucket is required")
	}
	if c.Region == "" {
		return errors.New("S3Config: Region is required")
	}
	if c.AccessKey == "" {
		return errors.New("S3Config: AccessKey is required")
	}
	if c.SecretKey == "" {
		return errors.New("S3Config: SecretKey is required")
	}
	return nil
}

// NewClient creates an s3.Client using explicit static credentials. When
// Endpoint is set (MinIO, Garage, R2, ...) it is used as the base endpoint
// with path-style addressing unless PathStyle says otherwise.
//
// Request checksums are only sent when an operation requires them, and
// response checksums are only validated when required. The SDK default
// (WhenSupported) adds x-amz-sdk-checksum-algorithm / CRC32 trailers to
// PutObject, which S3-compatible stores such as Cloudflare R2 reject.
func NewClient(c Config) *s3.Client {
	return s3.New(s3.Options{}, func(o *s3.Options) {
		o.Region = c.Region
		o.Credentials = credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, "")
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(c.Endpoint)
			o.UsePathStyle = true
		}
		if c.PathStyle != nil {
			o.UsePathStyle = *c.PathStyle
		}
	})
}
