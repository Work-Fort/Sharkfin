// SPDX-License-Identifier: Apache-2.0
package a2uicard

// Limits no looser than the renderer's (@voidable/a2ui max-nodes and
// max-depth).
const (
	MaxComponents = 1000
	MaxDepth      = 32
	// MaxDataModelDepth bounds nesting of the data model object.
	MaxDataModelDepth = 32
	// MaxJSONDepth is the protocol's limit on nesting in one message.
	MaxJSONDepth = 50
	// MaxCardBytes bounds the stored card.
	MaxCardBytes = 256 * 1024
	// MaxMessages bounds how many messages are read before refusing.
	MaxMessages = 64
)

// AttachmentScheme prefixes the name of one of the message's own attachments
// wherever a card needs media: "attachment:<filename>".
const AttachmentScheme = "attachment:"

// Temporary refusals. Later parts lift them by removing the entry here.
var (
	// refusedProps are component properties that are refused outright.
	refusedProps = map[string]string{
		"posterUrl": "posterUrl is refused: the web app cannot show a video poster yet",
		"action":    "components with an action are refused until interaction ships (part 2): a button would do nothing",
	}
	// refusedCalls are function names refused anywhere in a card.
	refusedCalls = map[string]string{
		"openUrl": "openUrl is refused: the renderer opens links at once, without showing the address first",
	}
)
