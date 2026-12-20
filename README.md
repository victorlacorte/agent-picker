# agent-picker

See every Claude Code, Codex and Cursor CLI agent running in your tmux panes,
and jump to the one that needs you.

agent-picker opens a tmux popup that lists your agents with their status, how
long ago they were active, where they are, and a preview of their pane. It
finds agents that are already running, however you started them. There is
nothing to wrap, and no hooks or daemon to set up.

## Requirements

- macOS or Linux
- tmux 3.2 or newer
- [fzf](https://github.com/junegunn/fzf), ideally 0.46 or newer. Older versions
  leave an empty picker open after you terminate the last agent.
- Optional: `lsof`, to show when Codex and Cursor agents were last active

## Install

Download the archive for your platform from the
[releases page](https://github.com/victorlacorte/agent-picker/releases), then
put the binary on your `PATH`:

```sh
tar -xzf agent-picker_*.tar.gz agent-picker
install -m 755 agent-picker ~/.local/bin/
```

To check that the archive was built by this repository's release workflow, run
`gh attestation verify ARCHIVE --repo victorlacorte/agent-picker`.

Or, with Go 1.26 or newer:

```sh
go install github.com/victorlacorte/agent-picker/cmd/agent-picker@latest
```

Then bind a key in `~/.tmux.conf`, and reload it:

```tmux
bind-key u run-shell "agent-picker popup '#{client_name}'"
```

tmux runs the binding with the `PATH` of its server, which can differ from your
shell's. If `prefix u` reports that `agent-picker` was not found, use its full
path in the binding.

## Use

Press `prefix u` to open the picker.

| Key      | Action                                  |
| -------- | --------------------------------------- |
| `enter`  | Jump to the agent's pane                |
| `ctrl-x` | Terminate the agent and reload the list |
| `esc`    | Close the picker                        |

Type to filter the list. Agents are sorted by how much they need you, then by
the most recent activity:

| Status    | Meaning                                                 |
| --------- | ------------------------------------------------------- |
| `waiting` | Blocked until you answer a question or grant permission |
| `idle`    | Finished its turn and ready for a new prompt            |
| `unknown` | No reliable status is available                         |
| `working` | Processing a task without needing you                   |

Only Claude Code reports a status, so Codex and Cursor agents are always
`unknown`. Status is best-effort: it comes from files that are internal to
Claude Code, and a new version can change them. If that happens, agents are
still listed, but as `unknown`.

The age next to the status also depends on the provider:

| Provider | Age                                                                           |
| -------- | ----------------------------------------------------------------------------- |
| Claude   | Time since the status changed, or since the last transcript write without one |
| Codex    | Time since the last write to its open rollout file                            |
| Cursor   | Time since the last write to its open chat database                           |

It shows `-` when there is nothing to read, or when `lsof` is missing for Codex
and Cursor.

## Commands

```text
agent-picker popup [-provider all|claude|codex|cursor] [TMUX_CLIENT]
agent-picker list [-provider all|claude|codex|cursor]
agent-picker version
```

`popup` opens the picker. Pass `TMUX_CLIENT` in key bindings, so that the popup
and any error message appear in the right terminal. To show a single provider,
put the flag before the client:

```tmux
bind-key U run-shell "agent-picker popup -provider claude '#{client_name}'"
```

`list` prints one agent per line for use in scripts, in the same order as the
picker. The fields are separated by tabs, with no header:

| Field | Content                                            |
| ----- | -------------------------------------------------- |
| 1     | Pane ID, such as `%12`                             |
| 2     | Process ID                                         |
| 3     | Provider: `claude`, `codex` or `cursor`            |
| 4     | Status: `waiting`, `idle`, `unknown` or `working`  |
| 5     | Last activity in Unix seconds, or empty if unknown |
| 6     | Location, as `session:window.pane`                 |
| 7     | Working directory                                  |

For example, this prints the location of each agent that is waiting for you:

```sh
agent-picker list | awk -F '\t' '$4 == "waiting" { print $6 }'
```

With no agents, `list` prints nothing and exits 0. It exits with a nonzero
status if it cannot tell, such as when no tmux server is running.

## Options

Set these in `~/.tmux.conf`. The values shown are the defaults.

```tmux
set -g @agent_popup_width '90%'
set -g @agent_popup_height '90%'
set -g @agent_fzf_options ''
set -g @codex_agent_process_name 'codex'
set -g @cursor_agent_process_name ''
```

- `@agent_fzf_options` adds arguments to fzf, such as
  `--preview-window=right,60%`. Quotes and backslashes work, but variables and
  commands are not expanded. `FZF_DEFAULT_OPTS` is ignored.
- `@codex_agent_process_name` is the name of the Codex executable.
- `@cursor_agent_process_name` is the name or full path of the Cursor launcher.
  When empty, agent-picker looks for `cursor-agent` and `agent`.

## Compatibility

The `popup`, `list` and `version` commands, the `list` format and the tmux
options follow [semantic versioning](https://semver.org). New `list` fields are
only added at the end of the line. Which agents are found and what status they
show are best-effort, since both rely on details that providers can change. The
other commands in the usage message are internal to the picker.

## How it works

### Finding agents

agent-picker matches processes to tmux panes by terminal, and keeps the ones in
the foreground. It leaves out runs that are not interactive, such as
`claude -p` and `codex exec`. It only reads the state of your agents, and never
writes to their files.

- **Claude** agents are matched to the records that Claude Code keeps in
  `~/.claude/sessions`, or under `CLAUDE_CONFIG_DIR`.
- **Codex** agents are matched by process name. Their activity comes from the
  rollout files in `~/.codex/sessions`, or under `CODEX_HOME`.
- **Cursor** agents are matched to the installed Cursor CLI. Their activity
  comes from the chat databases in `~/.cursor/chats`, or under
  `CURSOR_CONFIG_DIR` or `XDG_CONFIG_HOME`.

### Terminating agents

A list can be out of date by the time you press `ctrl-x`, and the system can
give an old process ID to a new process. So agent-picker finds the agent again
and checks that its pane, start time, command, parent process and terminal are
the same. If anything changed, it refuses and tells you.

It then sends SIGTERM to that one process and waits up to 2 seconds for it to
exit. It never sends SIGKILL: an agent that is still running stays in the list,
and a tmux message says so.

## Limitations

- Only agents on the current tmux server are found. Agents in a container or
  over SSH are not, even if you see them in a local pane.
- Suspended agents and agents in the background of a shell are not listed.
- If several unrelated agents run in the foreground of one pane, none of them is
  listed, because it is unclear which one to act on.
- From a key binding, agent-picker sees the environment of the tmux server. If
  you set `CLAUDE_CONFIG_DIR` or `CODEX_HOME` only in your shell, also set it in
  tmux with `set-environment -g`. The `codex` and Cursor executables must be on
  the server's `PATH` for their agents to be found.

## Credits

Inspired by craftzdog's
[tmux-claude-hatch](https://github.com/craftzdog/tmux-claude-hatch) (MIT),
originally ported from its shell scripts. See
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## License

[MIT](LICENSE)
