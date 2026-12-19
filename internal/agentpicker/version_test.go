package agentpicker

import (
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	for _, tt := range []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{name: "tagged", info: &debug.BuildInfo{Main: debug.Module{Version: "v1.0.0"}}, ok: true, want: "v1.0.0"},
		{name: "local", info: &debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20261219175939-6b1805f4cdac+dirty"}}, ok: true,
			want: "v0.0.0-20261219175939-6b1805f4cdac+dirty"},
		{name: "without VCS", info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, ok: true, want: "(devel)"},
		{name: "empty", info: &debug.BuildInfo{}, ok: true, want: "unknown"},
		{name: "missing", ok: false, want: "unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := version(tt.info, tt.ok); got != tt.want {
				t.Fatalf("version=%q, want %q", got, tt.want)
			}
		})
	}
}

func TestVersionCommandRunsNothing(t *testing.T) {
	runner := &fakeRunner{}
	code, stdout, stderr := runMain(t, runner, "version")
	if code != 0 || !strings.HasPrefix(stdout, "agent-picker ") || stderr != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if len(runner.Commands()) != 0 || len(runner.Lookups()) != 0 {
		t.Fatalf("version ran or looked up tools: %q %q", commandLines(runner.Commands()), runner.Lookups())
	}
}
