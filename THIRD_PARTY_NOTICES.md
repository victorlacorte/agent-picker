# Third-party notices

## tmux-claude-hatch

agent-picker began as a port of the shell scripts in
[craftzdog/tmux-claude-hatch](https://github.com/craftzdog/tmux-claude-hatch),
which was then named `tmux-claude-session-manager`. These parts of
`internal/agentpicker` are derived from it:

- `select.go`: the fzf setup and the sequence of tmux commands that jumps to a
  pane.
- `inventory.go`: the `tmux list-panes` format.
- `provider_claude.go`: the lookup of a Claude transcript's modification time.

It is available under the MIT License:

```text
MIT License

Copyright (c) 2026 Takuya Matsuyama

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
