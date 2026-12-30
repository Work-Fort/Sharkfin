// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"time"
)

// Kinds and scopes of custom media.
const (
	CustomMediaEmoji   = "emoji"
	CustomMediaSticker = "sticker"

	CustomMediaScopeFort = "fort"
	CustomMediaScopeTeam = "team"
)

// Bodies and reaction texts of assets that a reader may not see.
const (
	RedactedEmojiText   = ":emoji:"
	RedactedStickerText = ":sticker:"
)

// Codes of CustomMediaError: those of Proto's CustomMediaErrorCode.
const (
	CustomMediaInvalidScope     = "INVALID_SCOPE"
	CustomMediaInvalidKind      = "INVALID_KIND"
	CustomMediaInvalidMetadata  = "INVALID_METADATA"
	CustomMediaInvalidMedia     = "INVALID_MEDIA"
	CustomMediaFileTooLarge     = "FILE_TOO_LARGE"
	CustomMediaDimensions       = "DIMENSIONS_EXCEEDED"
	CustomMediaAnimationLimit   = "ANIMATION_LIMIT_EXCEEDED"
	CustomMediaQuotaExceeded    = "QUOTA_EXCEEDED"
	CustomMediaNameTaken        = "NAME_TAKEN"
	CustomMediaNotFound         = "NOT_FOUND"
	CustomMediaAssetRetired     = "ASSET_RETIRED"
	CustomMediaInvalidSpan      = "INVALID_SPAN"
	CustomMediaInvalidFallback  = "INVALID_STICKER_FALLBACK"
	CustomMediaSelectorConflict = "SELECTOR_CONFLICT"
	CustomMediaInvalidLimits    = "INVALID_LIMITS"
	CustomMediaPermissionDenied = "PERMISSION_DENIED"
	customMediaIDPrefix         = "cm_"
	MaxCustomMediaAltTextRunes  = 200
	MaxCustomEmojiSpans         = 500
)

// CustomMediaError is a refusal that clients tell apart by its code.
type CustomMediaError struct{ Code, Msg string }

func (e *CustomMediaError) Error() string { return e.Msg }

// NewCustomMediaError returns a refusal.
func NewCustomMediaError(code, msg string) error { return &CustomMediaError{Code: code, Msg: msg} }

var customMediaName = regexp.MustCompile(`^[a-z0-9_-]{2,32}$`)

// ValidCustomMediaName reports whether name can stand between two colons.
func ValidCustomMediaName(name string) bool { return customMediaName.MatchString(name) }

// NewCustomMediaID returns a new asset ID. IDs are never used again.
func NewCustomMediaID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return customMediaIDPrefix + hex.EncodeToString(b[:])
}

// CustomMedia is a custom emoji or sticker. Retiring one is final, and its row
// stays for the messages that use it.
type CustomMedia struct {
	Num           int64 // grows with every upload
	ID            string
	Kind          string
	Scope, TeamID string
	Name, AltText string
	Animated      bool
	Width, Height int
	Bytes         int64
	SHA256        string
	ObjectKey     string
	StillKey      string // "" unless animated
	CreatedByID   string
	CreatedAt     time.Time
	RetiredAt     *time.Time
	// CreatedBy and RetiredBy are usernames, for the audit list only.
	CreatedBy, RetiredBy string
}

// Retired reports whether the asset can no longer be used.
func (m *CustomMedia) Retired() bool { return m.RetiredAt != nil }

// CustomMediaLimits bound uploads. A change leaves existing assets alone.
type CustomMediaLimits struct {
	EmojiMaxBytes       int64
	EmojiMaxDimension   int
	StickerMaxBytes     int64
	StickerMaxDimension int
	MaxFrames           int
	MaxTotalPixels      int64
	MaxAssets           int
}

// DefaultCustomMediaLimits are the limits until someone changes them.
var DefaultCustomMediaLimits = CustomMediaLimits{
	EmojiMaxBytes: 262144, EmojiMaxDimension: 128, StickerMaxBytes: 2097152, StickerMaxDimension: 512,
	MaxFrames: 100, MaxTotalPixels: 16000000, MaxAssets: 1000,
}

