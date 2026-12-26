// Package web is Kuda (δ&)'s web-native standard library absorbing GoSX's
// server-first HTML SSR, reactive signals, @island compilation (freestanding
// wasm32 + Micro-ES2022 Plan 9 /nav, /dom, /gpu capability bridge), progressive
// Server Actions, and agent-native WebMCP into a single zero-node_modules package.
package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Attr represents a typed HTML attribute on an element node.
type Attr struct {
	Name  string
	Value string
	Bool  bool // Render as boolean attribute (name only when true; omitted when false).
	True  bool // Used when Bool is true.
}

// A constructs a string-valued HTML attribute.
func A(name, value string) Attr { return Attr{Name: name, Value: value} }

// BoolAttr constructs a boolean HTML attribute.
func BoolAttr(name string, on bool) Attr { return Attr{Name: name, Bool: true, True: on} }

// ID constructs an id attribute.
func ID(id string) Attr { return A("id", id) }

// Class constructs a class attribute.
func Class(cls string) Attr { return A("class", cls) }

// Data constructs a data-* attribute.
func Data(key, value string) Attr { return A("data-"+key, value) }

// Aria constructs an aria-* attribute.
func Aria(key, value string) Attr { return A("aria-"+key, value) }

// NodeKind discriminates typed SSR node variants.
type NodeKind uint8

const (
	NodeElement NodeKind = iota + 1
	NodeText
	NodeFragment
	NodeSlot
	NodeIsland
	NodeCanvas3D
)

// Node is a typed, XSS-safe server-first DOM node.
type Node struct {
	Kind     NodeKind
	Tag      string
	Text     string
	Attrs    []Attr
	Children []Node

	// Metadata used for progressive enhancement and capability tracking.
	ManagedNav     bool
	ManagedForm    bool
	ViewTransition bool
	SlotName       string
	Island         *IslandSpec
	Canvas3D       *Canvas3DSpec
}

// IslandSpec describes a hydrated @island mount point compatible with GoSX
// GSXM (ABIVersion=5) mailboxes and Kuda freestanding wasm32 artifacts.
type IslandSpec struct {
	ID         string
	Component  string
	PropsJSON  []byte
	PropsBin   []byte
	AssetHash  string // "sha256:..." digest of the compiled wasm32 island asset.
	ABIVersion uint32
	WasmURL    string
}

// Canvas3DSpec describes a Plan 9 /gpu 3D rendering canvas mount.
type Canvas3DSpec struct {
	ID         string
	Width      int
	Height     int
	ShaderName string
	Backend    string // "webgpu" (default) or "webgl2"
	Fallback   string // Accessible fallback text when canvas is unavailable.
}

// El constructs a typed HTML element node.
func El(tag string, attrs []Attr, children ...Node) Node {
	return Node{
		Kind:     NodeElement,
		Tag:      tag,
		Attrs:    append([]Attr(nil), attrs...),
		Children: append([]Node(nil), children...),
	}
}

// Text constructs an auto-escaped text node.
func Text(s string) Node {
	return Node{Kind: NodeText, Text: s}
}

// Frag groups sibling nodes without emitting a wrapper element.
func Frag(children ...Node) Node {
	return Node{Kind: NodeFragment, Children: append([]Node(nil), children...)}
}

// Slot declares a named composition slot with optional fallback content.
func Slot(name string, fallback ...Node) Node {
	return Node{
		Kind:     NodeSlot,
		SlotName: name,
		Children: append([]Node(nil), fallback...),
	}
}

// PersistSlot declares a persistent layout/streaming slot preserving its DOM
// subtree across managed navigations and targeted by out-of-order Suspense SSR.
func PersistSlot(name string, fallback ...Node) Node {
	return El("div", []Attr{
		A("data-kd-slot-target", name),
		A("data-kd-persist", name),
	}, fallback...)
}

// LinkOptions configures a managed navigation <a data-gosx-link> anchor.
type LinkOptions struct {
	Prefetch       string // "hover" (default), "viewport", "focus", "none", or "off"
	ViewTransition bool
	PersistKey     string // Optional `data-kd-persist` layout key.
	Native         bool   // Opt out of managed SPA interception.
	Class          string
	ID             string
	Attrs          []Attr
}

