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
- [fzf](https://github.com/junegunn/fzf)
- Optional: `lsof`, to show when Codex and Cursor agents were last active

## Install

On macOS with Apple silicon or Linux on x86-64, download the archive from the
[releases page](https://github.com/victorlacorte/agent-picker/releases), then
put the binary on your `PATH`:

```sh
tar -xzf agent-picker_*.tar.gz agent-picker
install -m 755 agent-picker ~/.local/bin/
```

To check that the archive was built by this repository's release workflow, run
`gh attestation verify ARCHIVE --repo victorlacorte/agent-picker`.

On other Macs and Linux machines, or to build from source, use Go 1.26 or
newer:

```sh
go install github.com/victorlacorte/agent-picker/cmd/agent-picker@latest
```

Then bind a key in `~/.tmux.conf`, and reload it:

```tmux
bind-key u run-shell "agent-picker popup -client '#{client_name}'"
```

tmux runs the binding with the `PATH` of its server, which can differ from your
shell's. If `prefix u` reports that `agent-picker` was not found, use its full
path in the binding.

## Use

Press `prefix u` to open the picker.

| Key     | Action                   |
| ------- | ------------------------ |
| `enter` | Jump to the agent's pane |
| `esc`   | Close the picker         |

To stop an agent, jump to it and exit it as you normally would, so that it can
save its conversation and restore your terminal.

Type to filter the list. Agents are sorted by how much they need you, then by
the most recent activity:

| Status    | Meaning                                                 |
| --------- | ------------------------------------------------------- |
| `waiting` | Blocked until you answer a question or grant permission |
| `idle`    | Finished its turn and ready for a new prompt            |
| `unknown` | No reliable status is available                         |
| `working` | Processing a task without needing you                   |

Claude Code reports status in its session records. Codex can report status
in its terminal title. Cursor always shows `unknown`.

With the default Codex title, the picker recognizes `Action Required` as
`waiting`. A spinner alone leaves the status `unknown` because Codex also
shows one during startup. To include the explicit run state, set this in
the existing `[tui]` section of `~/.codex/config.toml` (or create the section)
and restart Codex. This replaces the thread and project names in the title.

```toml
[tui]
terminal_title = ["activity", "app-name", "run-state"]
```

With this layout, `Ready` means `idle`. Codex reports `Working`, `Thinking`
and `Waiting` as task progress. All three map to `working` because Codex
uses `Waiting` for a background terminal. Missing or unrecognized titles
leave the status `unknown`.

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
agent-picker popup [-provider all|claude|codex|cursor] [-client CLIENT]
agent-picker list [-provider all|claude|codex|cursor]
agent-picker version
```

`popup` opens the picker. Pass `-client` in key bindings, so that the popup and
any error message appear in the right terminal. To show a single provider, add
`-provider`:

```tmux
bind-key U run-shell "agent-picker popup -provider claude -client '#{client_name}'"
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
`claude -p` and `codex exec`. It only reads the state of your agents: it never
writes to their files or sends them signals.

- **Claude** agents are matched to the records that Claude Code keeps in
  `~/.claude/sessions`, or under `CLAUDE_CONFIG_DIR`.
- **Codex** agents are matched by process name. Status comes from the tmux
  pane title. Age is available only when Codex holds a rollout file open in
  `~/.codex/sessions` or under `CODEX_HOME`.
- **Cursor** agents are matched to the installed Cursor CLI. Their activity
  comes from the chat databases in `~/.cursor/chats`, or under
  `CURSOR_CONFIG_DIR` or `XDG_CONFIG_HOME`.

## Limitations

- Only agents on the current tmux server are found. Agents in a container or
  over SSH are not, even if you see them in a local pane.
- Suspended agents and agents in the background of a shell are not listed.
- If several unrelated agents run in the foreground of one pane, none of them is
  listed, because it is unclear which one to show.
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
