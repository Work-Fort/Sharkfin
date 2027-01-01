// SPDX-License-Identifier: Apache-2.0
package domain

import "time"

// EventLinkPreviews is broadcast when the link previews of a message changed.
const EventLinkPreviews = "message.link_previews"

// Results of reading the page behind a link. Only ready ones are shown.
const (
	LinkPreviewReady = "ready"
	LinkPreviewEmpty = "empty" // the page has nothing to show
	LinkPreviewError = "error" // the page could not be read
)

// PreviewURL is a link in a message. Hash is the key of its normalized URL.
type PreviewURL struct {
	Hash, URL string
}

// LinkPreviewCard is what the page at a URL says about itself, with its picture
// and icon as files in the media store.
type LinkPreviewCard struct {
	PreviewURL
	SiteName, Title, Description string
	ThemeColor, CardType         string
	ImageAlt                     string
	Image, Icon                  PreviewAsset
}

// PreviewAsset is a stored picture; Key is empty without one. Every key belongs to
// one cached URL.
type PreviewAsset struct {
	Key, ContentType string
	Width, Height    int
}

// CachedLinkPreview is the result of reading a URL, used for every message with it
// until it expires.
type CachedLinkPreview struct {
	LinkPreviewCard
	Status               string
	FetchedAt, ExpiresAt time.Time
}

// LinkPreview is a preview of a message. Position stays the same while others of
// the message have nothing to show.
type LinkPreview struct {
	Position int
	LinkPreviewCard
}

// LinkPreviews is the state of a message's previews. Items is empty while they are
// pending and after they were removed. Once removed, they never come back.
type LinkPreviews struct {
	Items            []LinkPreview
	Pending, Removed bool
}

// LinkPreviewStore keeps the previews of messages, and what was read from each URL.
type LinkPreviewStore interface {
	// BeginLinkPreviews records the links of a message that was just sent, and
	// whether its previews are pending: not when all of them were read already and
	// haven't expired at now. It does nothing for a message that has a state.
	BeginLinkPreviews(messageID int64, urls []PreviewURL, now time.Time) error
	GetLinkPreviews(messageID int64) (LinkPreviews, error)
	// ListPreviewURLs returns the links of a message, none once they were removed.
	ListPreviewURLs(messageID int64) ([]PreviewURL, error)
	// SettleLinkPreviews ends pending and reports whether it did. It doesn't after
	// the previews were removed.
	SettleLinkPreviews(messageID int64) (bool, error)
	// RemoveLinkPreviews removes the previews for good and reports whether they
	// weren't before.
	RemoveLinkPreviews(messageID int64, identityID string, now time.Time) (bool, error)
	// ListPendingLinkPreviews returns messages above afterID, by ID.
	ListPendingLinkPreviews(afterID int64, limit int) ([]int64, error)

	// LinkPreviewFresh reports whether a URL was read and that hasn't expired.
	LinkPreviewFresh(hash string, now time.Time) (bool, error)
	// SaveLinkPreview stores what was read and returns the keys of files that are
	// no longer used. A failure doesn't replace a ready preview, which messages
	// show; it only moves its expiry.
	SaveLinkPreview(p CachedLinkPreview) (unused []string, err error)
	// PruneLinkPreviews deletes up to limit results that expired before a moment and
	// that no message uses. It returns how many, and the keys of their files.
	PruneLinkPreviews(before time.Time, limit int) (n int, unused []string, err error)
}
