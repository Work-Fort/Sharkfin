// SPDX-License-Identifier: Apache-2.0
package domain

// StoredAttachment is what storage accounting knows of one attachment.
type StoredAttachment struct {
	ID        string
	ChannelID int64
	// Backend and ObjectKey name the stored file. Attachments with the same ones
	// share it.
	Backend, ObjectKey string
	// Bytes is the size of the file and its poster.
	Bytes int64
	// Unmeasured: a poster of unknown size may come on top of Bytes.
	Unmeasured bool
	Pending    bool // uploaded, not sent
	Shared     bool // has an active public link
	InCard     bool // shown by a card or question of its message
}

// Kinds of UnmeasuredFile.
const (
	FilePoster = "poster"
	FileStill  = "still"
)

// UnmeasuredFile is an extra file of unknown size. ObjectKey is the key of the
// attachment for a poster, and the file's own for a still.
type UnmeasuredFile struct {
	Kind, ID, ObjectKey string
}