// Link constructs a typed anchor wired to Kuda's < 1.5 KiB Plan 9 /nav loader.
func Link(href string, opts LinkOptions, children ...Node) Node {
	attrs := []Attr{A("href", href)}
	if opts.ID != "" {
		attrs = append(attrs, ID(opts.ID))
	}
	if opts.Class != "" {
		attrs = append(attrs, Class(opts.Class))
	}
	managed := !opts.Native
	if managed {
		prefetch := opts.Prefetch
		if prefetch == "" {
			prefetch = "hover"
		}
		attrs = append(attrs,
			A("data-gosx-link", ""),
			A("data-gosx-prefetch", prefetch),
			A("data-kd-prefetch", prefetch),
		)
		if opts.ViewTransition {
			attrs = append(attrs,
				A("data-gosx-view-transition", ""),
				A("data-kd-view-transition", ""),
			)
		}
		if opts.PersistKey != "" {
			attrs = append(attrs, A("data-kd-persist", opts.PersistKey))
		}
	} else {
		attrs = append(attrs, A("data-gosx-native", ""))
	}
	attrs = append(attrs, opts.Attrs...)
	return Node{
		Kind:           NodeElement,
		Tag:            "a",
		Attrs:          attrs,
		Children:       append([]Node(nil), children...),
		ManagedNav:     managed,
		ViewTransition: opts.ViewTransition,
	}
}

// FormOptions configures a progressive <form data-gosx-action> submission.
type FormOptions struct {
	Method         string // Defaults to "POST".
	CSRFToken      string // When non-empty, emits hidden input name="_kd_csrf".
	ViewTransition bool
	Native         bool
	Class          string
	ID             string
	Attrs          []Attr
}

// Form constructs a progressive form that works with zero JS and upgrades
// seamlessly through Kuda's Plan 9 /nav loader when available.
func Form(action string, opts FormOptions, children ...Node) Node {
	method := opts.Method
	if method == "" {
		method = "POST"
	}
	attrs := []Attr{
		A("action", action),
		A("method", method),
	}
	if opts.ID != "" {
		attrs = append(attrs, ID(opts.ID))
	}
	if opts.Class != "" {
		attrs = append(attrs, Class(opts.Class))
	}
	managed := !opts.Native
	if managed {
		attrs = append(attrs, A("data-gosx-action", action))
		if opts.ViewTransition {
			attrs = append(attrs, A("data-gosx-view-transition", ""))
		}
	} else {
		attrs = append(attrs, A("data-gosx-native", ""))
	}
	attrs = append(attrs, opts.Attrs...)

	kids := make([]Node, 0, len(children)+1)
	if opts.CSRFToken != "" {
		kids = append(kids, El("input", []Attr{
			A("type", "hidden"),
			A("name", CSRFInputName),
			A("value", opts.CSRFToken),
		}))
	}
	kids = append(kids, children...)
	return Node{
		Kind:           NodeElement,
		Tag:            "form",
		Attrs:          attrs,
		Children:       kids,
		ManagedForm:    managed,
		ViewTransition: opts.ViewTransition,
	}
}

// Canvas3DOptions configures a WebGPU/WebGL2 3D viewport mount.
type Canvas3DOptions struct {
	Width      int
	Height     int
	ShaderName string
	Backend    string // "webgpu" (default) or "webgl2"
	Class      string
	Fallback   string
	Attrs      []Attr
}

// Canvas3D constructs a typed <canvas> mount wired for Kuda's std/gfx3d /gpu stream.
func Canvas3D(id string, opts Canvas3DOptions) Node {
	w := opts.Width
	if w <= 0 {
		w = 640
	}
	h := opts.Height
	if h <= 0 {
		h = 360
	}
	backend := opts.Backend
	if backend == "" {
		backend = "webgpu"
	}
	attrs := []Attr{
		ID(id),
		A("width", fmt.Sprintf("%d", w)),
		A("height", fmt.Sprintf("%d", h)),
		A("data-kd-canvas3d", ""),
		A("data-kd-backend", backend),
	}
	if opts.ShaderName != "" {
		attrs = append(attrs, A("data-kd-shader", opts.ShaderName))
	}
	if opts.Class != "" {
		attrs = append(attrs, Class(opts.Class))
	}
	attrs = append(attrs, opts.Attrs...)
	spec := &Canvas3DSpec{
		ID:         id,
		Width:      w,
		Height:     h,
		ShaderName: opts.ShaderName,
		Backend:    backend,
		Fallback:   opts.Fallback,
	}
	var kids []Node
	if opts.Fallback != "" {
		kids = append(kids, Text(opts.Fallback))
	}
	return Node{
		Kind:     NodeCanvas3D,
		Tag:      "canvas",
		Attrs:    attrs,
		Children: kids,
		Canvas3D: spec,
	}
}

