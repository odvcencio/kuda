package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/grammar"
)

func TestCrossFileGoDocFieldAndLinkHover(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	dir := t.TempDir()
	aPath := filepath.Join(dir, "a.kd")
	bPath := filepath.Join(dir, "b.kd")

	const aSrc = `pkg demo

// OtherType is a linked sibling struct.
struct OtherType {
    code: u32,
}

// MyStruct holds state and references [OtherType].
struct MyStruct {
    // Number of active items.
    count: u64 // Always non-negative.
}
`
	const bSrc = `pkg demo

func inspect(s: MyStruct) -> u64 {
    return s.count
}
`
	if err := os.WriteFile(aPath, []byte(aSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bPath, []byte(bSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	root := overlay.New()
	defer root.Close()
	if err := root.Put(aPath, overlay.Document{Language: lang, Source: []byte(aSrc)}); err != nil {
		t.Fatal(err)
	}
	if err := root.Put(bPath, overlay.Document{Language: lang, Source: []byte(bSrc)}); err != nil {
		t.Fatal(err)
	}
	idx, _, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}

	srv, err := NewServer(idx, func(string, any) {})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	aURI := pathToURI(aPath)
	bURI := pathToURI(bPath)
	if err := srv.didOpen(aURI, 1, aSrc); err != nil {
		t.Fatalf("didOpen a.kd: %v", err)
	}
	if err := srv.didOpen(bURI, 1, bSrc); err != nil {
		t.Fatalf("didOpen b.kd: %v", err)
	}

	// 1. Cross-file struct doc comment + [OtherType] See also link resolution.
	hvStruct, err := srv.hover(bURI, Position{Line: 2, Character: 17}) // "MyStruct"
	if err != nil {
		t.Fatalf("hover MyStruct: %v", err)
	}
	if hvStruct == nil {
		t.Fatal("expected hover for MyStruct, got nil")
	}
	val := hvStruct.Contents.Value
	if !strings.Contains(val, "holds state") {
		t.Fatalf("expected MyStruct doc comment in hover:\n%s", val)
	}
	if !strings.Contains(val, "**See also**:") || !strings.Contains(val, "[OtherType]") {
		t.Fatalf("expected resolved [OtherType] See also section in hover:\n%s", val)
	}

	// 2. Cross-file field leading + inline doc comment hover.
	hvField, err := srv.hover(bURI, Position{Line: 3, Character: 14}) // "count" in s.count
	if err != nil {
		t.Fatalf("hover s.count: %v", err)
	}
	if hvField == nil {
		t.Fatal("expected hover for s.count, got nil")
	}
	fval := hvField.Contents.Value
	if !strings.Contains(fval, "Number of active items") || !strings.Contains(fval, "Always non-negative") {
		t.Fatalf("expected leading and inline field doc comments in hover:\n%s", fval)
	}
}
