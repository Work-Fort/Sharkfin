// SPDX-License-Identifier: Apache-2.0
package client

// ServiceCard is a read-only card (workfort.sharkfin.v1.ServiceCard). All texts
// are plain text; only Markdown is Markdown. Every URL is https:// or a path on
// the Fort that starts with a single "/"; the server refuses anything else.
type ServiceCard struct {
	// Layout is "full", "comment" or "slim" (one line). Required.
	Layout string `json:"layout"`
	// Tone is "neutral", "info", "success", "warning", "danger" or "accent".
	Tone string `json:"tone,omitempty"`
	// Icon is the key of an icon that the server allows, such as "inbox",
	// "x_circle", "rocket" or "check_circle".
	Icon string `json:"icon,omitempty"`
	// Title is the heading of a full card, or the text of a slim one.
	Title string `json:"title,omitempty"`
	// Subtitle is the second line of the header. On a comment card, the title
	// of what the comment is about.
	Subtitle string `json:"subtitle,omitempty"`
	// ContextLabel says where a slim card comes from, at its right edge.
	ContextLabel string `json:"context_label,omitempty"`
	// Actor is who did it, on a comment card.
	Actor *ServiceCardActor `json:"actor,omitempty"`
	// Summary is the main text of a full card.
	Summary string `json:"summary,omitempty"`
	// Detail is a muted line below Summary.
	Detail string `json:"detail,omitempty"`
	// Markdown is the body of a comment card.
	Markdown string `json:"markdown,omitempty"`
	// Notice is a callout line.
	Notice *ServiceCardNotice `json:"notice,omitempty"`
	// Items are rows. Clients show the first 3 and the number of the others.
	Items []ServiceCardItem `json:"items,omitempty"`
	// Action is the card's main link; on a slim card, the whole row.
	Action *ServiceCardLink `json:"action,omitempty"`
	// RefLabel is a muted reference ID at the bottom of a comment card.
	RefLabel string `json:"ref_label,omitempty"`
	// ItemsOverflowCount is how many more rows there are that are not in Items.
	ItemsOverflowCount int32 `json:"items_overflow_count,omitempty"`
}

// ServiceCardActor is the person or agent a ServiceCard is about, as its sender
// says: not an identity that Sharkfin checked.
type ServiceCardActor struct {
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	// Verb is what they did, for example "commented".
	Verb string `json:"verb,omitempty"`
}

// ServiceCardNotice is the callout line of a ServiceCard.
type ServiceCardNotice struct {
	Tone string `json:"tone,omitempty"`
	Icon string `json:"icon,omitempty"`
	Text string `json:"text"`
}

// ServiceCardItem is one row of a ServiceCard.
type ServiceCardItem struct {
	Tone  string `json:"tone,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Label string `json:"label"`
	// ActionLabel is the text of the row's link. It goes together with URL.
	ActionLabel string `json:"action_label,omitempty"`
	URL         string `json:"url,omitempty"`
}

// ServiceCardLink is a link that is shown as a button.
type ServiceCardLink struct {
	Label string `json:"label,omitempty"`
	URL   string `json:"url"`
}
