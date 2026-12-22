// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseIdentityMetadata(t *testing.T) {
	full := `{"model":"m","requested_model":"rq","resolved_model":"rs","provider":"p","account":"ac","profile_revision":"13","harness":"h","harness_version":"1","runtime":"r","adjutant_version":"2","label":"<a&b>"}`
	m, err := ParseIdentityMetadata([]byte(full))
	require.NoError(t, err)
	require.JSONEq(t, full, m.JSON())
	require.Contains(t, m.JSON(), "<a&b>", "values must not grow through HTML escaping")

	m, err = ParseIdentityMetadata([]byte(`{}`))
	require.NoError(t, err)
	require.Equal(t, "{}", m.JSON())

	_, err = ParseIdentityMetadata([]byte(`{"model":"` + strings.Repeat("x", 128) + `"}`))
	require.NoError(t, err)

	// The object limit counts encoded bytes, so escapes can exceed it.
	var big []string
	for _, f := range IdentityMetadataFields {
		big = append(big, `"`+f+`":"`+strings.Repeat(`\"`, 128)+`"`)
	}
	for name, tc := range map[string]struct{ in, want string }{
		"invalid JSON":   {`{`, "JSON object"},
		"empty":          {``, "JSON object"},
		"trailing":       {`{} {}`, "JSON object"},
		"null":           {`null`, "JSON object"},
		"array":          {`[]`, "JSON object"},
		"string":         {`"x"`, "JSON object"},
		"unknown":        {`{"model":"m","foo":"x"}`, `"foo"`},
		"case":           {`{"Model":"m"}`, `"Model"`},
		"number":         {`{"model":1}`, `"model"`},
		"revision":       {`{"profile_revision":13}`, `"profile_revision"`},
		"object":         {`{"label":{}}`, `"label"`},
		"null value":     {`{"runtime":null}`, `"runtime"`},
		"value too long": {`{"harness":"` + strings.Repeat("x", 129) + `"}`, `"harness"`},
		"bytes not runes": {`{"harness":"` + strings.Repeat("é", 65) + `"}`,
			`"harness"`},
		"object too big": {"{" + strings.Join(big, ",") + "}", "1024"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseIdentityMetadata([]byte(tc.in))
			require.ErrorIs(t, err, ErrInvalidIdentityMetadata)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestIdentityMetadataPatch(t *testing.T) {
	base := IdentityMetadata{"model": "a", "label": "l"}
	got, err := base.Patch([]byte(`{"model":"b","label":null,"runtime":"r","provider":null}`))
	require.NoError(t, err)
	require.Equal(t, IdentityMetadata{"model": "b", "runtime": "r"}, got)
	require.Equal(t, IdentityMetadata{"model": "a", "label": "l"}, base)

	_, err = base.Patch([]byte(`{"foo":null}`))
	require.ErrorContains(t, err, `"foo"`)
	_, err = base.Patch([]byte(`null`))
	require.ErrorIs(t, err, ErrInvalidIdentityMetadata)
}

func TestStampSenderMetadata(t *testing.T) {
	str := func(s string) *string { return &s }
	sender := str(`{"model":"live"}`)

	for name, tc := range map[string]struct{ message, sender, want *string }{
		"nothing":             {nil, nil, nil},
		"unset sender":        {str(`{"a":1}`), nil, str(`{"a":1}`)},
		"no message metadata": {nil, sender, str(`{"sender_metadata":{"model":"live"}}`)},
		"merge":               {str(`{"a":9007199254740993,"b":{"c":[1]}}`), sender, str(`{"a":9007199254740993,"b":{"c":[1]},"sender_metadata":{"model":"live"}}`)},
		"JSON null":           {str(`null`), sender, str(`{"sender_metadata":{"model":"live"}}`)},
		"not an object":       {str(`[1]`), sender, str(`[1]`)},
		"not JSON":            {str(`oops`), sender, str(`oops`)},
		"override":            {str(`{"sender_metadata":{"model":"mine"}}`), sender, str(`{"sender_metadata":{"model":"mine"}}`)},
		"account not copied":  {str(`{"a":1}`), str(`{"account":"x","model":"<live>","profile_revision":"13"}`), str(`{"a":1,"sender_metadata":{"model":"<live>"}}`)},
		"only account":        {nil, str(`{"account":"x","profile_revision":"13"}`), nil},
		"own account":         {str(`{"sender_metadata":{"account":"mine"}}`), str(`{"account":"x"}`), str(`{"sender_metadata":{"account":"mine"}}`)},
		"override unset":      {str(`{"sender_metadata":{"model":"mine"}}`), nil, str(`{"sender_metadata":{"model":"mine"}}`)},
		"duplicate override":  {str(`{"sender_metadata":"unchecked","sender_metadata":{"model":"unchecked","model":"mine"}}`), nil, str(`{"sender_metadata":{"model":"mine"}}`)},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := StampSenderMetadata(tc.message, tc.sender)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}

	for _, bad := range []string{`null`, `"x"`, `{"foo":"x"}`, `{"model":1}`, `{"model":null}`} {
		_, err := StampSenderMetadata(str(`{"sender_metadata":`+bad+`}`), sender)
		require.ErrorIs(t, err, ErrInvalidIdentityMetadata, bad)
		require.ErrorContains(t, err, "sender_metadata")
	}
}
