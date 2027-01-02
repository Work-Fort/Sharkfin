// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

var (
	serviceCardLayouts = []string{"full", "comment", "slim"}
	serviceCardTones   = []string{"neutral", "info", "success", "warning", "danger", "accent"}
	// serviceCardIcons are the icons that the web UI can draw
	// (web/src/components/service-card.tsx).
	serviceCardIcons = []string{
		"alert_triangle", "check_circle", "circle_check", "circle_x", "clock", "git_merge", "inbox", "info", "lock_open",
		"paperclip", "pause_circle", "play", "printer", "rocket", "server", "spool", "wrench", "x_circle",
	}
)

// Limits of a service card, in characters.
const (
	maxServiceCardHeading  = 300 // title, subtitle
	maxServiceCardText     = 1000
	maxServiceCardMarkdown = 20000
	maxServiceCardLabel    = 100
	maxServiceCardURL      = 2048
	maxServiceCardItems    = 50
	maxServiceCardOverflow = 1_000_000
)

// applyServiceCard checks the service_card of a send and returns metadata with
// it stored under domain.ServiceCardKey. A nil card leaves metadata unchanged.
// A card is read-only, so sending one needs no permission to ask; that is why it
// can't be combined with a card that people act on.
func applyServiceCard(metadata *string, card *sharkfinv1.ServiceCard, members map[string]json.RawMessage, body string, forNames []string) (*string, error) {
	if card == nil {
		return metadata, nil
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("service_card: body is required: command line and MCP readers, search and notifications see only the body")
	}
	for _, key := range []string{domain.PromptA2UIKey, domain.PromptKey} {
		if raw := bytes.TrimSpace(members[key]); len(raw) > 0 && string(raw) != "null" {
			return nil, fmt.Errorf("service_card can't be combined with %s", key)
		}
	}
	if len(forNames) > 0 {
		return nil, errors.New("service_card can't be combined with for: nobody acts on a service card")
	}
	if err := cleanServiceCard(card); err != nil {
		return nil, fmt.Errorf("service_card.%w", err)
	}
	obj := map[string]json.RawMessage{}
	if metadata != nil {
		if err := json.Unmarshal([]byte(*metadata), &obj); err != nil || obj == nil {
			obj = map[string]json.RawMessage{}
		}
	}
	stored, err := marshalClient(card)
	if err != nil {
		return nil, fmt.Errorf("service_card: %w", err)
	}
	obj[domain.ServiceCardKey] = stored
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("service_card: %w", err)
	}
	s := string(out)
	return &s, nil
}

// socketServiceCard reads the service_card of a WebSocket send, which Proto's
// SocketSendMessageRequest doesn't have. Nil when there is none.
func socketServiceCard(members map[string]json.RawMessage) (*sharkfinv1.ServiceCard, error) {
	raw := bytes.TrimSpace(rawMember(members, "service_card", "serviceCard"))
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	card := &sharkfinv1.ServiceCard{}
	if _, err := decodeRequest(bytes.NewReader(raw), card); err != nil {
		return nil, fmt.Errorf("service_card: %w", err)
	}
	return card, nil
}

// metadataServiceCard returns the card stored in a message's metadata, nil when
// it has none.
func metadataServiceCard(metadata *string) *sharkfinv1.ServiceCard {
	if metadata == nil || !strings.Contains(*metadata, `"`+domain.ServiceCardKey+`"`) {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(*metadata), &obj) != nil || len(obj[domain.ServiceCardKey]) == 0 {
		return nil
	}
	card := &sharkfinv1.ServiceCard{}
	if wire.Unmarshal(obj[domain.ServiceCardKey], card) != nil || card.GetLayout() == "" {
		return nil
	}
	return card
}

