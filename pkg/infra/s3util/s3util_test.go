// SPDX-License-Identifier: Apache-2.0
package s3util

import "testing"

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
