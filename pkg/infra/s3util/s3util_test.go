// SPDX-License-Identifier: Apache-2.0
package s3util

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestValidate(t *testing.T) {
	full := Config{Bucket: "b", Region: "r", AccessKey: "a", SecretKey: "s"}
	tests := []struct {
		name    string
		mut     func(*Config)
		wantErr bool
	}{
		{"ok", func(*Config) {}, false},
		{"no bucket", func(c *Config) { c.Bucket = "" }, true},
		{"no region", func(c *Config) { c.Region = "" }, true},
		{"no access key", func(c *Config) { c.AccessKey = "" }, true},
		{"no secret key", func(c *Config) { c.SecretKey = "" }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := full
			tt.mut(&c)
			if err := c.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() err=%v wantErr=%v", err, tt.wantErr)
			}
		})
	}
}

func TestNewClientOptions(t *testing.T) {
	cl := NewClient(Config{Bucket: "b", Region: "us-east-1", AccessKey: "a", SecretKey: "s", Endpoint: "http://localhost:9000"})
	o := cl.Options()
	if o.Region != "us-east-1" {
		t.Fatalf("region = %q", o.Region)
	}
	if o.BaseEndpoint == nil || *o.BaseEndpoint != "http://localhost:9000" || !o.UsePathStyle {
		t.Fatalf("endpoint not applied: %+v %v", o.BaseEndpoint, o.UsePathStyle)
	}
	o2 := NewClient(Config{Region: "us-east-1"}).Options()
	if o2.BaseEndpoint != nil || o2.UsePathStyle {
		t.Fatalf("unexpected endpoint options without Endpoint")
	}
}

func TestNewClientPathStyleOverride(t *testing.T) {
	f, tr := false, true
	o := NewClient(Config{Region: "auto", Endpoint: "https://x.example", PathStyle: &f}).Options()
	if o.UsePathStyle {
		t.Fatalf("PathStyle=false not applied")
	}
	o = NewClient(Config{Region: "us-east-1", PathStyle: &tr}).Options()
	if !o.UsePathStyle {
		t.Fatalf("PathStyle=true not applied")
	}
}

// TestPutObjectR2Compatible checks the wire request an R2-style endpoint
// sees: region auto, path-style, no ACL and no SDK checksum headers.
func TestPutObjectR2Compatible(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		got = r.Clone(context.Background())
		w.Header().Set("ETag", `"abc"`)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cl := NewClient(Config{Bucket: "media", Region: "auto", Endpoint: srv.URL, AccessKey: "a", SecretKey: "s"})
	if o := cl.Options(); o.RequestChecksumCalculation != aws.RequestChecksumCalculationWhenRequired ||
		o.ResponseChecksumValidation != aws.ResponseChecksumValidationWhenRequired {
		t.Fatalf("checksum modes = %v/%v", o.RequestChecksumCalculation, o.ResponseChecksumValidation)
	}
	_, err := cl.PutObject(context.Background(), &s3.PutObjectInput{
		Bucket:        aws.String("media"),
		Key:           aws.String("sharkfin/obj"),
		Body:          strings.NewReader("hello"),
		ContentLength: aws.Int64(5),
		ContentType:   aws.String("text/plain"),
	})
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if got == nil {
		t.Fatal("no request seen")
	}
	if got.URL.Path != "/media/sharkfin/obj" {
		t.Fatalf("path = %q, want path-style /media/sharkfin/obj", got.URL.Path)
	}
	if !strings.Contains(got.Header.Get("Authorization"), "/auto/s3/aws4_request") {
		t.Fatalf("signature scope lacks region auto: %q", got.Header.Get("Authorization"))
	}
	for name := range got.Header {
		l := strings.ToLower(name)
		if l == "x-amz-acl" || l == "x-amz-sdk-checksum-algorithm" || l == "x-amz-trailer" || strings.HasPrefix(l, "x-amz-checksum-") {
			t.Fatalf("unexpected header %s: %v", name, got.Header[name])
		}
	}
}
