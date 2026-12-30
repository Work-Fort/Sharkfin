// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Card is a validated card, ready to store.
type Card struct {
	SurfaceID string `json:"surfaceId"`
	// Messages holds the single createSurface message, with each
	// "attachment:<filename>" replaced by "attachment:<attachment ID>".
	Messages []json.RawMessage `json:"messages"`
}

// Options carries what the card may refer to.
type Options struct {
	// Attachments maps a filename of this message's attachments to its ID.
	// A filename that two attachments share is mapped to "".
	Attachments map[string]string
	// PruneStored is set when the first message is the stored card and the
	// rest is an update: components of the stored card that the folded card
	// no longer reaches from root are dropped (this is how an agent removes
	// a component). One that came with an update is still refused.
	PruneStored bool
}

// ParseMessages reads a JSON array of messages, or one message per line.
func ParseMessages(input []byte) ([]json.RawMessage, error) {
	input = bytes.TrimSpace(input)
	if len(input) == 0 {
		return nil, fmt.Errorf("a2ui is empty: send a JSON array of v1.0 messages (or one message per line)")
	}
	if input[0] == '[' {
		var msgs []json.RawMessage
		if err := json.Unmarshal(input, &msgs); err != nil {
			return nil, fmt.Errorf("a2ui is not valid JSON: %w", err)
		}
		return msgs, nil
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	var msgs []json.RawMessage
	for {
		var m json.RawMessage
		if err := dec.Decode(&m); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("a2ui is not valid JSON: %w", err)
		}
		msgs = append(msgs, m)
		if len(msgs) > MaxMessages {
			break
		}
	}
	return msgs, nil
}

var messageKinds = []string{"createSurface", "updateComponents", "updateDataModel", "deleteSurface", "callRendererFunction", "callAgentFunction", "agentFunctionResponse"}

