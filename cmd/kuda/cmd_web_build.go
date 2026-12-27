package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/std/gfx3d"
	"github.com/odvcencio/kuda/std/web"
)

type webBuildReceipt struct {
	Schema       string                `json:"schema"`
	Module       string                `json:"module"`
	IslandSHA256 string                `json:"island_sha256,omitempty"`
	Capabilities []string              `json:"capabilities,omitempty"`
	WebSizes     web.ByteSummary       `json:"web_sizes"`
	Shaders      webBuildShaderReceipt `json:"shaders"`
	WasmReceipt  *ir.Receipt           `json:"wasm_receipt,omitempty"`
	JSReceipt    *ir.Receipt           `json:"js_receipt,omitempty"`
	CompileMS    float64               `json:"compile_ms"`
}

type webBuildShaderReceipt struct {
	Name         string               `json:"name"`
	BundleHash   string               `json:"bundle_hash"`
	Modules      []string             `json:"modules,omitempty"`
	SpecularMRT  bool                 `json:"specular_mrt,omitempty"`
	Layouts      []gfx3d.LayoutReport `json:"layouts"`
	WGSLBytes    int                  `json:"wgsl_bytes"`
	WGSLGzip     int                  `json:"wgsl_gzip"`
	GLSLBytes    int                  `json:"glsl_bytes"`
	GLSLGzip     int                  `json:"glsl_gzip"`
	MSLBytes     int                  `json:"msl_bytes"`
	MSLGzip      int                  `json:"msl_gzip"`
	TargetHashes map[string]string    `json:"target_sha256"`
}

