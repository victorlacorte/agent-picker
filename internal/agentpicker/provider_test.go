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
