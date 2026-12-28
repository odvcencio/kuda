package mcp

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed prompts.json
var embeddedPromptsJSON []byte

type promptEntry struct {
	PromptDef
	Title    string            `json:"title"`
	Defaults map[string]string `json:"defaults"`
	Template string            `json:"template"`
}

func loadPromptEntries() []promptEntry {
	var entries []promptEntry
	if err := json.Unmarshal(embeddedPromptsJSON, &entries); err != nil {
		panic("mcp: invalid embedded prompts.json: " + err.Error())
	}
	return entries
}

func listPrompts() []PromptDef {
	entries := loadPromptEntries()
	out := make([]PromptDef, len(entries))
	for i, e := range entries {
		out[i] = e.PromptDef
	}
	return out
}

func getPrompt(name string, args map[string]string) (string, []PromptMessage, error) {
	for _, e := range loadPromptEntries() {
		if e.Name != name {
			continue
		}
		var repl []string
		for _, a := range e.Arguments {
			val := args[a.Name]
			if val == "" && a.Required {
				return "", nil, fmt.Errorf("prompt %q requires argument %q", name, a.Name)
			}
			if val == "" {
				val = e.Defaults[a.Name]
			}
			repl = append(repl, "{{"+a.Name+"}}", val)
		}
		text := strings.NewReplacer(repl...).Replace(e.Template)
		return e.Title, []PromptMessage{{Role: "user", Content: ContentBlock{Type: "text", Text: text}}}, nil
	}
	return "", nil, fmt.Errorf("unknown prompt: %q", name)
}