// CanvasBoardProps configures a GoSX-compatible 2D/3D board or scene3d/Selena
// shader viewport mount (`<canvas>`).
type CanvasBoardProps struct {
	ID         string
	Width      int
	Height     int
	Backend    string // "webgpu" (default), "webgl2", or "canvas2d"
	ShaderName string // Optional Selena / scene3d shader pipeline name.
	SceneProps any    // Optional JSON-serializable initial board/scene state.
	Class      string
	Fallback   string
	TabIndex   *int
}

// CanvasBoard constructs a typed `<canvas>` slot aligned with GoSX's CanvasBoard
// contract and Kuda's `scene3d` / Selena shader pipeline.
func CanvasBoard(props CanvasBoardProps) (Node, error) {
	id := props.ID
	if id == "" {
		id = "kd-canvasboard"
	}
	w, h := props.Width, props.Height
	if w <= 0 && h <= 0 {
		w, h = 1280, 720
	} else {
		if w <= 0 {
			w = 640
		}
		if h <= 0 {
			h = 360
		}
	}
	backend := props.Backend
	if backend == "" {
		backend = "webgpu"
	}
	surfaceKind := "canvas2d"
	if backend == "webgpu" || backend == "webgl2" {
		surfaceKind = "scene3d"
	}
	attrs := []Attr{
		ID(id),
		A("width", fmt.Sprintf("%d", w)),
		A("height", fmt.Sprintf("%d", h)),
		A("data-kd-canvas-board", "1"),
		A("data-kd-surface-kind", surfaceKind),
		A("data-kd-canvas3d", ""),
		A("data-kd-backend", backend),
	}
	if props.ShaderName != "" {
		attrs = append(attrs, A("data-kd-shader", props.ShaderName))
	}
	if props.SceneProps != nil {
		raw, err := json.Marshal(props.SceneProps)
		if err != nil {
			return Node{}, fmt.Errorf("web: marshal CanvasBoard %q props: %w", id, err)
		}
		attrs = append(attrs, A("data-kd-scene-props", string(raw)))
	}
	if props.Class != "" {
		attrs = append(attrs, Class(props.Class))
	}
	if props.TabIndex != nil {
		attrs = append(attrs, A("tabindex", fmt.Sprintf("%d", *props.TabIndex)))
	}
	var kids []Node
	if props.Fallback != "" {
		kids = append(kids, Text(props.Fallback))
	}
	return Node{
		Kind:     NodeCanvas3D,
		Tag:      "canvas",
		Attrs:    attrs,
		Children: kids,
		Canvas3D: &Canvas3DSpec{
			ID:         id,
			Width:      w,
			Height:     h,
			ShaderName: props.ShaderName,
			Backend:    backend,
			Fallback:   props.Fallback,
		},
	}, nil
}

// IslandOptions configures an interactive @island mount.
type IslandOptions struct {
	AssetHash string // Optional "sha256:..." digest; computed automatically when BuildAppBundle runs.
	WasmURL   string
	Class     string
	Fallback  []Node // Server-rendered initial DOM inside the mount wrapper.
	Attrs     []Attr
	PropsBin  []byte // Optional raw binary props payload (takes precedence for hash when JSON empty).
}

