package agentpicker

import (
	"strings"
	"testing"
	"time"
)

func TestProvidersAreComplete(t *testing.T) {
	seen := map[string]bool{"all": true} // "all" selects every provider.
	for _, p := range providers {
		if p.name == "" || strings.ContainsAny(p.name, " \t\n'|") || seen[p.name] {
			t.Errorf("provider name %q is empty, unsafe in rows, reserved or repeated", p.name)
		}
		seen[p.name] = true
		if p.label == "" || p.collect == nil || p.interactive == nil {
			t.Errorf("provider %q is missing a label, collect or interactive", p.name)
		}
		if got, ok := providerFor(p.name); !ok || got.label != p.label {
			t.Errorf("providerFor(%q) = %q, %v", p.name, got.label, ok)
		}
	}
	if _, ok := providerFor("other"); ok {
		t.Error("found an unknown provider")
	}
}

func TestPickerRowsAlignEveryProvider(t *testing.T) {
	original := providers
	t.Cleanup(func() { providers = original })
	providers = append(providers[:len(providers):len(providers)], provider{name: "longer-name"})

	rows := pickerRows([]Agent{{Provider: "codex"}, {Provider: "longer-name"}}, time.Time{}, "")
	for line := range strings.Lines(rows) {
		if column := strings.Split(line, "\t")[5]; len(column) != len("longer-name") {
			t.Errorf("provider column %q is not padded to the longest name", column)
		}
	}
}
