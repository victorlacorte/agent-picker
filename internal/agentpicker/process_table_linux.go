package agentpicker

func systemProcesses(Runner) processTable { return procfsProcesses{root: "/proc"} }
