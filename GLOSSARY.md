# Agent Picker

Finds the coding agents running across tmux panes, and lets the user jump to or terminate one.

## Language

**Agent**:
One interactive coding CLI process in the foreground of a tmux pane. Two panes in the same session can hold two agents.
_Avoid_: Session, instance

**Session**:
A tmux session, and nothing else.
_Avoid_: Using it for an agent or a provider's conversation

**Provider**:
The product an agent belongs to: Claude, Codex, or Cursor.
_Avoid_: Harness, vendor, tool

### Status

**Status**:
What an agent reports about its own progress: waiting, idle, working, or unknown.
_Avoid_: State, activity

**Waiting**:
Blocked partway through a task until the user answers a question or grants permission.
_Avoid_: Blocked, needs input

**Idle**:
Finished its turn and ready for a new prompt.
_Avoid_: Done, waiting

**Working**:
Processing a task without needing the user.
_Avoid_: Busy, running

**Unknown**:
The status has no reliable source, or the reported value is not recognized.
_Avoid_: Idle, as a fallback