// Validate checks messages and returns the card to store, or every problem
// found.
func Validate(msgs []json.RawMessage, opts Options) (*Card, Errors) {
	var errs Errors
	add := func(surface, path, msg string, policy bool) {
		errs = append(errs, Error{Code: CodeValidationFailed, SurfaceID: surface, Path: path, Message: msg, Policy: policy})
	}
	if len(msgs) == 0 {
		add("", "", "a2ui holds no messages: send exactly one v1.0 createSurface message", false)
		return nil, errs
	}
	if len(msgs) > MaxMessages {
		add("", "", fmt.Sprintf("a2ui holds more than %d messages", MaxMessages), true)
		return nil, errs
	}
	sc, err := schemas()
	if err != nil {
		add("", "", "card validation is unavailable: "+err.Error(), false)
		return nil, errs
	}

	var create json.RawMessage
	var createPath, surfaceID string
	creates := 0
	var updates []pending
	for i, raw := range msgs {
		base := "/" + strconv.Itoa(i)
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			add("", base, "a message must be a JSON object", false)
			continue
		}
		if v, ok := obj["version"]; !ok {
			add("", base+"/version", `missing version: every message needs "version": "1.0"`, false)
			continue
		} else if string(v) != `"1.0"` {
			add("", base+"/version", fmt.Sprintf(`version %s is not accepted: only A2UI v1.0 is (use "version": "1.0")`, v), true)
			continue
		}
		kind := ""
		for _, k := range messageKinds {
			if _, ok := obj[k]; ok {
				kind = k
				break
			}
		}
		if kind == "callAgentFunction" || kind == "agentFunctionResponse" {
			why := "the viewer's app sends it, when a component of the card calls a function of your own catalog"
			if kind == "agentFunctionResponse" {
				why = "answer a call with card respond"
			}
			add(surfaceOf(obj[kind]), base+"/"+kind, fmt.Sprintf("%s is not part of a card: %s. To change the card use card update; a button with an event reaches you too.", kind, why), true)
			continue
		}
		inst, perr := parseJSON(raw)
		if perr != nil {
			add("", base, perr.Error(), false)
			continue
		}
		if verr := sc.envelope.Validate(inst); verr != nil {
			for _, e := range schemaErrors(verr, "", base) {
				errs = append(errs, e)
			}
			continue
		}
		switch kind {
		case "createSurface":
			creates++
			if creates == 1 {
				create, createPath = raw, base
				surfaceID = surfaceOf(obj[kind])
			}
		case "updateComponents", "updateDataModel":
			if d := depth(inst); d > MaxJSONDepth {
				add(surfaceOf(obj[kind]), base, fmt.Sprintf("message nests %d JSON levels deep; the limit is %d", d, MaxJSONDepth), false)
				continue
			}
			if creates == 0 {
				add(surfaceOf(obj[kind]), base+"/"+kind, fmt.Sprintf("%s comes before createSurface: send createSurface first, then its updates", kind), true)
				continue
			}
			updates = append(updates, pending{kind: kind, base: base, body: obj[kind]})
		case "callRendererFunction":
			add(surfaceOf(obj[kind]), base+"/"+kind, "callRendererFunction is not part of a card: send it by itself with card update, and the server answers it", true)
		default:
			add(surfaceOf(obj[kind]), base+"/"+kind, fmt.Sprintf("%s is refused: a card is one createSurface message, optionally followed by updateComponents and updateDataModel for the same surface", kind), true)
		}
	}
	if creates > 1 {
		add("", "", "more than one createSurface: a card is exactly one surface, one message", true)
	}
	if creates == 0 {
		if len(errs) == 0 {
			add("", "", "a2ui holds no createSurface message: send exactly one", false)
		}
		return nil, errs
	}
	if len(errs) > 0 {
		return nil, errs
	}
	var origins []string
	if len(updates) > 0 {
		merged, o, merrs := foldUpdates(create, createPath, surfaceID, updates)
		if len(merrs) > 0 {
			return nil, merrs
		}
		// The folded message must still be a valid createSurface, before
		// any other rule: an update can break what the first one met.
		if inst, perr := parseJSON(merged); perr != nil {
			add(surfaceID, createPath, perr.Error(), false)
			return nil, errs
		} else if verr := sc.envelope.Validate(inst); verr != nil {
			for _, e := range schemaErrors(verr, surfaceID, createPath) {
				errs = append(errs, e)
			}
			return nil, errs
		}
		create, origins = merged, o
		if opts.PruneStored {
			create, origins = pruneStored(create, createPath, origins)
		}
	}
	card, cerrs := validateCreate(sc, create, createPath, surfaceID, opts)
	if len(cerrs) > 0 {
		return nil, remapErrors(cerrs, createPath, origins)
	}
	out, _ := json.Marshal(card)
	if len(out) > MaxCardBytes {
		add(surfaceID, createPath, fmt.Sprintf("card is %d bytes; the limit is %d", len(out), MaxCardBytes), true)
		return nil, errs
	}
	return card, nil
}

// remapErrors points an error about a folded card at the message and position
// the component came from; an error about the finished card as a whole says so.
func remapErrors(errs Errors, createPath string, origins []string) Errors {
	if origins == nil {
		return errs
	}
	comps := createPath + "/createSurface/components"
	for i, e := range errs {
		switch {
		case e.Path == comps:
			errs[i].Message = "the finished card (after the updates): " + e.Message
		case strings.HasPrefix(e.Path, comps+"/"):
			rest := e.Path[len(comps)+1:]
			num, tail := rest, ""
			if j := strings.IndexByte(rest, '/'); j >= 0 {
				num, tail = rest[:j], rest[j:]
			}
			if n, err := strconv.Atoi(num); err == nil && n < len(origins) {
				errs[i].Path = origins[n] + tail
			}
		}
	}
	return errs
}

