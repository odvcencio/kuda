package web

import (
	"fmt"
	"strings"
)

// A11yFinding reports an accessibility issue discovered by AuditA11y.
type A11yFinding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // "error" or "warning"
	Element  string `json:"element"`
	Message  string `json:"message"`
}

// Dialog constructs an accessible modal dialog with role="dialog", aria-modal,
// and aria-labelledby bound to its heading.
func Dialog(id, title string, open bool, body ...Node) Node {
	titleID := id + "-title"
	attrs := []Attr{
		ID(id),
		A("role", "dialog"),
		Aria("modal", "true"),
		Aria("labelledby", titleID),
		BoolAttr("open", open),
	}
	children := make([]Node, 0, len(body)+1)
	children = append(children, El("h2", []Attr{ID(titleID)}, Text(title)))
	children = append(children, body...)
	return El("dialog", attrs, children...)
}

// TabItem defines one tab button and associated panel for Tabs.
type TabItem struct {
	ID       string
	Label    string
	Panel    Node
	Selected bool
}

// Tabs constructs an accessible WAI-ARIA tablist + tabpanel group.
func Tabs(id string, items []TabItem) Node {
	tabBtns := make([]Node, 0, len(items))
	panels := make([]Node, 0, len(items))
	for i, it := range items {
		tid := fmt.Sprintf("%s-tab-%s", id, it.ID)
		pid := fmt.Sprintf("%s-panel-%s", id, it.ID)
		sel := it.Selected
		if !sel && i == 0 {
			anySel := false
			for _, x := range items {
				if x.Selected {
					anySel = true
					break
				}
			}
			if !anySel {
				sel = true
			}
		}
		tabIndex := "-1"
		if sel {
			tabIndex = "0"
		}
		tabBtns = append(tabBtns, El("button", []Attr{
			ID(tid),
			A("type", "button"),
			A("role", "tab"),
			Aria("selected", fmt.Sprintf("%t", sel)),
			Aria("controls", pid),
			A("tabindex", tabIndex),
		}, Text(it.Label)))
		panels = append(panels, El("div", []Attr{
			ID(pid),
			A("role", "tabpanel"),
			Aria("labelledby", tid),
			BoolAttr("hidden", !sel),
		}, it.Panel))
	}
	kids := make([]Node, 0, len(panels)+1)
	kids = append(kids, El("div", []Attr{ID(id + "-list"), A("role", "tablist")}, tabBtns...))
	kids = append(kids, panels...)
	return El("div", []Attr{ID(id), Class("kd-tabs")}, kids...)
}

// Toast constructs an accessible polite or assertive status notification.
func Toast(id, message string, assertive bool) Node {
	role := "status"
	live := "polite"
	if assertive {
		role = "alert"
		live = "assertive"
	}
	return El("div", []Attr{
		ID(id),
		Class("kd-toast"),
		A("role", role),
		Aria("live", live),
		Aria("atomic", "true"),
	}, Text(message))
}

// LiveRegion constructs a declarative ARIA live region for progressive updates.
func LiveRegion(id string, assertive bool, children ...Node) Node {
	role := "status"
	live := "polite"
	if assertive {
		role = "alert"
		live = "assertive"
	}
	return El("div", []Attr{
		ID(id),
		A("role", role),
		Aria("live", live),
		Aria("atomic", "true"),
	}, children...)
}

// SkipLink constructs a keyboard skip-navigation anchor bypassing repeated chrome.
func SkipLink(targetID, label string) Node {
	if label == "" {
		label = "Skip to main content"
	}
	return El("a", []Attr{
		Class("kd-skip-link"),
		A("href", "#"+strings.TrimPrefix(targetID, "#")),
		A("data-gosx-native", ""),
	}, Text(label))
}

// FormFieldSpec configures an accessible labeled form control with error binding.
type FormFieldSpec struct {
	ID          string
	Name        string
	Label       string
	Type        string // "text" (default), "email", "number", "password", "select", "textarea", "checkbox"
	Value       string
	Placeholder string
	HelpText    string
	Error       string
	Required    bool
	Options     []string // Used when Type == "select".
}

