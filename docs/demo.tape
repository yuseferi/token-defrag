# Demo GIF for the README. Regenerate with `task demo` (needs vhs).
# The isolated home contains synthetic measurements from both adapters.

Output docs/assets/proxy-demo.gif

Require tokendefrag

Set Shell "bash"
Set FontSize 22
Set FontFamily "Menlo"
Set Width 1120
Set Height 490
Set Padding 28
Set Margin 0
Set WindowBar Colorful
Set BorderRadius 12
Set TypingSpeed 30ms
Set Theme { "name": "TokenDefrag", "background": "#0b1118", "foreground": "#e4edf3", "cursor": "#69e5bd", "selection": "#263747", "black": "#0b1118", "red": "#ff7d72", "green": "#69e5bd", "yellow": "#ffbd72", "blue": "#6bb5ff", "magenta": "#b79cff", "cyan": "#69e5bd", "white": "#e4edf3", "brightBlack": "#91a6b8", "brightRed": "#ff7d72", "brightGreen": "#69e5bd", "brightYellow": "#ffbd72", "brightBlue": "#6bb5ff", "brightMagenta": "#b79cff", "brightCyan": "#69e5bd", "brightWhite": "#ffffff" }

Hide
Type "export PS1='$ ' && clear"
Enter
Sleep 500ms
Show

Type "# Claude Code: tokendefrag claude --live"
Enter
Enter
Type "# OpenCode V2: install the plugin, then enable live mode"
Enter
Type "tokendefrag opencode install >/dev/null && tokendefrag live on >/dev/null"
Enter
Sleep 1s
Enter
Type "# Synthetic tool output, local mock models"
Enter
Type "tokendefrag stats | grep -E '^Claude Code|^OpenCode|Live:|tokens removed'"
Enter
Sleep 6s