func surfaceOf(raw json.RawMessage) string {
	var s struct {
		SurfaceID string `json:"surfaceId"`
	}
	_ = json.Unmarshal(raw, &s)
	return s.SurfaceID
}

type component struct {
	id    string
	typ   string
	index int
	props map[string]any
}

func validateCreate(sc *compiled, raw json.RawMessage, base, surfaceID string, opts Options) (*Card, Errors) {
	var errs Errors
	add := func(path, msg string, policy bool) {
		errs = append(errs, Error{Code: CodeValidationFailed, SurfaceID: surfaceID, Path: base + path, Message: msg, Policy: policy})
	}
	var msg map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	_ = dec.Decode(&msg)
	cs, _ := msg["createSurface"].(map[string]any)

	if id, ok := cs["catalogId"].(string); ok && !basicCatalogIDs[id] {
		add("/createSurface/catalogId", fmt.Sprintf("catalog %q is refused: only the basic v1.0 catalog is accepted (https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json)", id), true)
		return nil, errs
	}
	if d := depth(msg); d > MaxJSONDepth {
		add("", fmt.Sprintf("message nests %d JSON levels deep; the limit is %d", d, MaxJSONDepth), false)
		return nil, errs
	}
	if dm, ok := cs["dataModel"]; ok && depth(dm) > MaxDataModelDepth {
		add("/createSurface/dataModel", fmt.Sprintf("dataModel nests deeper than %d levels", MaxDataModelDepth), true)
	}
	list, _ := cs["components"].([]any)
	if len(list) == 0 {
		add("/createSurface/components", "createSurface needs its components: a card is one createSurface holding every component, with one whose id is \"root\"", true)
		return nil, errs
	}
	if len(list) > MaxComponents {
		add("/createSurface/components", fmt.Sprintf("%d components; the limit is %d", len(list), MaxComponents), true)
		return nil, errs
	}

	byID := map[string]*component{}
	var order []*component
	for i, c := range list {
		cp := "/createSurface/components/" + strconv.Itoa(i)
		props, ok := c.(map[string]any)
		if !ok {
			add(cp, "a component must be an object", false)
			continue
		}
		id, _ := props["id"].(string)
		typ, _ := props["component"].(string)
		if id == "" {
			add(cp+"/id", "a component needs an id", false)
			continue
		}
		if byID[id] != nil {
			add(cp+"/id", fmt.Sprintf("duplicate component id %q", id), false)
			continue
		}
		if cid, ok := props["@catalogId"].(string); ok && !basicCatalogIDs[cid] {
			add(cp+"/@catalogId", fmt.Sprintf("catalog %q is refused: only the basic v1.0 catalog is accepted", cid), true)
		}
		if ee := envelopeChecks(sc, props, typ, base+cp, surfaceID); len(ee) > 0 {
			errs = append(errs, ee...)
			continue
		}
		cs, ok := sc.components[typ]
		if !ok {
			add(cp+"/component", fmt.Sprintf("unknown component %q: the basic catalog has %s", typ, strings.Join(ComponentNames(), ", ")), false)
			continue
		}
		inst, perr := parseJSON(mustMarshal(props))
		if perr == nil {
			if verr := cs.Validate(inst); verr != nil {
				for _, e := range schemaErrors(verr, surfaceID, base+cp) {
					errs = append(errs, e)
				}
			}
		}
		comp := &component{id: id, typ: typ, index: i, props: props}
		byID[id] = comp
		order = append(order, comp)
		errs = append(errs, policyChecks(sc, comp, base+cp, surfaceID, opts)...)
	}
	if len(errs) > 0 {
		return nil, errs
	}

	if byID["root"] == nil {
		add("/createSurface/components", `no component has the id "root"`, false)
		return nil, errs
	}
	refs := map[string][]string{}
	for _, c := range order {
		refs[c.id] = childRefs(c)
		for _, r := range refs[c.id] {
			if byID[r] == nil {
				add(fmt.Sprintf("/createSurface/components/%d", c.index), fmt.Sprintf("component %q refers to %q, which is not defined", c.id, r), false)
			}
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	// Reachability, cycles, longest depth and drawn size from root. Both are
	// memoised per component, so a component shared many times is measured
	// once: height is the longest path below it, drawn the number of
	// components drawn for it (one used twice counts twice, with children).
	state := map[string]int{} // 1 visiting, 2 done
	height := map[string]int{}
	drawn := map[string]int{}
	var visit func(id string) bool
	visit = func(id string) bool {
		switch state[id] {
		case 1:
			add(fmt.Sprintf("/createSurface/components/%d", byID[id].index), fmt.Sprintf("component %q refers back to itself (a cycle)", id), false)
			return false
		case 2:
			return true
		}
		state[id] = 1
		h, n := 0, 1
		for _, r := range refs[id] {
			if !visit(r) {
				return false
			}
			if height[r] > h {
				h = height[r]
			}
			n += drawn[r]
			if n > MaxComponents+1 {
				n = MaxComponents + 1 // saturate: no need to count further
			}
		}
		height[id], drawn[id] = h+1, n
		state[id] = 2
		return true
	}
	if !visit("root") {
		return nil, errs
	}
	if height["root"] > MaxDepth {
		add("/createSurface/components", fmt.Sprintf("components nest %d levels deep; the limit is %d", height["root"], MaxDepth), true)
		return nil, errs
	}
	if drawn["root"] > MaxComponents {
		add("/createSurface/components", fmt.Sprintf("the card draws more than %d components (a component used twice is drawn twice, with its children); the limit is %d", MaxComponents, MaxComponents), true)
		return nil, errs
	}
	var orphans []string
	firstOrphan := -1
	for _, c := range order {
		if state[c.id] != 2 {
			orphans = append(orphans, c.id)
			if firstOrphan < 0 {
				firstOrphan = c.index
			}
		}
	}
	if len(orphans) > 0 {
		sort.Strings(orphans)
		add("/createSurface/components/"+strconv.Itoa(firstOrphan), fmt.Sprintf("components not reachable from root: %s", strings.Join(orphans, ", ")), false)
		return nil, errs
	}

	// Store the message with attachment names replaced by IDs.
	for _, c := range order {
		for _, key := range mediaKeys(c.typ) {
			if s, ok := c.props[key].(string); ok {
				name := strings.TrimPrefix(s, AttachmentScheme)
				c.props[key] = AttachmentScheme + opts.Attachments[name]
			}
		}
	}
	stored, _ := json.Marshal(msg)
	return &Card{SurfaceID: surfaceID, Messages: []json.RawMessage{stored}}, nil
}

func mustMarshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func depth(v any) int {
	switch t := v.(type) {
	case map[string]any:
		m := 0
		for _, x := range t {
			if d := depth(x); d > m {
				m = d
			}
		}
		return m + 1
	case []any:
		m := 0
		for _, x := range t {
			if d := depth(x); d > m {
				m = d
			}
		}
		return m + 1
	}
	return 0
}

// mediaKeys are the properties that load media.
func mediaKeys(typ string) []string {
	switch typ {
	case "Image", "AudioPlayer":
		return []string{"url"}
	case "Video":
		return []string{"url", "posterUrl"}
	}
	return nil
}

func policyChecks(sc *compiled, c *component, path, surfaceID string, opts Options) Errors {
	var errs Errors
	add := func(p, msg string) {
		errs = append(errs, Error{Code: CodeValidationFailed, SurfaceID: surfaceID, Path: path + p, Message: msg, Policy: true})
	}
	for prop, why := range refusedProps {
		if _, ok := c.props[prop]; ok {
			add("/"+prop, why)
		}
	}
	if c.typ == "TextField" && c.props["variant"] == "obscured" {
		add("/variant", "password fields (variant obscured) are refused")
	}
	var walk func(v any, p string)
	walk = func(v any, p string) {
		switch t := v.(type) {
		case map[string]any:
			if name, ok := t["@call"].(string); ok && name == "openUrl" {
				if c.typ != "Button" || p != "/action/functionCall" {
					// openUrl needs a click: it is accepted only as a
					// button's action, never as a value.
					add(p, "openUrl is accepted only as a button's action (the action's functionCall), not as a value: it needs a click")
				} else if args, ok := t["args"].(map[string]any); ok {
					if s, literal := args["url"].(string); literal {
						if why := checkOpenURL(s); why != "" {
							add(p+"/args/url", why)
						}
					}
				}
			}
			if name, _ := t["@call"].(string); name == "formatString" {
				if args, ok := t["args"].(map[string]any); ok {
					if s, ok := args["value"].(string); ok && expressionCallsOpenURL(s) {
						add(p+"/args/value", "openUrl is accepted only as a button's action, not inside a ${...} text expression: it needs a click (write \\${ to show the characters)")
					}
				}
			}
			for k, x := range t {
				walk(x, p+"/"+k)
			}
		case []any:
			for i, x := range t {
				walk(x, p+"/"+strconv.Itoa(i))
			}
		}
	}
	for k, v := range c.props {
		if k == "action" {
			act, _ := v.(map[string]any)
			if fc, ok := act["functionCall"].(map[string]any); ok {
				_, _, agent := agentFunction(sc, fc)
				if name, _ := fc["@call"].(string); name != "openUrl" && !agent {
					add("/action/functionCall", fmt.Sprintf("an action may only call openUrl or a function of your own catalog (not %q)", name))
					continue
				}
			}
		}
		walk(v, "/"+k)
	}
	for _, key := range mediaKeys(c.typ) {
		v, present := c.props[key]
		if !present {
			continue
		}
		s, ok := v.(string)
		if !ok {
			add("/"+key, "media must be a literal string \"attachment:<filename>\": bindings and function calls could build a remote address")
			continue
		}
		if !strings.HasPrefix(s, AttachmentScheme) {
			add("/"+key, fmt.Sprintf("remote media is refused (a remote address tells its host who opened the card and when): attach the file to this message and name it %q", AttachmentScheme+"<filename>"))
			continue
		}
		name := strings.TrimPrefix(s, AttachmentScheme)
		id, known := opts.Attachments[name]
		switch {
		case !known:
			add("/"+key, fmt.Sprintf("%q is not an attachment of this message: attach the file (sharkfin send --attach) and use its filename", s))
		case id == "":
			add("/"+key, fmt.Sprintf("two attachments of this message are named %q: rename one so the card can name it", name))
		}
	}
	return errs
}

// childRefs lists the component IDs c refers to.
func childRefs(c *component) []string {
	var out []string
	str := func(k string) {
		if s, ok := c.props[k].(string); ok {
			out = append(out, s)
		}
	}
	switch c.typ {
	case "Card", "Button":
		str("child")
	case "Modal":
		str("trigger")
		str("content")
	case "Row", "Column", "List":
		switch ch := c.props["children"].(type) {
		case []any:
			for _, x := range ch {
				if s, ok := x.(string); ok {
					out = append(out, s)
				}
			}
		case map[string]any:
			if s, ok := ch["componentId"].(string); ok {
				out = append(out, s)
			}
		}
	case "Tabs":
		if tabs, ok := c.props["tabs"].([]any); ok {
			for _, t := range tabs {
				if m, ok := t.(map[string]any); ok {
					if s, ok := m["child"].(string); ok {
						out = append(out, s)
					}
				}
			}
		}
	}
	return out
}

var extKeyRe = regexp.MustCompile(`^[\p{L}\p{Nl}_][\p{L}\p{Nl}\p{Mn}\p{Mc}\p{Nd}\p{Pc}]*$`)

var checkable = map[string]bool{"Button": true, "TextField": true, "CheckBox": true, "ChoicePicker": true, "Slider": true, "DateTimeInput": true}

// envelopeChecks covers what the catalog's component schemas do not: the
// "@" envelope properties, binding paths and function calls.
func envelopeChecks(sc *compiled, props map[string]any, typ, path, surfaceID string) Errors {
	var errs Errors
	add := func(p, msg string) {
		errs = append(errs, Error{Code: CodeValidationFailed, SurfaceID: surfaceID, Path: path + p, Message: msg})
	}
	for k := range props {
		if !strings.HasPrefix(k, "@") {
			continue
		}
		switch k {
		case "@catalogId", "@accessibility", "@metadata":
		case "@checks":
			if !checkable[typ] {
				add("/@checks", fmt.Sprintf("%s cannot have checks", typ))
			}
		default:
			add("/"+k, fmt.Sprintf("unknown component property %q", k))
		}
	}
	for _, pair := range [][2]string{{"@metadata", "metadata"}, {"@accessibility", "accessibility"}} {
		_, a := props[pair[0]]
		_, b := props[pair[1]]
		if a && b {
			add("/"+pair[1], fmt.Sprintf("%s and %s are both set: use only %s", pair[0], pair[1], pair[0]))
		}
	}
	for _, k := range []string{"@metadata", "metadata"} {
		m, _ := props[k].(map[string]any)
		ext, _ := m["extensions"].(map[string]any)
		for name := range ext {
			if !extKeyRe.MatchString(name) {
				add("/"+k+"/extensions/"+name, fmt.Sprintf("extension key %q must be an identifier (letters, digits, underscore)", name))
			}
		}
	}
	var walk func(v any, p string)
	walk = func(v any, p string) {
		switch t := v.(type) {
		case map[string]any:
			if ptr, ok := t["@path"].(string); ok && !validPointer(ptr) {
				add(p+"/@path", fmt.Sprintf("invalid path syntax %q: '~' must be followed by 0 or 1", ptr))
			}
			if name, ok := t["@call"].(string); ok {
				if fs, known := sc.functions[name]; !known {
					if _, _, agent := agentFunction(sc, t); !agent && !strings.HasPrefix(name, "@") {
						add(p+"/@call", fmt.Sprintf("unknown function %q: the basic catalog doesn't have it (for a function of your own, set catalogId to your own catalog)", name))
					}
				} else if inst, err := parseJSON(mustMarshal(t)); err == nil {
					if verr := fs.Validate(inst); verr != nil {
						for _, e := range schemaErrors(verr, surfaceID, path+p) {
							errs = append(errs, e)
						}
					}
				}
			}
			for k, x := range t {
				walk(x, p+"/"+k)
			}
		case []any:
			for i, x := range t {
				walk(x, p+"/"+strconv.Itoa(i))
			}
		}
	}
	for k, v := range props {
		walk(v, "/"+k)
	}
	return errs
}

func validPointer(p string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] == '~' && (i+1 >= len(p) || (p[i+1] != '0' && p[i+1] != '1')) {
			return false
		}
	}
	return true
}

