# Demo GIF for the README. Regenerate with `task demo` (needs vhs).
# The home directory is populated by a synthetic paired eval against a mock API.

Output docs/assets/demo.gif

Require tokendefrag

Set Shell "bash"
Set FontSize 22
Set FontFamily "Menlo"
Set Width 1120
Set Height 380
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

Type "# Start a Claude Code session with live rewriting:"
Enter
Type "# tokendefrag claude --live"
Enter
Enter
Sleep 700ms
Type "# Example stats from a synthetic noisy build (mock model):"
Enter
Type "tokendefrag stats | grep -E 'Live:|Approximate tokens'"
Enter
Sleep 6s