// cleanServiceCard takes characters that could disguise a text out of it, and
// then checks the card. Its errors start with the name of the wrong field.
func cleanServiceCard(c *sharkfinv1.ServiceCard) error {
	if !slices.Contains(serviceCardLayouts, c.GetLayout()) {
		return fmt.Errorf("layout must be one of %s", strings.Join(serviceCardLayouts, ", "))
	}
	if err := checkToneAndIcon("", c.GetTone(), c.GetIcon()); err != nil {
		return err
	}
	type text struct {
		name  string
		value *string
		limit int
	}
	texts := []text{
		{"title", &c.Title, maxServiceCardHeading},
		{"subtitle", &c.Subtitle, maxServiceCardHeading},
		{"context_label", &c.ContextLabel, maxServiceCardLabel},
		{"summary", &c.Summary, maxServiceCardText},
		{"detail", &c.Detail, maxServiceCardText},
		{"ref_label", &c.RefLabel, maxServiceCardLabel},
	}
	if a := c.GetActor(); a != nil {
		texts = append(texts,
			text{"actor.username", &a.Username, maxServiceCardLabel},
			text{"actor.display_name", &a.DisplayName, maxServiceCardLabel},
			text{"actor.verb", &a.Verb, maxServiceCardLabel})
	}
	if n := c.GetNotice(); n != nil {
		if err := checkToneAndIcon("notice.", n.GetTone(), n.GetIcon()); err != nil {
			return err
		}
		texts = append(texts, text{"notice.text", &n.Text, maxServiceCardText})
	}
	if len(c.GetItems()) > maxServiceCardItems {
		return fmt.Errorf("items: at most %d (give the number of the others in items_overflow_count)", maxServiceCardItems)
	}
	for i, it := range c.GetItems() {
		prefix := fmt.Sprintf("items[%d].", i)
		if it == nil {
			return fmt.Errorf("items[%d] is null", i)
		}
		if err := checkToneAndIcon(prefix, it.GetTone(), it.GetIcon()); err != nil {
			return err
		}
		texts = append(texts,
			text{prefix + "label", &it.Label, maxServiceCardHeading},
			text{prefix + "action_label", &it.ActionLabel, maxServiceCardLabel})
	}
	if a := c.GetAction(); a != nil {
		texts = append(texts, text{"action.label", &a.Label, maxServiceCardLabel})
	}
	for _, t := range texts {
		*t.value = cleanCardLine(*t.value)
		if utf8.RuneCountInString(*t.value) > t.limit {
			return fmt.Errorf("%s is longer than %d characters", t.name, t.limit)
		}
	}
	c.Markdown = cleanCardMarkdown(c.GetMarkdown())
	if utf8.RuneCountInString(c.GetMarkdown()) > maxServiceCardMarkdown {
		return fmt.Errorf("markdown is longer than %d characters", maxServiceCardMarkdown)
	}

	// What the card needs, now that the texts are clean.
	if c.GetLayout() == "comment" {
		if c.GetActor().GetUsername() == "" && c.GetActor().GetDisplayName() == "" {
			return errors.New("actor needs a username or a display_name on a comment card")
		}
	} else if c.GetTitle() == "" {
		return fmt.Errorf("title is required on a %s card", c.GetLayout())
	}
	if n := c.GetNotice(); n != nil && n.GetText() == "" {
		return errors.New("notice.text is required")
	}
	for i, it := range c.GetItems() {
		if it.GetLabel() == "" {
			return fmt.Errorf("items[%d].label is required", i)
		}
		if (it.GetUrl() == "") != (it.GetActionLabel() == "") {
			return fmt.Errorf("items[%d]: action_label and url go together", i)
		}
		if it.GetUrl() != "" && !safeCardURL(it.GetUrl()) {
			return fmt.Errorf("items[%d].url %s", i, unsafeCardURL)
		}
	}
	if a := c.GetAction(); a != nil {
		if !safeCardURL(a.GetUrl()) {
			return fmt.Errorf("action.url %s", unsafeCardURL)
		}
		// The whole row of a slim card is the link, so it can do without.
		if a.GetLabel() == "" && c.GetLayout() != "slim" {
			return errors.New("action.label is required")
		}
	}
	if n := c.GetItemsOverflowCount(); n < 0 || n > maxServiceCardOverflow {
		return fmt.Errorf("items_overflow_count must be 0 to %d", maxServiceCardOverflow)
	}
	return nil
}

func checkToneAndIcon(prefix, tone, icon string) error {
	if tone != "" && !slices.Contains(serviceCardTones, tone) {
		return fmt.Errorf("%stone must be one of %s", prefix, strings.Join(serviceCardTones, ", "))
	}
	if icon != "" && !slices.Contains(serviceCardIcons, icon) {
		return fmt.Errorf("%sicon must be one of %s", prefix, strings.Join(serviceCardIcons, ", "))
	}
	return nil
}

// cleanCardLine makes s one line of plain text, without control characters and
// without those that change the direction of text.
func cleanCardLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\r', r == '\t', r == '\u2028', r == '\u2029':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s))
}

// cleanCardMarkdown is cleanCardLine for Markdown, which keeps its lines.
func cleanCardMarkdown(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, s)
}

const unsafeCardURL = `must be an https:// address or a path that starts with a single "/"`

// safeCardURL accepts https addresses and paths on the Fort. Browsers drop tabs
// and newlines from an address and read "\" as "/", so neither may be in it:
// "/\host" would be another host.
func safeCardURL(s string) bool {
	if s == "" || len(s) > maxServiceCardURL || strings.ContainsFunc(s, func(r rune) bool {
		return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil {
		return false
	}
	if strings.HasPrefix(s, "/") {
		return !strings.HasPrefix(s, "//")
	}
	return u.Scheme == "https" && u.Hostname() != ""
}