type pending struct {
	kind, base string
	body       json.RawMessage
}

// foldUpdates applies updateComponents and updateDataModel messages to the
// createSurface message and returns the one message that holds the end result,
// so every rule is checked on what the reader will see and the stored card
// stays a single message. An update replaces a component of the same id, or
// adds a new one.
func foldUpdates(create json.RawMessage, createPath, surfaceID string, updates []pending) (json.RawMessage, []string, Errors) {
	var errs Errors
	add := func(path, msg string, policy bool) {
		errs = append(errs, Error{Code: CodeValidationFailed, SurfaceID: surfaceID, Path: path, Message: msg, Policy: policy})
	}
	var msg map[string]any
	dec := json.NewDecoder(bytes.NewReader(create))
	dec.UseNumber()
	_ = dec.Decode(&msg)
	cs, _ := msg["createSurface"].(map[string]any)
	comps, _ := cs["components"].([]any)
	index := map[string]int{}
	// origins[i] is where comps[i] was sent.
	origins := make([]string, len(comps))
	for i := range comps {
		origins[i] = fmt.Sprintf("%s/createSurface/components/%d", createPath, i)
	}
	for i, c := range comps {
		if m, ok := c.(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				if _, dup := index[id]; !dup {
					index[id] = i
				}
			}
		}
	}
	for _, u := range updates {
		var body map[string]any
		d := json.NewDecoder(bytes.NewReader(u.body))
		d.UseNumber()
		_ = d.Decode(&body)
		if sid, _ := body["surfaceId"].(string); sid != surfaceID {
			add(u.base+"/"+u.kind+"/surfaceId", fmt.Sprintf("%s is for surface %q, but the card's surface is %q: a card is one surface", u.kind, sid, surfaceID), true)
			continue
		}
		switch u.kind {
		case "updateComponents":
			more, _ := body["components"].([]any)
			inThis := map[string]bool{}
			for ci, c := range more {
				id := ""
				if m, ok := c.(map[string]any); ok {
					id, _ = m["id"].(string)
				}
				if id != "" && inThis[id] {
					add(fmt.Sprintf("%s/updateComponents/components/%d/id", u.base, ci), fmt.Sprintf("duplicate component id %q in one updateComponents message", id), false)
					continue
				}
				inThis[id] = true
				if i, ok := index[id]; ok && id != "" {
					comps[i] = c
					origins[i] = fmt.Sprintf("%s/updateComponents/components/%d", u.base, ci)
					continue
				}
				if id != "" {
					index[id] = len(comps)
				}
				comps = append(comps, c)
				origins = append(origins, fmt.Sprintf("%s/updateComponents/components/%d", u.base, ci))
				if len(comps) > MaxComponents*2 {
					add(u.base+"/updateComponents/components", fmt.Sprintf("updates bring the card past %d components; the limit is %d", MaxComponents*2, MaxComponents), true)
					return nil, nil, errs
				}
			}
		case "updateDataModel":
			path, _ := body["path"].(string)
			if path == "" || path == "/" {
				if _, isObj := body["value"].(map[string]any); !isObj {
					add(u.base+"/updateDataModel/value", "the data model must be an object: replace the whole of it with an object, or set a path inside it", false)
					continue
				}
			}
			next, err := setPointer(cs["dataModel"], path, body["value"])
			if err != nil {
				add(u.base+"/updateDataModel/path", err.Error(), false)
				continue
			}
			if next == nil {
				delete(cs, "dataModel")
			} else {
				cs["dataModel"] = next
				if depth(next) > MaxDataModelDepth {
					add(u.base+"/updateDataModel", fmt.Sprintf("dataModel nests deeper than %d levels", MaxDataModelDepth), true)
				}
			}
		}
	}
	if len(errs) > 0 {
		return nil, nil, errs
	}
	cs["components"] = comps
	out, _ := json.Marshal(msg)
	return out, origins, nil
}

