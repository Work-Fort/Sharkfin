// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestWebhookFormat(t *testing.T) {
	s := newTestStore(t)
	owner, err := s.UpsertIdentity("uuid-owner", "owner", "Owner", "service", "")
	require.NoError(t, err)
	other, err := s.UpsertIdentity("uuid-other", "other", "Other", "service", "")
	require.NoError(t, err)
	chID, err := s.CreateChannel("hooks", true, []string{owner.ID}, "channel")
	require.NoError(t, err)

	h, err := s.RegisterWebhook(owner.ID, "https://a.invalid/hook", "")
	require.NoError(t, err)
	require.Equal(t, domain.WebhookFormatLegacy, h.Format)

	_, err = s.SetWebhookFormat(other.ID, h.ID, domain.WebhookFormatProto)
	require.ErrorIs(t, err, domain.ErrWebhookNotFound)
	up, err := s.SetWebhookFormat(owner.ID, h.ID, domain.WebhookFormatProto)
	require.NoError(t, err)
	want := domain.IdentityWebhook{ID: h.ID, IdentityID: owner.ID, URL: "https://a.invalid/hook", Active: true, Format: domain.WebhookFormatProto}
	require.Equal(t, want, *up)

	// Without a format, registering again keeps the stored one.
	again, err := s.RegisterWebhook(owner.ID, "https://a.invalid/hook", "")
	require.NoError(t, err)
	require.Equal(t, want, *again)

	for name, get := range map[string]func() ([]domain.IdentityWebhook, error){
		"identity": func() ([]domain.IdentityWebhook, error) { return s.GetActiveWebhooksForIdentity(owner.ID) },
		"channel":  func() ([]domain.IdentityWebhook, error) { return s.GetWebhooksForChannel(chID) },
		"format": func() ([]domain.IdentityWebhook, error) {
			return s.GetActiveWebhooksByFormat(domain.WebhookFormatProto)
		},
	} {
		got, err := get()
		require.NoError(t, err, name)
		require.Equal(t, []domain.IdentityWebhook{want}, got, name)
	}

	back, err := s.RegisterWebhook(owner.ID, "https://a.invalid/hook", domain.WebhookFormatLegacy)
	require.NoError(t, err)
	require.Equal(t, h.ID, back.ID)
	require.Equal(t, domain.WebhookFormatLegacy, back.Format)
	_, err = s.RegisterWebhook(owner.ID, "https://a.invalid/other", "xml")
	require.Error(t, err)
}
