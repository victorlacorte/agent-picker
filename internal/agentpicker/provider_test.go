package agentpicker

import (
	"strings"
	"testing"
)

func TestProvidersAreComplete(t *testing.T) {
	seen := map[string]bool{"all": true} // "all" selects every provider.
	for _, p := range providers {
		if p.name == "" || strings.ContainsAny(p.name, " \t\n'|") || seen[p.name] {
			t.Errorf("provider name %q is empty, unsafe in rows, reserved or repeated", p.name)
		}
		seen[p.name] = true
		if p.label == "" || p.collect == nil {
			t.Errorf("provider %q is missing a label or collect", p.name)
		}
		if got, ok := providerFor(p.name); !ok || got.label != p.label {
			t.Errorf("providerFor(%q) = %q, %v", p.name, got.label, ok)
		}
	}
	if _, ok := providerFor("other"); ok {
		t.Error("found an unknown provider")
	}
}

func TestCodexTitleStatus(t *testing.T) {
	for title, want := range map[string]Status{
		"[ ! ] Action Required | project": StatusWaiting,
		"[ . ] Action Required | codex":   StatusWaiting,
		"● [ ! ] Action Required":         StatusWaiting,
		"codex | Ready":                   StatusIdle,
		"codex | Working":                 StatusWorking,
		"⠹ codex | Thinking":              StatusWorking,
		"● ⠏ codex | Waiting":             StatusWorking,
		"⠋ codex | Starting":              StatusUnknown,
		"⠹ Thread name | project":         StatusUnknown,
		"Ready | project":                 StatusUnknown,
		"Review [ ! ] Action Required":    StatusUnknown,
		"codex | Ready later":             StatusUnknown,
		"":                                StatusUnknown,
	} {
		if got := codexTitleStatus(title); got != want {
			t.Errorf("title %q: got %v, want %v", title, got, want)
		}
	}
}