// IslandMount constructs a typed GoSX-compatible @island mount node carrying
// serialized props, ABIVersion=5 contract metadata, and a SHA-256 asset hash.
func IslandMount(id, component string, props any, opts IslandOptions) (Node, error) {
	if id == "" || component == "" {
		return Node{}, fmt.Errorf("web: IslandMount requires non-empty id and component")
	}
	var propsJSON []byte
	if props != nil {
		if raw, ok := props.([]byte); ok && len(opts.PropsBin) == 0 {
			opts.PropsBin = append([]byte(nil), raw...)
		} else {
			b, err := json.Marshal(props)
			if err != nil {
				return Node{}, fmt.Errorf("web: marshal island %q props: %w", component, err)
			}
			propsJSON = b
		}
	}
	spec := &IslandSpec{
		ID:         id,
		Component:  component,
		PropsJSON:  propsJSON,
		PropsBin:   append([]byte(nil), opts.PropsBin...),
		AssetHash:  opts.AssetHash,
		ABIVersion: GSXMABIVersion,
		WasmURL:    opts.WasmURL,
	}
	attrs := []Attr{
		ID(id),
		A("data-gosx-island", component),
		A("data-kd-abi", fmt.Sprintf("%d", GSXMABIVersion)),
	}
	if opts.Class != "" {
		attrs = append(attrs, Class(opts.Class))
	}
	if opts.AssetHash != "" {
		attrs = append(attrs, A("data-kd-hash", opts.AssetHash))
	}
	if opts.WasmURL != "" {
		attrs = append(attrs, A("data-kd-wasm", opts.WasmURL))
	}
	if len(propsJSON) > 0 {
		attrs = append(attrs, A("data-kd-props", string(propsJSON)))
	}
	if len(spec.PropsBin) > 0 {
		sum := sha256.Sum256(spec.PropsBin)
		attrs = append(attrs, A("data-kd-props-bin-sha256", hex.EncodeToString(sum[:])))
	}
	attrs = append(attrs, opts.Attrs...)
	return Node{
		Kind:     NodeIsland,
		Tag:      "div",
		Attrs:    attrs,
		Children: append([]Node(nil), opts.Fallback...),
		Island:   spec,
	}, nil
}

// HasManagedNav reports whether n or any descendant uses managed /nav links or forms.
func (n Node) HasManagedNav() bool {
	if n.ManagedNav || n.ManagedForm {
		return true
	}
	for _, c := range n.Children {
		if c.HasManagedNav() {
			return true
		}
	}
	return false
}

// HasIslands reports whether n or any descendant contains an IslandMount.
func (n Node) HasIslands() bool {
	if n.Kind == NodeIsland {
		return true
	}
	for _, c := range n.Children {
		if c.HasIslands() {
			return true
		}
	}
	return false
}

// HasCanvas3D reports whether n or any descendant contains a Canvas3D mount.
func (n Node) HasCanvas3D() bool {
	if n.Kind == NodeCanvas3D {
		return true
	}
	for _, c := range n.Children {
		if c.HasCanvas3D() {
			return true
		}
	}
	return false
}

// NeedsClientJS returns false for pure static server-rendered pages (Zero-JS SSR).
func (n Node) NeedsClientJS() bool {
	return n.HasManagedNav() || n.HasIslands() || n.HasCanvas3D()
}

// cloneWithIslandMeta returns a deep copy of n with AssetHash/WasmURL filled on
// any IslandMount nodes that left them blank.
func (n Node) cloneWithIslandMeta(assetHash, wasmURL string) Node {
	cp := n
	if len(n.Attrs) > 0 {
		cp.Attrs = append([]Attr(nil), n.Attrs...)
	}
	if n.Island != nil {
		is := *n.Island
		if len(is.PropsJSON) > 0 {
			is.PropsJSON = append([]byte(nil), is.PropsJSON...)
		}
		if len(is.PropsBin) > 0 {
			is.PropsBin = append([]byte(nil), is.PropsBin...)
		}
		if is.AssetHash == "" && assetHash != "" {
			is.AssetHash = assetHash
			cp.Attrs = setOrReplaceAttr(cp.Attrs, "data-kd-hash", assetHash)
		}
		if is.WasmURL == "" && wasmURL != "" {
			is.WasmURL = wasmURL
			cp.Attrs = setOrReplaceAttr(cp.Attrs, "data-kd-wasm", wasmURL)
		}
		cp.Island = &is
	}
	if len(n.Children) > 0 {
		cp.Children = make([]Node, len(n.Children))
		for i, c := range n.Children {
			cp.Children[i] = c.cloneWithIslandMeta(assetHash, wasmURL)
		}
	}
	return cp
}

func setOrReplaceAttr(attrs []Attr, name, value string) []Attr {
	for i := range attrs {
		if attrs[i].Name == name {
			attrs[i].Value = value
			attrs[i].Bool = false
			return attrs
		}
	}
	return append(attrs, A(name, value))
}