// FormField constructs a `<label for>`-bound control with automatic `aria-invalid`
// and `aria-describedby` bindings for help and validation error text.
func FormField(spec FormFieldSpec) Node {
	fieldID := spec.ID
	if fieldID == "" {
		fieldID = "field-" + spec.Name
	}
	fieldType := strings.ToLower(strings.TrimSpace(spec.Type))
	if fieldType == "" {
		fieldType = "text"
	}
	var describedBy []string
	helpID := fieldID + "-help"
	errID := fieldID + "-err"
	if spec.HelpText != "" {
		describedBy = append(describedBy, helpID)
	}
	if spec.Error != "" {
		describedBy = append(describedBy, errID)
	}

	ctrlAttrs := []Attr{ID(fieldID), A("name", spec.Name)}
	if spec.Required {
		ctrlAttrs = append(ctrlAttrs, BoolAttr("required", true), Aria("required", "true"))
	}
	if spec.Error != "" {
		ctrlAttrs = append(ctrlAttrs, Aria("invalid", "true"))
	}
	if len(describedBy) > 0 {
		ctrlAttrs = append(ctrlAttrs, Aria("describedby", strings.Join(describedBy, " ")))
	}
	if spec.Placeholder != "" && fieldType != "select" && fieldType != "checkbox" {
		ctrlAttrs = append(ctrlAttrs, A("placeholder", spec.Placeholder))
	}

	var control Node
	switch fieldType {
	case "textarea":
		control = El("textarea", ctrlAttrs, Text(spec.Value))
	case "select":
		opts := make([]Node, 0, len(spec.Options))
		for _, opt := range spec.Options {
			opts = append(opts, El("option", []Attr{
				A("value", opt),
				BoolAttr("selected", opt == spec.Value),
			}, Text(opt)))
		}
		control = El("select", ctrlAttrs, opts...)
	case "checkbox":
		ctrlAttrs = append(ctrlAttrs, A("type", "checkbox"), BoolAttr("checked", spec.Value == "true" || spec.Value == "on" || spec.Value == "1"))
		control = El("input", ctrlAttrs)
	default:
		ctrlAttrs = append(ctrlAttrs, A("type", fieldType))
		if spec.Value != "" {
			ctrlAttrs = append(ctrlAttrs, A("value", spec.Value))
		}
		control = El("input", ctrlAttrs)
	}

	kids := []Node{
		El("label", []Attr{A("for", fieldID)}, Text(spec.Label)),
		control,
	}
	if spec.HelpText != "" {
		kids = append(kids, El("p", []Attr{ID(helpID), Class("kd-help")}, Text(spec.HelpText)))
	}
	if spec.Error != "" {
		kids = append(kids, El("p", []Attr{ID(errID), Class("kd-error"), A("role", "alert")}, Text(spec.Error)))
	}
	return El("div", []Attr{Class("kd-field")}, kids...)
}

// DataTableSpec configures an accessible HTML table with caption and column scopes.
type DataTableSpec struct {
	ID      string
	Caption string
	Headers []string
	Rows    [][]Node
}

// DataTable constructs a semantic `<table>` with `<caption>` and `<th scope="col">`.
func DataTable(spec DataTableSpec) Node {
	var attrs []Attr
	if spec.ID != "" {
		attrs = append(attrs, ID(spec.ID))
	}
	attrs = append(attrs, Class("kd-table"))
	var kids []Node
	if spec.Caption != "" {
		kids = append(kids, El("caption", nil, Text(spec.Caption)))
	}
	headCells := make([]Node, 0, len(spec.Headers))
	for _, h := range spec.Headers {
		headCells = append(headCells, El("th", []Attr{A("scope", "col")}, Text(h)))
	}
	kids = append(kids, El("thead", nil, El("tr", nil, headCells...)))
	bodyRows := make([]Node, 0, len(spec.Rows))
	for _, row := range spec.Rows {
		cells := make([]Node, 0, len(row))
		for _, cell := range row {
			cells = append(cells, El("td", nil, cell))
		}
		bodyRows = append(bodyRows, El("tr", nil, cells...))
	}
	kids = append(kids, El("tbody", nil, bodyRows...))
	return El("table", attrs, kids...)
}

