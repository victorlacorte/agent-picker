//go:build !linux

package agentpicker

func systemProcesses(runner Runner) processTable { return psProcesses{runner: runner} }