// Validate refuses limits that are missing, or so high that one upload could
// take too much memory or time.
func (l CustomMediaLimits) Validate() error {
	for _, v := range []struct {
		name       string
		value, max int64
	}{
		{"emoji_max_bytes", l.EmojiMaxBytes, 16 << 20},
		{"emoji_max_dimension", int64(l.EmojiMaxDimension), 2048},
		{"sticker_max_bytes", l.StickerMaxBytes, 16 << 20},
		{"sticker_max_dimension", int64(l.StickerMaxDimension), 2048},
		{"max_frames", int64(l.MaxFrames), 1000},
		{"max_total_pixels", l.MaxTotalPixels, 200_000_000},
		{"max_assets", int64(l.MaxAssets), 100_000},
	} {
		if v.value <= 0 || v.value > v.max {
			return NewCustomMediaError(CustomMediaInvalidLimits, v.name+" is missing or out of range")
		}
	}
	return nil
}

// CustomMediaFilter selects assets, newest first.
type CustomMediaFilter struct {
	Kind           string // "" for both
	Query          string // part of the name or alt text
	IncludeRetired bool
	CreatedByID    string // "" for anyone's
	// Audience limits the scopes; nil is for administration, which sees all.
	Audience  *CustomMediaAudience
	BeforeNum int64 // 0 for the newest
	Limit     int
}

// CustomMediaAudience is the scopes to list: that of the fort, and teams by ID.
// The zero value has none.
type CustomMediaAudience struct {
	Fort    bool
	TeamIDs []string
}

// CustomEmojiSpan is a custom emoji in a message body, in code points.
type CustomEmojiSpan struct {
	Start, End   int
	AssetID      string
	FallbackName string       // the name when it was sent
	Media        *CustomMedia // hydrated on read paths
}

// CustomContent is the custom media of a message.
type CustomContent struct {
	EmojiSpans []CustomEmojiSpan
	Sticker    *CustomMedia
	// StickerRedacted means that there is a sticker the reader may not see.
	StickerRedacted bool
}

// HasCustomMedia reports whether the message uses custom media.
func (c CustomContent) HasCustomMedia() bool {
	return len(c.EmojiSpans) > 0 || c.Sticker != nil || c.StickerRedacted
}

// Assets returns the known assets of the message. They may repeat.
func (c CustomContent) Assets() []*CustomMedia {
	var out []*CustomMedia
	for _, s := range c.EmojiSpans {
		if s.Media != nil {
			out = append(out, s.Media)
		}
	}
	if c.Sticker != nil {
		out = append(out, c.Sticker)
	}
	return out
}

// Redact returns the body and content for a reader who sees only some assets.
// Others leave placeholders, and the spans fit the new body.
func (c CustomContent) Redact(body string, sees func(*CustomMedia) bool) (string, CustomContent) {
	if c.StickerRedacted || (c.Sticker != nil && !sees(c.Sticker)) {
		return RedactedStickerText, CustomContent{StickerRedacted: true}
	}
	hidden := false
	for _, s := range c.EmojiSpans {
		hidden = hidden || s.Media == nil || !sees(s.Media)
	}
	if !hidden {
		return body, c
	}
	runes := []rune(body)
	placeholder := []rune(RedactedEmojiText)
	out := make([]rune, 0, len(runes))
	spans := make([]CustomEmojiSpan, 0, len(c.EmojiSpans))
	at := 0
	for _, s := range c.EmojiSpans {
		if s.Start < at || s.End < s.Start || s.End > len(runes) {
			continue // never stored
		}
		out = append(out, runes[at:s.Start]...)
		next := CustomEmojiSpan{Start: len(out)}
		if s.Media != nil && sees(s.Media) {
			next = s
			next.Start = len(out)
			out = append(out, runes[s.Start:s.End]...)
		} else {
			out = append(out, placeholder...)
		}
		next.End = len(out)
		spans = append(spans, next)
		at = s.End
	}
	return string(append(out, runes[at:]...)), CustomContent{EmojiSpans: spans, Sticker: c.Sticker}
}