// setPointer sets value at the JSON pointer path in doc and returns the new
// document. A nil value deletes what is at path. An empty path or "/" is the
// whole document.
func setPointer(doc any, path string, value any) (any, error) {
	if path == "" || path == "/" {
		return value, nil
	}
	if !validPointer(path) || path[0] != '/' {
		return nil, fmt.Errorf("invalid path %q: a path starts with '/' and '~' must be followed by 0 or 1", path)
	}
	parts := strings.Split(path[1:], "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
	}
	return setParts(doc, parts, value)
}

func setParts(doc any, parts []string, value any) (any, error) {
	key := parts[0]
	last := len(parts) == 1
	switch t := doc.(type) {
	case []any:
		i := len(t)
		if key != "-" {
			n, err := strconv.Atoi(key)
			if err != nil || n < 0 || n > len(t) {
				return nil, fmt.Errorf("path step %q is not a position in the list", key)
			}
			i = n
		}
		var child any
		if i < len(t) {
			child = t[i]
		}
		if last && value == nil {
			if i < len(t) {
				t = append(t[:i:i], t[i+1:]...)
			}
			return t, nil
		}
		nv := value
		if !last {
			var err error
			if nv, err = setParts(child, parts[1:], value); err != nil {
				return nil, err
			}
		}
		if i == len(t) {
			return append(t, nv), nil
		}
		t[i] = nv
		return t, nil
	case map[string]any:
		if last && value == nil {
			delete(t, key)
			return t, nil
		}
		nv := value
		if !last {
			var err error
			if nv, err = setParts(t[key], parts[1:], value); err != nil {
				return nil, err
			}
		}
		t[key] = nv
		return t, nil
	case nil:
		if value == nil {
			return nil, nil
		}
		return setParts(map[string]any{}, parts, value)
	}
	return nil, fmt.Errorf("path step %q goes into a value that holds no members", key)
}

