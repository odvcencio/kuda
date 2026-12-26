package grammar

import (
	_ "embed"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
)

//go:generate go run gen_blob.go

//go:embed kuda.bin
var kudaBlob []byte

//go:embed highlights.scm
var highlightsQuery string

//go:embed tags.scm
var tagsQuery string

var (
	langOnce sync.Once
	langInst *gts.Language
	langErr  error
)

// Blob returns the embedded GTSV3 binary parse-table blob for Kuda.
func Blob() []byte {
	return kudaBlob
}

// Language returns the cached *gotreesitter.Language decoded from the embedded kuda.bin blob.
func Language() (*gts.Language, error) {
	langOnce.Do(func() {
		langInst, langErr = walk.LanguageFromBlob(LanguageName, kudaBlob)
	})
	return langInst, langErr
}

// HighlightQuery returns the embedded tree-sitter syntax highlighting query.
func HighlightQuery() string {
	return highlightsQuery
}

// TagsQuery returns the embedded tree-sitter symbol tagging query.
func TagsQuery() string {
	return tagsQuery
}