func cmdWebBuild(args []string) error {
	fs := flag.NewFlagSet("web-build", flag.ContinueOnError)
	scene := fs.Bool("scene3d", false, "build a freestanding scene_frame WebGPU bundle")
	outDir := fs.String("o", "", "output bundle directory")
	title := fs.String("title", "Kuda (δ&) Web + 3D App", "SSR HTML page title")
	shaderName := fs.String("shader-name", "scene", "shader program identifier")
	lighting := fs.Bool("lighting", true, "enable opt-in GGX PBR lighting shader module")
	cinema := fs.Bool("cinema", false, "enable opt-in ACES Filmic cinema shader module")
	specularMRT := fs.Bool("specular-mrt", false, "emit additive SpecularMRT fragment variant")
	minify := fs.Bool("minify", true, "minify emitted ES2022 JS assets")
	iife := fs.Bool("iife", false, "wrap host bridge JS in a classic-script IIFE")
	verifyBuild := fs.Bool("verify", false, "formally verify .kdm @island components before emitting any artifacts")

	inFile, rest, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("unexpected extra argument %q", rest[0])
	}

	if *scene {
		if filepath.Ext(inFile) == ".kdm" || *verifyBuild {
			return fmt.Errorf("--scene3d requires a Kuda scene module, --verify is for .kdm")
		}
		// Resolve embedded imports when the entry file belongs to a package.
		if filepath.Ext(inFile) == ".kd" && isKudaProject(filepath.Dir(inFile)) {
			if _, err := os.Stat(inFile); err != nil {
				return err
			}
			inFile = filepath.Dir(inFile)
		}
		mod, name, err := loadCompileSingleOrProject(inFile, ir.TargetWasm32, true, false)
		if err != nil {
			return err
		}
		if _, err := prepareModuleForEmit(mod, emitPrepOptions{}); err != nil {
			return err
		}
		bundle, err := emitjs.EmitScene3DBrowserBundle(mod, name)
		if err != nil {
			return err
		}
		if *outDir == "" {
			*outDir = name + "_web"
		}
		return bundle.WriteDir(*outDir)
	}

	src, err := os.ReadFile(inFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", inFile, err)
	}
	if *outDir == "" {
		*outDir = defaultStem(inFile) + "_web"
	}

	t0 := time.Now()
	stem := defaultStem(inFile)

	if filepath.Ext(inFile) == ".kdm" {
		return buildKDMWeb(inFile, src, *outDir, *title, *verifyBuild, t0)
	}

	// 1. Build typed XSS-safe SSR page combining /nav, @island (ABIVersion=5), and /gpu Canvas3D.
	islandNode, err := web.IslandMount("scene-island", stem, map[string]any{
		"scene": *shaderName,
		"abi":   web.GSXMABIVersion,
	}, web.IslandOptions{
		WasmURL: "./app.wasm",
		Fallback: []web.Node{
			web.El("span", []web.Attr{web.ID("scene-tick")}, web.Text("0")),
		},
	})
	if err != nil {
		return err
	}
	tokens := &web.TokenSheet{
		Tokens: []web.CSSToken{
			{Name: "--kd-bg", Value: "#0b0f14"},
			{Name: "--kd-fg", Value: "#e6edf3"},
			{Name: "--kd-accent", Value: "#4cc9f0"},
		},
	}

	page := web.El("div", []web.Attr{web.Class("kd-shell")},
		web.El("header", nil,
			web.El("h1", nil, web.Text(*title)),
			web.El("nav", []web.Attr{web.Aria("label", "primary")},
				web.Link("/scenes", web.LinkOptions{Prefetch: "hover", ViewTransition: true}, web.Text("Scenes")),
				web.Link("/docs", web.LinkOptions{Prefetch: "hover"}, web.Text("Docs")),
			),
		),
		web.El("main", nil,
			web.Canvas3D("viewport", web.Canvas3DOptions{
				Width:      1280,
				Height:     720,
				ShaderName: *shaderName,
				Backend:    "webgpu",
				Fallback:   "WebGPU viewport",
			}),
			islandNode,
			web.Form("/actions/scene", web.FormOptions{ViewTransition: true},
				web.El("button", []web.Attr{web.A("type", "submit")}, web.Text("Step Scene")),
			),
		),
	)

	bundle, err := web.BuildAppBundle(inFile, src, page, web.BundleOptions{
		Minify:            *minify,
		IncludeNavLoader:  true,
		IncludeWasmBridge: true,
		IIFEBridge:        *iife,
		Title:             *title,
		Lang:              "en",
		Description:       "Zero-node_modules Kuda (δ&) std/web + std/gfx3d bundle",
		Tokens:            tokens,
		NavLoaderURL:      "./nav_loader.min.js",
		HostBridgeURL:     "./host_cap_bridge.min.js",
		WasmURL:           "./app.wasm",
	})
	if err != nil {
		return err
	}

	// 2. Compile author-once PBR shader program to WGSL, GLSL 300 es, and MSL with parity gates.
	var mods gfx3d.ShaderModuleFlag
	if *lighting {
		mods |= gfx3d.ModLighting
	}
	if *cinema {
		mods |= gfx3d.ModCinema
	}
	prog := gfx3d.DefaultPBRShaderProgram(*shaderName, mods, *specularMRT)
	sBundle, err := gfx3d.CompileShader(prog, gfx3d.TargetWGSL, gfx3d.TargetGLSL300ES, gfx3d.TargetMSL)
	if err != nil {
		return fmt.Errorf("compile shader %q: %w", *shaderName, err)
	}

	wgslBytes := []byte(sBundle.Artifacts[gfx3d.TargetWGSL].Source)
	esArt := sBundle.Artifacts[gfx3d.TargetGLSL300ES]
	glslBytes := []byte("// === vertex (GLSL 300 es) ===\n" + esArt.Vertex + "\n// === fragment (GLSL 300 es) ===\n" + esArt.Fragment)
	mslBytes := []byte(sBundle.Artifacts[gfx3d.TargetMSL].Source)

	wgslGz, _ := emitjs.GzipBest(wgslBytes)
	glslGz, _ := emitjs.GzipBest(glslBytes)
	mslGz, _ := emitjs.GzipBest(mslBytes)

	hashes := make(map[string]string, len(sBundle.Artifacts))
	for tgt, art := range sBundle.Artifacts {
		hashes[string(tgt)] = art.SHA256
	}
	rcpt := webBuildReceipt{
		Schema:       "kuda.web_build.v1",
		Module:       bundle.ModuleName,
		IslandSHA256: bundle.IslandSHA256,
		Capabilities: bundle.Capabilities,
		WebSizes:     bundle.Sizes,
		Shaders: webBuildShaderReceipt{
			Name:         sBundle.Name,
			BundleHash:   sBundle.BundleHash,
			Modules:      sBundle.Modules,
			SpecularMRT:  sBundle.SpecularMRT,
			Layouts:      sBundle.Layouts,
			WGSLBytes:    len(wgslBytes),
			WGSLGzip:     len(wgslGz),
			GLSLBytes:    len(glslBytes),
			GLSLGzip:     len(glslGz),
			MSLBytes:     len(mslBytes),
			MSLGzip:      len(mslGz),
			TargetHashes: hashes,
		},
		WasmReceipt: bundle.WasmReceipt,
		JSReceipt:   bundle.Receipt,
		CompileMS:   float64(time.Since(t0).Microseconds()) / 1000.0,
	}
	rcptBytes, err := json.MarshalIndent(rcpt, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal receipt: %w", err)
	}
	rcptBytes = append(rcptBytes, '\n')

	// 3. Write complete bundle directory.
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", *outDir, err)
	}
	artifacts := []struct {
		name string
		data []byte
		gz   int
	}{
		{"index.html", bundle.IndexHTML, bundle.Sizes.IndexHTMLGzip},
		{"nav_loader.min.js", bundle.NavLoaderJS, bundle.Sizes.NavLoaderGzip},
		{"host_cap_bridge.min.js", bundle.HostBridgeJS, bundle.Sizes.HostBridgeGzip},
		{"app.wasm", bundle.IslandWasm, bundle.Sizes.IslandWasmGzip},
		{"scene.wgsl", wgslBytes, len(wgslGz)},
		{"scene.glsl", glslBytes, len(glslGz)},
		{"scene.msl", mslBytes, len(mslGz)},
		{"app.kdreceipt.json", rcptBytes, 0},
	}
	for _, a := range artifacts {
		if err := os.WriteFile(filepath.Join(*outDir, a.name), a.data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", a.name, err)
		}
	}

	shaderRaw := len(wgslBytes) + len(glslBytes) + len(mslBytes)
	shaderGz := len(wgslGz) + len(glslGz) + len(mslGz)
	fmt.Printf("web-build %s -> %s (module=%s caps=%v compile=%.2f ms)\n",
		inFile, *outDir, bundle.ModuleName, bundle.Capabilities, rcpt.CompileMS)
	for _, a := range artifacts {
		if a.gz > 0 {
			fmt.Printf("  %-24s %6d B raw  %6d B gzip\n", a.name, len(a.data), a.gz)
		} else {
			fmt.Printf("  %-24s %6d B raw\n", a.name, len(a.data))
		}
	}
	fmt.Printf("  %-24s %6d B raw  %6d B gzip (web+wasm)\n", "TOTAL(web+wasm)", bundle.Sizes.TotalRawBytes, bundle.Sizes.TotalGzipBytes)
	fmt.Printf("  %-24s %6d B raw  %6d B gzip (shaders: wgsl+glsl+msl)\n", "TOTAL(shaders)", shaderRaw, shaderGz)
	return nil
}