// checkOpenURL returns why a literal openUrl address is refused, or "". The
// web app checks again when the button is clicked, since an address can
// also come from the data model.
func checkOpenURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return fmt.Sprintf("openUrl address %q is not an absolute http or https address", s)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return fmt.Sprintf("openUrl address %q has no host", s)
		}
		return ""
	}
	return fmt.Sprintf("openUrl address %q is refused: only https and http addresses are accepted", s)
}

// expressionCallsOpenURL reports whether s holds a ${...} expression that
// calls openUrl. A backslash escapes the next character, so "\\${" is text.
func expressionCallsOpenURL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] != '$' || i+1 >= len(s) || s[i+1] != '{' {
			continue
		}
		depth, j := 0, i+1
		for ; j < len(s); j++ {
			if s[j] == '\\' {
				j++
				continue
			}
			if s[j] == '{' {
				depth++
			} else if s[j] == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		if j > len(s) {
			j = len(s)
		}
		if openURLCall.MatchString(s[i:min(j, len(s))]) {
			return true
		}
		i = j
	}
	return false
}

var openURLCall = regexp.MustCompile(`\bopenUrl\s*\(`)

// pruneStored drops the components that came from the stored card (origin in
// the createSurface message) and are not reachable from root. Components that
// came from an update stay, so validation still refuses them.
func pruneStored(create json.RawMessage, createPath string, origins []string) (json.RawMessage, []string) {
	var msg map[string]any
	dec := json.NewDecoder(bytes.NewReader(create))
	dec.UseNumber()
	if dec.Decode(&msg) != nil {
		return create, origins
	}
	cs, _ := msg["createSurface"].(map[string]any)
	comps, _ := cs["components"].([]any)
	byID := map[string]*component{}
	for i, c := range comps {
		if m, ok := c.(map[string]any); ok {
			id, _ := m["id"].(string)
			typ, _ := m["component"].(string)
			if _, dup := byID[id]; id != "" && !dup {
				byID[id] = &component{id: id, typ: typ, index: i, props: m}
			}
		}
	}
	reach := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		c := byID[id]
		if c == nil || reach[id] {
			return
		}
		reach[id] = true
		for _, r := range childRefs(c) {
			walk(r)
		}
	}
	walk("root")
	stored := createPath + "/createSurface/components/"
	var keep []any
	var keepOrigins []string
	for i, c := range comps {
		id := ""
		if m, ok := c.(map[string]any); ok {
			id, _ = m["id"].(string)
		}
		if !reach[id] && i < len(origins) && strings.HasPrefix(origins[i], stored) {
			continue
		}
		keep = append(keep, c)
		keepOrigins = append(keepOrigins, origins[i])
	}
	cs["components"] = keep
	out, _ := json.Marshal(msg)
	return out, keepOrigins
}