// CustomMediaStore keeps the catalog of custom emojis and stickers. Refusals
// are *CustomMediaError.
type CustomMediaStore interface {
	// CreateCustomMedia stores an asset and sets its Num. The name must be free
	// among the active assets of its scope, and their number below MaxAssets.
	CreateCustomMedia(m *CustomMedia) error
	GetCustomMedia(id string) (*CustomMedia, error)
	ListCustomMedia(f CustomMediaFilter) ([]CustomMedia, error)
	// UpdateCustomMedia changes what isn't nil and reports whether it differed.
	UpdateCustomMedia(id string, name, altText *string) (m *CustomMedia, changed bool, err error)
	// RetireCustomMedia retires an asset for good. A second time changes nothing.
	RetireCustomMedia(id, byID string) (m *CustomMedia, changed bool, err error)
	GetCustomMediaLimits() (CustomMediaLimits, error)
	SetCustomMediaLimits(l CustomMediaLimits) error
	// AddCustomReaction is AddReaction for an active custom emoji. Remove it
	// with RemoveReaction and the asset's ID.
	AddCustomReaction(messageID int64, identityID, mediaID string) (bool, error)
}

// CheckCustomEmoji refuses an asset that can't be used as an emoji now.
func CheckCustomEmoji(m *CustomMedia) error { return checkCustomUse(m, CustomMediaEmoji) }

func checkCustomUse(m *CustomMedia, kind string) error {
	if m.Kind != kind {
		return NewCustomMediaError(CustomMediaInvalidKind, "the asset is not of the kind "+kind)
	}
	if m.Retired() {
		return ErrCustomMediaRetired
	}
	return nil
}

// Refusals that stores and handlers share.
var (
	ErrCustomMediaNotFound = NewCustomMediaError(CustomMediaNotFound, "no such custom emoji or sticker")
	ErrCustomMediaRetired  = NewCustomMediaError(CustomMediaAssetRetired, "this custom emoji or sticker is retired")
	ErrCustomMediaName     = NewCustomMediaError(CustomMediaNameTaken, "the name is taken by an active emoji or sticker")
	ErrCustomMediaQuota    = NewCustomMediaError(CustomMediaQuotaExceeded, "there are too many active emojis and stickers")
)

// CheckCustomMedia checks a message's custom media against the assets it names
// and sets the fallback names. get returns ErrCustomMediaNotFound for unknown IDs.
func (m *NewMessage) CheckCustomMedia(get func(id string) (*CustomMedia, error)) error {
	runes := []rune(m.Body)
	spans := make([]CustomEmojiSpan, len(m.EmojiSpans))
	for i, s := range m.EmojiSpans {
		a, err := get(s.AssetID)
		if err != nil {
			return err
		}
		if err := checkCustomUse(a, CustomMediaEmoji); err != nil {
			return err
		}
		if s.Start < 0 || s.End > len(runes) || s.Start > s.End || string(runes[s.Start:s.End]) != ":"+a.Name+":" {
			return NewCustomMediaError(CustomMediaInvalidSpan, "a span must cover the emoji's name between colons")
		}
		spans[i] = CustomEmojiSpan{Start: s.Start, End: s.End, AssetID: a.ID, FallbackName: a.Name}
	}
	if len(spans) > 0 {
		m.EmojiSpans = spans
	}
	if m.StickerID == "" {
		return nil
	}
	a, err := get(m.StickerID)
	if err != nil {
		return err
	}
	if err := checkCustomUse(a, CustomMediaSticker); err != nil {
		return err
	}
	if m.Body != ":"+a.Name+":" || len(m.EmojiSpans) > 0 {
		return NewCustomMediaError(CustomMediaInvalidFallback, "the body of a sticker message must be the sticker's name between colons, without spans")
	}
	return nil
}
