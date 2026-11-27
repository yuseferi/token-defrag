# Demo GIF for the README. Regenerate with `make demo` (needs vhs).
# It runs on the synthetic benchmark corpus; no real sessions are involved.

Output docs/assets/demo.gif

Require tokendefrag

Set Shell "bash"
Set FontSize 17
Set FontFamily "Menlo"
Set Width 1240
Set Height 1060
Set Padding 28
Set Margin 0
Set WindowBar Colorful
Set BorderRadius 12
Set TypingSpeed 55ms
Set Theme { "name": "TokenDefrag", "background": "#0b1118", "foreground": "#e4edf3", "cursor": "#69e5bd", "selection": "#263747", "black": "#0b1118", "red": "#ff7d72", "green": "#69e5bd", "yellow": "#ffbd72", "blue": "#6bb5ff", "magenta": "#b79cff", "cyan": "#69e5bd", "white": "#e4edf3", "brightBlack": "#91a6b8", "brightRed": "#ff7d72", "brightGreen": "#69e5bd", "brightYellow": "#ffbd72", "brightBlue": "#6bb5ff", "brightMagenta": "#b79cff", "brightCyan": "#69e5bd", "brightWhite": "#ffffff" }

Hide
Type "export PS1='$ ' CLAUDE_CONFIG_DIR=$TOKENDEFRAG_DEMO/claude XDG_DATA_HOME=$TOKENDEFRAG_DEMO/data && clear"
Enter
Sleep 500ms
Show

Type "tokendefrag estimate --top 3"
Sleep 400ms
Enter
Sleep 11s