func buildKDMWeb(inFile string, src []byte, outDir, title string, verifyBuild bool, t0 time.Time) error {
	prog, diags, err := kdm.CompileEntry(inFile, src, nil)
	if err != nil {
		if len(diags) > 0 {
			return fmt.Errorf("compile %s:\n%s", inFile, kdm.RenderDiagnostics(diags))
		}
		return err
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		return err
	}

	var verifyRep *kdm.VerifyReport
	if verifyBuild {
		wasmMap := make(map[string]*kdm.IslandArtifact, len(bundle.Islands))
		for _, isl := range bundle.Islands {
			wasmMap[isl.Name] = isl
		}
		verifyRep = kdm.VerifyProgram(prog, src, kdm.VerifyOptions{
			MaxStates:       50000,
			WasmArtifacts:   wasmMap,
			ValidateLeanCST: true,
		})
		if !verifyRep.Verified {
			var b strings.Builder
			fmt.Fprintf(&b, "formal verification failed for %s (refusing to emit bundle):\n", inFile)
			if len(verifyRep.Diagnostics) > 0 {
				b.WriteString(kdm.RenderDiagnostics(verifyRep.Diagnostics))
				b.WriteByte('\n')
			}
			for _, cp := range verifyRep.Components {
				for _, ce := range cp.Counterexamples {
					fmt.Fprintf(&b, "  component %s [%s] %s: %s", cp.Component, ce.Kind, ce.Property, ce.Message)
					if len(ce.Steps) > 0 {
						fmt.Fprintf(&b, " steps=%v state=%v", ce.Steps, ce.State)
					}
					if len(ce.LassoCycle) > 0 {
						fmt.Fprintf(&b, " stem=%v cycle=%v", ce.LassoStem, ce.LassoCycle)
					}
					b.WriteByte('\n')
				}
			}
			return fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
		}
	}

	entry := ""
	if cp := prog.Components["App"]; cp != nil && cp.Pub {
		entry = "App"
	}
	if entry == "" {
		for _, name := range prog.Order {
			if cp := prog.Components[name]; cp != nil && cp.Pub {
				entry = name
				break
			}
		}
	}
	if entry == "" && len(prog.Order) > 0 {
		entry = prog.Order[0]
	}
	if entry == "" {
		return fmt.Errorf("no components found in %s", inFile)
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	sriHashes := make(map[string]string, len(bundle.Islands))
	var firstWasmURL, firstWasmSRI string
	for _, isl := range bundle.Islands {
		fn := isl.Name + ".wasm"
		if err := os.WriteFile(filepath.Join(outDir, fn), isl.Wasm, 0o644); err != nil {
			return err
		}
		sriHashes[fn] = isl.SRI
		if firstWasmURL == "" {
			firstWasmURL = "./" + fn
			firstWasmSRI = isl.SRI
		}
	}
	if bundle.ScopedCSS != "" {
		if err := os.WriteFile(filepath.Join(outDir, "scoped.css"), []byte(bundle.ScopedCSS), 0o644); err != nil {
			return err
		}
	}

	var proofFiles []string
	if verifyRep != nil {
		for _, cp := range verifyRep.Components {
			pRaw, err := kdm.MarshalProofReceipt(cp.Receipt)
			if err != nil {
				return err
			}
			pName := cp.Component + ".kdmproof.json"
			if err := os.WriteFile(filepath.Join(outDir, pName), pRaw, 0o644); err != nil {
				return err
			}
			proofFiles = append(proofFiles, pName)
			if cp.TLA != "" {
				if err := os.WriteFile(filepath.Join(outDir, cp.Component+".tla"), []byte(cp.TLA), 0o644); err != nil {
					return err
				}
			}
			if cp.TLACFG != "" {
				if err := os.WriteFile(filepath.Join(outDir, cp.Component+".cfg"), []byte(cp.TLACFG), 0o644); err != nil {
					return err
				}
			}
			if cp.Lean != "" {
				if err := os.WriteFile(filepath.Join(outDir, cp.Component+".lean"), []byte(cp.Lean), 0o644); err != nil {
					return err
				}
			}
		}
	}

	var htmlBuf strings.Builder
	pageRes, err := kdm.RenderPage(&htmlBuf, prog, entry, kdm.Props{
		"title": kdm.StrVal(title),
	}, kdm.PageOptions{
		Title:           title,
		WasmURL:         firstWasmURL,
		WasmSRI:         firstWasmSRI,
		ClientWasmBytes: bundle.TotalClientWasmBytes,
		ClientJSBytes:   bundle.TotalClientJSBytes,
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "index.html"), []byte(htmlBuf.String()), 0o644); err != nil {
		return err
	}

	rec := struct {
		Schema               string            `json:"schema"`
		Package              string            `json:"package"`
		Entry                string            `json:"entry"`
		Verified             bool              `json:"verified,omitempty"`
		ProofFiles           []string          `json:"proof_files,omitempty"`
		HTMLBytes            int               `json:"html_bytes"`
		ScopedCSSBytes       int               `json:"scoped_css_bytes"`
		TotalClientWasmBytes int               `json:"total_client_wasm_bytes"`
		TotalClientJSBytes   int               `json:"total_client_js_bytes"`
		HasIslands           bool              `json:"has_islands"`
		CSPHeader            string            `json:"csp_header"`
		StyleNonce           string            `json:"style_nonce"`
		SRIHashes            map[string]string `json:"sri_hashes,omitempty"`
		CompileMS            float64           `json:"compile_ms"`
	}{
		Schema:               "kuda.kdm_web_build.v1",
		Package:              prog.Package,
		Entry:                entry,
		Verified:             verifyRep != nil && verifyRep.Verified,
		ProofFiles:           proofFiles,
		HTMLBytes:            pageRes.HTMLBytes,
		ScopedCSSBytes:       len(bundle.ScopedCSS),
		TotalClientWasmBytes: bundle.TotalClientWasmBytes,
		TotalClientJSBytes:   bundle.TotalClientJSBytes,
		HasIslands:           pageRes.HasIslands,
		CSPHeader:            pageRes.CSPHeader,
		StyleNonce:           pageRes.StyleNonce,
		SRIHashes:            sriHashes,
		CompileMS:            float64(time.Since(t0).Microseconds()) / 1000.0,
	}
	recRaw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "app.kdreceipt.json"), recRaw, 0o644); err != nil {
		return err
	}

	verMsg := ""
	if verifyRep != nil {
		verMsg = fmt.Sprintf(" verified=%v proofs=%d", verifyRep.Verified, len(proofFiles))
	}
	fmt.Printf("web-build %s -> %s (pkg=%s entry=%s html=%d B css=%d B client_wasm=%d B client_js=%d B islands=%d%s compile=%.2f ms)\n",
		inFile, outDir, prog.Package, entry, pageRes.HTMLBytes, len(bundle.ScopedCSS),
		bundle.TotalClientWasmBytes, bundle.TotalClientJSBytes, len(bundle.Islands), verMsg, rec.CompileMS)
	return nil
}
