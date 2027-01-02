// SPDX-License-Identifier: Apache-2.0

package s3media

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
)

// R2 refuses If-None-Match on a copy and has a header of its own.
func TestPromoteNeverOverwrites(t *testing.T) {
	for endpoint, r2 := range map[string]bool{
		"https://account.r2.cloudflarestorage.com":       true,
		"https://account.eu.r2.cloudflarestorage.com":    true,
		"https://s3.eu-central-1.amazonaws.com":          false,
		"https://r2.cloudflarestorage.com.example.net":   false,
		"https://example.net/.r2.cloudflarestorage.com/": false,
	} {
		require.Equal(t, r2, isR2(endpoint), endpoint)
	}

	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header
		_, _ = w.Write([]byte(`<CopyObjectResult><ETag>"x"</ETag></CopyObjectResult>`))
	}))
	defer srv.Close()
	st, err := NewS3StoreWithClient(s3.New(s3.Options{
		BaseEndpoint: aws.String(srv.URL), Region: "auto", UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider("id", "key", ""),
	}), "b", "fort")
	require.NoError(t, err)

	for _, r2 := range []bool{false, true} {
		st.r2 = r2
		require.NoError(t, st.Promote(t.Context(), "pending/u", "blobs/a", `"etag"`))
		require.Equal(t, `"etag"`, got.Get("X-Amz-Copy-Source-If-Match"))
		own, other := "If-None-Match", "Cf-Copy-Destination-If-None-Match"
		if r2 {
			own, other = other, own
		}
		require.Equal(t, "*", got.Get(own))
		require.Empty(t, got.Values(other))
	}
}
