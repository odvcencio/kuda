package frontend_test

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

var kdmTagRe = regexp.MustCompile(`<[^>]+>`)

func TestHighlightKDMHTML(t *testing.T) {
	const src = `package demo

import shimu.web

<!-- page shell -->
component Shell(title: str) {
    <style>
        /* layout */
        .shell { max-width: 960px; margin: 0 auto; display: flex; gap: 0.75rem; align-items: center; }
    </style>
    <main class="shell">
        <header><Link href="/docs" prefetch transition>Docs</Link></header>
        <Slot />
    </main>
}

@island
component Counter(init: i64) uses /dom/counter:rw {
    signal count: i64 = init
    func inc() {
        count = count + 1
    }
    <div class="counter">
        <output>{count}</output>
        <button type="button" aria-label="Add" @click={inc}>+</button>
        @if count > 0 {
            <span>{item.label}</span>
        }
    </div>
}
`
	out, err := frontend.HighlightKDMHTML([]byte(src), frontend.HighlightOptions{})
	if err != nil {
		t.Fatalf("HighlightKDMHTML: %v", err)
	}

	// Round-trip invariant: stripping span tags + unescaping reproduces exact source bytes.
	plain := html.UnescapeString(kdmTagRe.ReplaceAllString(out, ""))
	if plain != src {
		t.Fatalf("round-trip mismatch:\n--- want ---\n%s\n--- got ---\n%s", src, plain)
	}

	wantSnippets := []string{
		`<span class="tk-kw">package</span>`,
		`<span class="tk-kw">component</span>`,
		`<span class="tk-fn">Shell</span>`,
		`<span class="tk-param">title</span>`,
		`<span class="tk-ty">str</span>`,
		`<span class="tk-com">&lt;!-- page shell --&gt;</span>`,
		`<span class="tk-tag">style</span>`,
		`<span class="tk-com">/* layout */</span>`,
		`<span class="tk-fn">.shell</span>`,
		`<span class="tk-prop">max-width</span>`,
		`<span class="tk-num">960px</span>`,
		`<span class="tk-const">flex</span>`,
		`<span class="tk-tag">main</span>`,
		`<span class="tk-ty">Link</span>`,
		`<span class="tk-ty">Slot</span>`,
		`<span class="tk-at">@island</span>`,
		`<span class="tk-path">/dom/counter:rw</span>`,
		`<span class="tk-kw">signal</span>`,
		`<span class="tk-ty">i64</span>`,
		`<span class="tk-kw">func</span>`,
		`<span class="tk-fn">inc</span>`,
		`<span class="tk-param">type</span>`,
		`<span class="tk-str">&#34;button&#34;</span>`,
		`<span class="tk-at">@click</span>`,
		`<span class="tk-at">@if</span>`,
		`<span class="tk-prop">label</span>`,
	}
	for _, w := range wantSnippets {
		if !strings.Contains(out, w) {
			t.Errorf("missing expected span %s\nin output:\n%s", w, out)
		}
	}
	// Never highlight `type=` attribute as keyword.
	if strings.Contains(out, `<span class="tk-kw">type</span><span class="tk-op">=</span>`) {
		t.Fatalf("type= attribute must NOT be highlighted as tk-kw:\n%s", out)
	}
}
