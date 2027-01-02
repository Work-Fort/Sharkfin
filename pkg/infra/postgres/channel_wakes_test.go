// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestChannelWakes(t *testing.T) { storetest.ChannelWakes(t, openIdentityStore) }

func TestSidebarOrders(t *testing.T) { storetest.SidebarOrders(t, openIdentityStore) }

func TestUserPreferences(t *testing.T) { storetest.UserPreferences(t, openIdentityStore) }

func TestInitSetting(t *testing.T) { storetest.InitSetting(t, openIdentityStore) }