// AuditA11y statically checks root for common accessibility defects:
//   - img elements missing alt
//   - unlabeled button / input / select / textarea controls
//   - duplicate DOM ids
//   - skipped heading levels or missing h1 when headings are present
//   - non-interactive div/span misuse (role=button/link without tabindex)
//   - dialog elements missing aria-label or aria-labelledby
func AuditA11y(root Node) []A11yFinding {
	ids := make(map[string]int)
	labelsFor := make(map[string]bool)
	var headings []int
	var controls []Node
	var findings []A11yFinding

	var collect func(n Node)
	collect = func(n Node) {
		if n.Kind == NodeElement || n.Kind == NodeIsland || n.Kind == NodeCanvas3D {
			tag := strings.ToLower(n.Tag)
			if id := attrVal(n, "id"); id != "" {
				ids[id]++
				if ids[id] == 2 {
					findings = append(findings, A11yFinding{
						Rule:     "duplicate-id",
						Severity: "error",
						Element:  tag,
						Message:  fmt.Sprintf("duplicate id %q", id),
					})
				}
			}
			if tag == "label" {
				if target := attrVal(n, "for"); target != "" {
					labelsFor[target] = true
				}
			}
			if len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6' {
				headings = append(headings, int(tag[1]-'0'))
			}
			switch tag {
			case "img":
				if !hasAttr(n, "alt") {
					findings = append(findings, A11yFinding{
						Rule:     "img-alt",
						Severity: "error",
						Element:  "img",
						Message:  "<img> is missing required alt attribute",
					})
				}
			case "button":
				if !hasAccessibleText(n) && attrVal(n, "aria-label") == "" && attrVal(n, "aria-labelledby") == "" {
					findings = append(findings, A11yFinding{
						Rule:     "button-label",
						Severity: "error",
						Element:  "button",
						Message:  "<button> has no accessible text, aria-label, or aria-labelledby",
					})
				}
			case "input", "select", "textarea":
				controls = append(controls, n)
			case "dialog":
				if attrVal(n, "aria-label") == "" && attrVal(n, "aria-labelledby") == "" {
					findings = append(findings, A11yFinding{
						Rule:     "dialog-label",
						Severity: "error",
						Element:  "dialog",
						Message:  "<dialog> is missing aria-label or aria-labelledby",
					})
				}
			case "div", "span":
				role := strings.ToLower(attrVal(n, "role"))
				if (role == "button" || role == "link") && !hasAttr(n, "tabindex") {
					findings = append(findings, A11yFinding{
						Rule:     "noninteractive-role",
						Severity: "error",
						Element:  tag,
						Message:  fmt.Sprintf("<%s role=%q> must include tabindex or use a native interactive element", tag, role),
					})
				}
				if role == "dialog" && attrVal(n, "aria-label") == "" && attrVal(n, "aria-labelledby") == "" {
					findings = append(findings, A11yFinding{
						Rule:     "dialog-label",
						Severity: "error",
						Element:  tag,
						Message:  fmt.Sprintf("<%s role=\"dialog\"> is missing aria-label or aria-labelledby", tag),
					})
				}
				if hasAttr(n, "tabindex") && role == "" {
					findings = append(findings, A11yFinding{
						Rule:     "noninteractive-role",
						Severity: "warning",
						Element:  tag,
						Message:  fmt.Sprintf("<%s tabindex> lacks a semantic ARIA role", tag),
					})
				}
			}
		}
		for _, c := range n.Children {
			collect(c)
		}
	}
	collect(root)

	for _, ctrl := range controls {
		tag := strings.ToLower(ctrl.Tag)
		typ := strings.ToLower(attrVal(ctrl, "type"))
		if tag == "input" && (typ == "hidden" || typ == "submit" || typ == "button" || typ == "reset") {
			continue
		}
		id := attrVal(ctrl, "id")
		if attrVal(ctrl, "aria-label") != "" || attrVal(ctrl, "aria-labelledby") != "" || (id != "" && labelsFor[id]) {
			continue
		}
		findings = append(findings, A11yFinding{
			Rule:     "input-label",
			Severity: "error",
			Element:  tag,
			Message:  fmt.Sprintf("<%s name=%q> has no matching <label for>, aria-label, or aria-labelledby", tag, attrVal(ctrl, "name")),
		})
	}

	if len(headings) > 0 {
		hasH1 := false
		prev := 0
		for _, lvl := range headings {
			if lvl == 1 {
				hasH1 = true
			}
			if prev > 0 && lvl > prev+1 {
				findings = append(findings, A11yFinding{
					Rule:     "heading-order",
					Severity: "error",
					Element:  fmt.Sprintf("h%d", lvl),
					Message:  fmt.Sprintf("heading level skipped from <h%d> to <h%d>", prev, lvl),
				})
			}
			prev = lvl
		}
		if !hasH1 {
			findings = append(findings, A11yFinding{
				Rule:     "heading-order",
				Severity: "warning",
				Element:  fmt.Sprintf("h%d", headings[0]),
				Message:  "document headings present without an <h1>",
			})
		}
	}
	return findings
}

func hasAttr(n Node, name string) bool {
	for _, a := range n.Attrs {
		if strings.EqualFold(a.Name, name) {
			return true
		}
	}
	return false
}

func attrVal(n Node, name string) string {
	for _, a := range n.Attrs {
		if strings.EqualFold(a.Name, name) {
			return a.Value
		}
	}
	return ""
}

func hasAccessibleText(n Node) bool {
	if n.Kind == NodeText && strings.TrimSpace(n.Text) != "" {
		return true
	}
	if strings.EqualFold(n.Tag, "img") && strings.TrimSpace(attrVal(n, "alt")) != "" {
		return true
	}
	for _, c := range n.Children {
		if hasAccessibleText(c) {
			return true
		}
	}
	return false
}
